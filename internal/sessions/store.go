package sessions

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"romy/internal/sqlite"
)

const (
	defaultTitle     = "New Session"
	maxTitleRunes    = 80
	defaultListLimit = 100
	maxListLimit     = 500
)

// SessionSummary describes a saved Romy-Face Studio chat/pipeline session.
type SessionSummary struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	PipelineID   string    `json:"pipeline_id"`
	BackendID    string    `json:"backend_id,omitempty"`
	Model        string    `json:"model,omitempty"`
	SystemPrompt string    `json:"system_prompt,omitempty"`
	MessageCount int       `json:"message_count"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Message is one persisted turn in a saved Studio session.
type Message struct {
	ID        int64     `json:"id"`
	SessionID string    `json:"session_id"`
	Role      string    `json:"role"` // user, assistant, error
	Content   string    `json:"content"`
	Meta      string    `json:"meta,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// SessionDetail returns a saved session together with its ordered message history.
type SessionDetail struct {
	SessionSummary
	Messages []Message `json:"messages"`
}

// CreateInput creates a new Studio session.
type CreateInput struct {
	Title        string `json:"title,omitempty"`
	PipelineID   string `json:"pipeline_id,omitempty"`
	BackendID    string `json:"backend_id,omitempty"`
	Model        string `json:"model,omitempty"`
	SystemPrompt string `json:"system_prompt,omitempty"`
}

// UpdateInput updates editable session metadata.
type UpdateInput struct {
	Title        *string `json:"title,omitempty"`
	PipelineID   *string `json:"pipeline_id,omitempty"`
	BackendID    *string `json:"backend_id,omitempty"`
	Model        *string `json:"model,omitempty"`
	SystemPrompt *string `json:"system_prompt,omitempty"`
}

// AppendMessageInput appends one message to an existing session.
type AppendMessageInput struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	Meta    string `json:"meta,omitempty"`
}

// Store persists Studio chat sessions in SQLite via internal/sqlite.
type Store struct {
	mu sync.Mutex
	db *sqlite.DB
}

// Open initializes or opens the SQLite session store at path (or ":memory:").
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		path = ":memory:"
	}
	db, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			pipeline_id TEXT NOT NULL,
			backend_id TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			system_prompt TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS session_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			meta TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_updated_at ON sessions(updated_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_session_messages_sid ON session_messages(session_id, id ASC)`,
	}
	for _, stmt := range stmts {
		if err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate sessions schema: %w", err)
		}
	}
	return nil
}

// Close closes the underlying SQLite handle.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

func newSessionID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "sess-" + hex.EncodeToString(buf), nil
}

func sanitizeTitle(raw string) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if clean == "" {
		return defaultTitle
	}
	runes := []rune(clean)
	if len(runes) > maxTitleRunes {
		return string(runes[:maxTitleRunes-1]) + "…"
	}
	return clean
}

// Create inserts a new saved session.
func (s *Store) Create(in CreateInput) (SessionDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return SessionDetail{}, errors.New("session store is closed")
	}
	id, err := newSessionID()
	if err != nil {
		return SessionDetail{}, err
	}
	title := sanitizeTitle(in.Title)
	pipelineID := strings.TrimSpace(in.PipelineID)
	if pipelineID == "" {
		pipelineID = "chat.general"
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	if err := s.db.Exec(
		`INSERT INTO sessions (id, title, pipeline_id, backend_id, model, system_prompt, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, title, pipelineID,
		strings.TrimSpace(in.BackendID),
		strings.TrimSpace(in.Model),
		strings.TrimSpace(in.SystemPrompt),
		nowStr, nowStr,
	); err != nil {
		return SessionDetail{}, err
	}
	return SessionDetail{
		SessionSummary: SessionSummary{
			ID:           id,
			Title:        title,
			PipelineID:   pipelineID,
			BackendID:    strings.TrimSpace(in.BackendID),
			Model:        strings.TrimSpace(in.Model),
			SystemPrompt: strings.TrimSpace(in.SystemPrompt),
			MessageCount: 0,
			CreatedAt:    now,
			UpdatedAt:    now,
		},
		Messages: []Message{},
	}, nil
}

// List returns saved sessions ordered newest-updated first.
func (s *Store) List(limit int) ([]SessionSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errors.New("session store is closed")
	}
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	rows, err := s.db.Query(
		`SELECT s.id, s.title, s.pipeline_id, s.backend_id, s.model, s.system_prompt,
		        s.created_at, s.updated_at, COUNT(m.id)
		 FROM sessions s
		 LEFT JOIN session_messages m ON m.session_id = s.id
		 GROUP BY s.id
		 ORDER BY s.updated_at DESC
		 LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	out := make([]SessionSummary, 0, len(rows))
	for _, row := range rows {
		out = append(out, decodeSummaryRow(row))
	}
	return out, nil
}

// Get returns a single saved session and all its ordered messages.
func (s *Store) Get(id string) (SessionDetail, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return SessionDetail{}, false, errors.New("session store is closed")
	}
	return s.getLocked(strings.TrimSpace(id))
}

func (s *Store) getLocked(id string) (SessionDetail, bool, error) {
	if id == "" {
		return SessionDetail{}, false, nil
	}
	rows, err := s.db.Query(
		`SELECT id, title, pipeline_id, backend_id, model, system_prompt, created_at, updated_at,
		        (SELECT COUNT(*) FROM session_messages WHERE session_id = sessions.id)
		 FROM sessions WHERE id = ?`,
		id,
	)
	if err != nil {
		return SessionDetail{}, false, err
	}
	if len(rows) == 0 {
		return SessionDetail{}, false, nil
	}
	summary := decodeSummaryRow(rows[0])

	msgRows, err := s.db.Query(
		`SELECT id, session_id, role, content, meta, created_at
		 FROM session_messages
		 WHERE session_id = ?
		 ORDER BY id ASC`,
		id,
	)
	if err != nil {
		return SessionDetail{}, false, err
	}
	messages := make([]Message, 0, len(msgRows))
	for _, r := range msgRows {
		messages = append(messages, Message{
			ID:        asInt64(r[0]),
			SessionID: asString(r[1]),
			Role:      asString(r[2]),
			Content:   asString(r[3]),
			Meta:      asString(r[4]),
			CreatedAt: parseTime(asString(r[5])),
		})
	}
	summary.MessageCount = len(messages)
	return SessionDetail{SessionSummary: summary, Messages: messages}, true, nil
}

// Update modifies metadata on an existing session.
func (s *Store) Update(id string, in UpdateInput) (SessionDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return SessionDetail{}, errors.New("session store is closed")
	}
	id = strings.TrimSpace(id)
	detail, found, err := s.getLocked(id)
	if err != nil {
		return SessionDetail{}, err
	}
	if !found {
		return SessionDetail{}, fmt.Errorf("session %q not found", id)
	}
	title := detail.Title
	pipelineID := detail.PipelineID
	backendID := detail.BackendID
	model := detail.Model
	sysPrompt := detail.SystemPrompt
	if in.Title != nil {
		title = sanitizeTitle(*in.Title)
	}
	if in.PipelineID != nil && strings.TrimSpace(*in.PipelineID) != "" {
		pipelineID = strings.TrimSpace(*in.PipelineID)
	}
	if in.BackendID != nil {
		backendID = strings.TrimSpace(*in.BackendID)
	}
	if in.Model != nil {
		model = strings.TrimSpace(*in.Model)
	}
	if in.SystemPrompt != nil {
		sysPrompt = strings.TrimSpace(*in.SystemPrompt)
	}
	now := time.Now().UTC()
	if err := s.db.Exec(
		`UPDATE sessions
		 SET title = ?, pipeline_id = ?, backend_id = ?, model = ?, system_prompt = ?, updated_at = ?
		 WHERE id = ?`,
		title, pipelineID, backendID, model, sysPrompt, now.Format(time.RFC3339Nano), id,
	); err != nil {
		return SessionDetail{}, err
	}
	updated, _, err := s.getLocked(id)
	return updated, err
}

// Delete removes a saved session and all its messages.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return errors.New("session store is closed")
	}
	id = strings.TrimSpace(id)
	_, found, err := s.getLocked(id)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("session %q not found", id)
	}
	return s.db.Exec(`DELETE FROM sessions WHERE id = ?`, id)
}

// AppendMessages appends one or more turns to an existing session, auto-titling
// an untitled session from the first user prompt.
func (s *Store) AppendMessages(sessionID string, inputs []AppendMessageInput) (SessionDetail, error) {
	if len(inputs) == 0 {
		return SessionDetail{}, errors.New("at least one message is required")
	}
	for _, msg := range inputs {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if role != "user" && role != "assistant" && role != "error" {
			return SessionDetail{}, fmt.Errorf("unsupported message role %q", msg.Role)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return SessionDetail{}, errors.New("session store is closed")
	}
	sessionID = strings.TrimSpace(sessionID)
	detail, found, err := s.getLocked(sessionID)
	if err != nil {
		return SessionDetail{}, err
	}
	if !found {
		return SessionDetail{}, fmt.Errorf("session %q not found", sessionID)
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	autoTitle := ""
	for _, msg := range inputs {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if autoTitle == "" && role == "user" && detail.Title == defaultTitle && strings.TrimSpace(msg.Content) != "" {
			autoTitle = sanitizeTitle(msg.Content)
		}
		if err := s.db.Exec(
			`INSERT INTO session_messages (session_id, role, content, meta, created_at)
			 VALUES (?, ?, ?, ?, ?)`,
			sessionID, role, msg.Content, strings.TrimSpace(msg.Meta), nowStr,
		); err != nil {
			return SessionDetail{}, err
		}
	}
	if autoTitle != "" {
		if err := s.db.Exec(`UPDATE sessions SET title = ?, updated_at = ? WHERE id = ?`, autoTitle, nowStr, sessionID); err != nil {
			return SessionDetail{}, err
		}
	} else {
		if err := s.db.Exec(`UPDATE sessions SET updated_at = ? WHERE id = ?`, nowStr, sessionID); err != nil {
			return SessionDetail{}, err
		}
	}
	updated, _, err := s.getLocked(sessionID)
	return updated, err
}

func decodeSummaryRow(row sqlite.Row) SessionSummary {
	return SessionSummary{
		ID:           asString(row[0]),
		Title:        asString(row[1]),
		PipelineID:   asString(row[2]),
		BackendID:    asString(row[3]),
		Model:        asString(row[4]),
		SystemPrompt: asString(row[5]),
		CreatedAt:    parseTime(asString(row[6])),
		UpdatedAt:    parseTime(asString(row[7])),
		MessageCount: int(asInt64(row[8])),
	}
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asInt64(v any) int64 {
	n, _ := v.(int64)
	return n
}

func parseTime(raw string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	t, _ := time.Parse(time.RFC3339, raw)
	return t
}
