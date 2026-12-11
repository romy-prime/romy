package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"romy/internal/sqlite"
)

// KnowledgeAdapterStatus reports health and inventory for one romy-know backend.
type KnowledgeAdapterStatus struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Type          string `json:"type"` // local_sqlite, external_http
	Available     bool   `json:"available"`
	Endpoint      string `json:"endpoint,omitempty"`
	Path          string `json:"path,omitempty"`
	DocumentCount int    `json:"document_count"`
	VersionCount  int    `json:"version_count"`
	ChunkCount    int    `json:"chunk_count"`
	UsedBytes     int64  `json:"used_bytes"`
	Note          string `json:"note,omitempty"`
}

// KnowledgeCollection groups related versioned documents in romy-know.
type KnowledgeCollection struct {
	Name          string    `json:"name"`
	DocumentCount int       `json:"document_count"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// KnowledgeDocument represents a logical knowledge item with immutable versions.
type KnowledgeDocument struct {
	ID             string             `json:"id"`
	Collection     string             `json:"collection"`
	Title          string             `json:"title"`
	SourceType     string             `json:"source_type"` // note, file, session_promotion, url, media_meta
	SourceRef      string             `json:"source_ref,omitempty"`
	Tags           []string           `json:"tags,omitempty"`
	CurrentVersion int                `json:"current_version"`
	LatestHash     string             `json:"latest_hash"`
	Excerpt        string             `json:"excerpt,omitempty"`
	CreatedAt      time.Time          `json:"created_at"`
	UpdatedAt      time.Time          `json:"updated_at"`
	Versions       []KnowledgeVersion `json:"versions,omitempty"`
}

// KnowledgeVersion is an immutable captured revision of a KnowledgeDocument.
type KnowledgeVersion struct {
	ID          string    `json:"id"`
	DocumentID  string    `json:"document_id"`
	Version     int       `json:"version"`
	ContentHash string    `json:"content_hash"`
	Content     string    `json:"content"`
	ChangeNote  string    `json:"change_note,omitempty"`
	Provenance  string    `json:"provenance,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// KnowledgeSearchHit is one source-grounded retrieval excerpt with exact citation.
type KnowledgeSearchHit struct {
	AdapterID   string  `json:"adapter_id"`
	DocumentID  string  `json:"document_id"`
	Collection  string  `json:"collection"`
	Title       string  `json:"title"`
	Version     int     `json:"version"`
	ChunkIndex  int     `json:"chunk_index"`
	Excerpt     string  `json:"excerpt"`
	Citation    string  `json:"citation"`
	SourceRef   string  `json:"source_ref,omitempty"`
	Score       float64 `json:"score"`
}

// KnowledgeIngestInput adds or creates a new immutable version of a document.
type KnowledgeIngestInput struct {
	Collection string   `json:"collection,omitempty"`
	Title      string   `json:"title"`
	Content    string   `json:"content,omitempty"`
	FilePath   string   `json:"file_path,omitempty"`
	SourceType string   `json:"source_type,omitempty"`
	SourceRef  string   `json:"source_ref,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	ChangeNote string   `json:"change_note,omitempty"`
	Provenance string   `json:"provenance,omitempty"`
}

// KnowledgeAdapter is the romy-know boundary so Romy accesses both its local
// structured Knowledge Base and any independent external Knowledge Library API
// uniformly without ever reaching into an external service's database.
type KnowledgeAdapter interface {
	ID() string
	Status(ctx context.Context) KnowledgeAdapterStatus
	Search(ctx context.Context, query, collection string, limit int) ([]KnowledgeSearchHit, error)
}

// Know coordinates romy-know operations across local and optional external adapters.
type Know struct {
	local    *LocalKnowledgeAdapter
	external *ExternalKnowledgeAdapter
}

func OpenKnow(knowledgeDir, externalURL string) (*Know, error) {
	dbPath := ":memory:"
	if strings.TrimSpace(knowledgeDir) != "" {
		if err := os.MkdirAll(knowledgeDir, 0o750); err != nil {
			return nil, fmt.Errorf("create knowledge directory: %w", err)
		}
		dbPath = filepath.Join(knowledgeDir, "knowledge.db")
	}
	local, err := OpenLocalKnowledge(dbPath)
	if err != nil {
		return nil, err
	}
	var ext *ExternalKnowledgeAdapter
	if strings.TrimSpace(externalURL) != "" {
		ext = NewExternalKnowledgeAdapter(externalURL)
	}
	return &Know{local: local, external: ext}, nil
}

func (k *Know) Close() error {
	if k == nil || k.local == nil {
		return nil
	}
	return k.local.Close()
}

func (k *Know) SetExternalURL(rawURL string) {
	if k == nil {
		return
	}
	if strings.TrimSpace(rawURL) == "" {
		k.external = nil
		return
	}
	k.external = NewExternalKnowledgeAdapter(rawURL)
}

func (k *Know) AdapterStatuses(ctx context.Context) []KnowledgeAdapterStatus {
	out := make([]KnowledgeAdapterStatus, 0, 2)
	if k != nil && k.local != nil {
		out = append(out, k.local.Status(ctx))
	}
	if k != nil && k.external != nil {
		out = append(out, k.external.Status(ctx))
	}
	return out
}

func (k *Know) LayerStatus(ctx context.Context) LayerStatus {
	st := LayerStatus{
		Layer:    4,
		ID:       TierKnowledge,
		Name:     "Knowledge Bases (romy-know)",
		Medium:   "Versioned SQLite FTS5 + API adapters",
		Volatile: false,
	}
	if k == nil || k.local == nil {
		st.Note = "Knowledge base not initialized"
		return st
	}
	ls := k.local.Status(ctx)
	st.Active = ls.Available
	st.Path = ls.Path
	st.RecordCount = ls.DocumentCount
	st.UsedBytes = ls.UsedBytes
	if k.external != nil {
		es := k.external.Status(ctx)
		if es.Available {
			st.Note = fmt.Sprintf("Local KB (%d docs, %d chunks) + external Knowledge Library online at %s", ls.DocumentCount, ls.ChunkCount, es.Endpoint)
		} else {
			st.Note = fmt.Sprintf("Local KB (%d docs, %d chunks); external Knowledge Library at %s unavailable", ls.DocumentCount, ls.ChunkCount, es.Endpoint)
		}
	} else {
		st.Note = fmt.Sprintf("Local versioned KB (%d docs, %d versions, %d indexed chunks)", ls.DocumentCount, ls.VersionCount, ls.ChunkCount)
	}
	return st
}

func (k *Know) Collections() ([]KnowledgeCollection, error) {
	if k == nil || k.local == nil {
		return nil, errors.New("knowledge store is not initialized")
	}
	return k.local.Collections()
}

func (k *Know) ListDocuments(collection string, limit int) ([]KnowledgeDocument, error) {
	if k == nil || k.local == nil {
		return nil, errors.New("knowledge store is not initialized")
	}
	return k.local.ListDocuments(collection, limit)
}

func (k *Know) GetDocument(id string) (KnowledgeDocument, bool, error) {
	if k == nil || k.local == nil {
		return KnowledgeDocument{}, false, errors.New("knowledge store is not initialized")
	}
	return k.local.GetDocument(id)
}

func (k *Know) Ingest(in KnowledgeIngestInput) (KnowledgeDocument, bool, error) {
	if k == nil || k.local == nil {
		return KnowledgeDocument{}, false, errors.New("knowledge store is not initialized")
	}
	if strings.TrimSpace(in.FilePath) != "" && strings.TrimSpace(in.Content) == "" {
		cleanPath := filepath.Clean(strings.TrimSpace(in.FilePath))
		st, err := os.Stat(cleanPath)
		if err != nil {
			return KnowledgeDocument{}, false, fmt.Errorf("stat intake file: %w", err)
		}
		if st.IsDir() {
			return KnowledgeDocument{}, false, errors.New("file_path must point to a file, not a directory")
		}
		if st.Size() > 2*1024*1024 {
			return KnowledgeDocument{}, false, errors.New("file exceeds 2 MiB text ingestion limit")
		}
		raw, err := os.ReadFile(cleanPath)
		if err != nil {
			return KnowledgeDocument{}, false, fmt.Errorf("read intake file: %w", err)
		}
		in.Content = string(raw)
		if strings.TrimSpace(in.Title) == "" {
			in.Title = filepath.Base(cleanPath)
		}
		if strings.TrimSpace(in.SourceType) == "" {
			in.SourceType = "file"
		}
		if strings.TrimSpace(in.SourceRef) == "" {
			in.SourceRef = cleanPath
		}
	}
	return k.local.Ingest(in)
}

func (k *Know) Search(ctx context.Context, query, collection string, limit int) ([]KnowledgeSearchHit, error) {
	if k == nil || k.local == nil {
		return nil, errors.New("knowledge store is not initialized")
	}
	if limit <= 0 {
		limit = 10
	}
	hits, err := k.local.Search(ctx, query, collection, limit)
	if err != nil {
		return nil, err
	}
	if k.external != nil {
		extHits, extErr := k.external.Search(ctx, query, collection, limit)
		if extErr == nil && len(extHits) > 0 {
			hits = append(hits, extHits...)
		}
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// LocalKnowledgeAdapter stores versioned, provenance-preserving knowledge
// documents and FTS5-indexed chunks locally on Romy's KnowledgeBase path.
type LocalKnowledgeAdapter struct {
	mu   sync.Mutex
	path string
	db   *sqlite.DB
}

func OpenLocalKnowledge(path string) (*LocalKnowledgeAdapter, error) {
	db, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}
	a := &LocalKnowledgeAdapter{path: path, db: db}
	if err := a.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return a, nil
}

func (a *LocalKnowledgeAdapter) ID() string { return "local-kb" }

func (a *LocalKnowledgeAdapter) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil {
		return nil
	}
	err := a.db.Close()
	a.db = nil
	return err
}

func (a *LocalKnowledgeAdapter) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS kb_documents (
			id TEXT PRIMARY KEY,
			collection TEXT NOT NULL DEFAULT 'general',
			title TEXT NOT NULL,
			source_type TEXT NOT NULL DEFAULT 'note',
			source_ref TEXT NOT NULL DEFAULT '',
			tags_json TEXT NOT NULL DEFAULT '[]',
			current_version INTEGER NOT NULL DEFAULT 1,
			latest_hash TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_kb_docs_collection ON kb_documents(collection, updated_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_kb_docs_sourceref ON kb_documents(collection, source_ref)`,
		`CREATE TABLE IF NOT EXISTS kb_versions (
			id TEXT PRIMARY KEY,
			document_id TEXT NOT NULL REFERENCES kb_documents(id) ON DELETE CASCADE,
			version INTEGER NOT NULL,
			content_hash TEXT NOT NULL,
			content TEXT NOT NULL,
			change_note TEXT NOT NULL DEFAULT '',
			provenance TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_kb_versions_doc_ver ON kb_versions(document_id, version)`,
		`CREATE TABLE IF NOT EXISTS kb_chunks (
			id TEXT PRIMARY KEY,
			document_id TEXT NOT NULL REFERENCES kb_documents(id) ON DELETE CASCADE,
			version INTEGER NOT NULL,
			chunk_index INTEGER NOT NULL,
			section_label TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL
		)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS kb_chunks_fts USING fts5(
			chunk_id UNINDEXED,
			document_id UNINDEXED,
			collection UNINDEXED,
			title,
			content,
			tags
		)`,
	}
	for _, stmt := range stmts {
		if err := a.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate knowledge schema: %w", err)
		}
	}
	return nil
}

func (a *LocalKnowledgeAdapter) Status(_ context.Context) KnowledgeAdapterStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := KnowledgeAdapterStatus{
		ID:        a.ID(),
		Name:      "Local Knowledge Base",
		Type:      "local_sqlite",
		Available: a.db != nil,
		Path:      a.path,
	}
	if a.db == nil {
		return st
	}
	queryInt := func(q string) int {
		rows, err := a.db.Query(q)
		if err != nil || len(rows) == 0 {
			return 0
		}
		return int(asInt(rows[0][0]))
	}
	st.DocumentCount = queryInt(`SELECT COUNT(*) FROM kb_documents`)
	st.VersionCount = queryInt(`SELECT COUNT(*) FROM kb_versions`)
	st.ChunkCount = queryInt(`SELECT COUNT(*) FROM kb_chunks`)
	if a.path != "" && a.path != ":memory:" {
		if info, err := os.Stat(a.path); err == nil {
			st.UsedBytes = info.Size()
		}
	}
	st.Note = "Immutable versioned documents with FTS5 lexical search and exact citations"
	return st
}

// Ingest inserts a new knowledge document or appends a new immutable version
// when an existing document (matched by collection + source_ref or collection + title)
// changes. Re-ingesting identical content is an idempotent no-op (changed=false).
func (a *LocalKnowledgeAdapter) Ingest(in KnowledgeIngestInput) (KnowledgeDocument, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil {
		return KnowledgeDocument{}, false, errors.New("knowledge store is closed")
	}

	content := strings.TrimSpace(in.Content)
	if content == "" {
		return KnowledgeDocument{}, false, errors.New("knowledge document content is required")
	}
	collection := strings.ToLower(strings.TrimSpace(in.Collection))
	if collection == "" {
		collection = "general"
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = truncateRunes(strings.Join(strings.Fields(content), " "), 72)
	}
	sourceType := strings.TrimSpace(in.SourceType)
	if sourceType == "" {
		sourceType = "note"
	}
	sourceRef := strings.TrimSpace(in.SourceRef)
	tags := normalizeTags(in.Tags)

	h := sha256.Sum256([]byte(content))
	contentHash := hex.EncodeToString(h[:])
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	// Locate existing document by (collection, source_ref) or (collection, title).
	var existingID string
	var existingVer int
	var existingHash string
	if sourceRef != "" {
		rows, err := a.db.Query(
			`SELECT id, current_version, latest_hash FROM kb_documents WHERE collection = ? AND source_ref = ? LIMIT 1`,
			collection, sourceRef,
		)
		if err == nil && len(rows) > 0 {
			existingID = asStr(rows[0][0])
			existingVer = int(asInt(rows[0][1]))
			existingHash = asStr(rows[0][2])
		}
	}
	if existingID == "" {
		rows, err := a.db.Query(
			`SELECT id, current_version, latest_hash FROM kb_documents WHERE collection = ? AND LOWER(title) = LOWER(?) LIMIT 1`,
			collection, title,
		)
		if err == nil && len(rows) > 0 {
			existingID = asStr(rows[0][0])
			existingVer = int(asInt(rows[0][1]))
			existingHash = asStr(rows[0][2])
		}
	}

	if existingID != "" && existingHash == contentHash {
		doc, _, err := a.getDocLocked(existingID)
		return doc, false, err
	}

	docID := existingID
	nextVer := 1
	tagsJSON, _ := json.Marshal(tags)

	if docID == "" {
		id, err := newID("kdoc")
		if err != nil {
			return KnowledgeDocument{}, false, err
		}
		docID = id
		if err := a.db.Exec(
			`INSERT INTO kb_documents (id, collection, title, source_type, source_ref, tags_json, current_version, latest_hash, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			docID, collection, title, sourceType, sourceRef, string(tagsJSON), 1, contentHash, nowStr, nowStr,
		); err != nil {
			return KnowledgeDocument{}, false, err
		}
	} else {
		nextVer = existingVer + 1
		if err := a.db.Exec(
			`UPDATE kb_documents SET title = ?, tags_json = ?, current_version = ?, latest_hash = ?, updated_at = ? WHERE id = ?`,
			title, string(tagsJSON), nextVer, contentHash, nowStr, docID,
		); err != nil {
			return KnowledgeDocument{}, false, err
		}
	}

	verID, err := newID("kver")
	if err != nil {
		return KnowledgeDocument{}, false, err
	}
	if err := a.db.Exec(
		`INSERT INTO kb_versions (id, document_id, version, content_hash, content, change_note, provenance, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		verID, docID, nextVer, contentHash, content, strings.TrimSpace(in.ChangeNote), strings.TrimSpace(in.Provenance), nowStr,
	); err != nil {
		return KnowledgeDocument{}, false, err
	}

	// Replace active FTS chunks for the latest version while keeping all prior kb_versions immutable.
	_ = a.db.Exec(`DELETE FROM kb_chunks WHERE document_id = ?`, docID)
	_ = a.db.Exec(`DELETE FROM kb_chunks_fts WHERE document_id = ?`, docID)

	chunks := chunkDocument(content, 700)
	tagsStr := strings.Join(tags, " ")
	for idx, ch := range chunks {
		chunkID, cErr := newID("kchk")
		if cErr != nil {
			return KnowledgeDocument{}, false, cErr
		}
		label := fmt.Sprintf("section %d", idx+1)
		if err := a.db.Exec(
			`INSERT INTO kb_chunks (id, document_id, version, chunk_index, section_label, content)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			chunkID, docID, nextVer, idx+1, label, ch,
		); err != nil {
			return KnowledgeDocument{}, false, err
		}
		if err := a.db.Exec(
			`INSERT INTO kb_chunks_fts (chunk_id, document_id, collection, title, content, tags)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			chunkID, docID, collection, title, ch, tagsStr,
		); err != nil {
			return KnowledgeDocument{}, false, err
		}
	}

	doc, _, err := a.getDocLocked(docID)
	return doc, true, err
}

func (a *LocalKnowledgeAdapter) Collections() ([]KnowledgeCollection, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil {
		return nil, errors.New("knowledge store is closed")
	}
	rows, err := a.db.Query(
		`SELECT collection, COUNT(*), MAX(updated_at) FROM kb_documents GROUP BY collection ORDER BY collection ASC`,
	)
	if err != nil {
		return nil, err
	}
	out := make([]KnowledgeCollection, 0, len(rows))
	for _, r := range rows {
		out = append(out, KnowledgeCollection{
			Name:          asStr(r[0]),
			DocumentCount: int(asInt(r[1])),
			UpdatedAt:     parseTS(asStr(r[2])),
		})
	}
	return out, nil
}

func (a *LocalKnowledgeAdapter) ListDocuments(collection string, limit int) ([]KnowledgeDocument, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil {
		return nil, errors.New("knowledge store is closed")
	}
	if limit <= 0 {
		limit = 50
	}
	var rows []sqlite.Row
	var err error
	if col := strings.ToLower(strings.TrimSpace(collection)); col != "" && col != "all" {
		rows, err = a.db.Query(
			`SELECT d.id, d.collection, d.title, d.source_type, d.source_ref, d.tags_json, d.current_version, d.latest_hash, d.created_at, d.updated_at,
			        COALESCE((SELECT content FROM kb_versions WHERE document_id = d.id AND version = d.current_version LIMIT 1), '')
			 FROM kb_documents d WHERE d.collection = ? ORDER BY d.updated_at DESC LIMIT ?`,
			col, limit,
		)
	} else {
		rows, err = a.db.Query(
			`SELECT d.id, d.collection, d.title, d.source_type, d.source_ref, d.tags_json, d.current_version, d.latest_hash, d.created_at, d.updated_at,
			        COALESCE((SELECT content FROM kb_versions WHERE document_id = d.id AND version = d.current_version LIMIT 1), '')
			 FROM kb_documents d ORDER BY d.updated_at DESC LIMIT ?`,
			limit,
		)
	}
	if err != nil {
		return nil, err
	}
	out := make([]KnowledgeDocument, 0, len(rows))
	for _, r := range rows {
		var tags []string
		_ = json.Unmarshal([]byte(asStr(r[5])), &tags)
		out = append(out, KnowledgeDocument{
			ID:             asStr(r[0]),
			Collection:     asStr(r[1]),
			Title:          asStr(r[2]),
			SourceType:     asStr(r[3]),
			SourceRef:      asStr(r[4]),
			Tags:           tags,
			CurrentVersion: int(asInt(r[6])),
			LatestHash:     asStr(r[7]),
			CreatedAt:      parseTS(asStr(r[8])),
			UpdatedAt:      parseTS(asStr(r[9])),
			Excerpt:        truncateRunes(asStr(r[10]), 240),
		})
	}
	return out, nil
}

func (a *LocalKnowledgeAdapter) GetDocument(id string) (KnowledgeDocument, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil {
		return KnowledgeDocument{}, false, errors.New("knowledge store is closed")
	}
	return a.getDocLocked(strings.TrimSpace(id))
}

func (a *LocalKnowledgeAdapter) getDocLocked(id string) (KnowledgeDocument, bool, error) {
	rows, err := a.db.Query(
		`SELECT id, collection, title, source_type, source_ref, tags_json, current_version, latest_hash, created_at, updated_at
		 FROM kb_documents WHERE id = ?`,
		id,
	)
	if err != nil || len(rows) == 0 {
		return KnowledgeDocument{}, false, err
	}
	r := rows[0]
	var tags []string
	_ = json.Unmarshal([]byte(asStr(r[5])), &tags)
	doc := KnowledgeDocument{
		ID:             asStr(r[0]),
		Collection:     asStr(r[1]),
		Title:          asStr(r[2]),
		SourceType:     asStr(r[3]),
		SourceRef:      asStr(r[4]),
		Tags:           tags,
		CurrentVersion: int(asInt(r[6])),
		LatestHash:     asStr(r[7]),
		CreatedAt:      parseTS(asStr(r[8])),
		UpdatedAt:      parseTS(asStr(r[9])),
	}
	vRows, err := a.db.Query(
		`SELECT id, document_id, version, content_hash, content, change_note, provenance, created_at
		 FROM kb_versions WHERE document_id = ? ORDER BY version ASC`,
		id,
	)
	if err == nil {
		for _, vr := range vRows {
			v := KnowledgeVersion{
				ID:          asStr(vr[0]),
				DocumentID:  asStr(vr[1]),
				Version:     int(asInt(vr[2])),
				ContentHash: asStr(vr[3]),
				Content:     asStr(vr[4]),
				ChangeNote:  asStr(vr[5]),
				Provenance:  asStr(vr[6]),
				CreatedAt:   parseTS(asStr(vr[7])),
			}
			doc.Versions = append(doc.Versions, v)
		}
		if len(doc.Versions) > 0 {
			doc.Excerpt = truncateRunes(doc.Versions[len(doc.Versions)-1].Content, 240)
		}
	}
	return doc, true, nil
}

func (a *LocalKnowledgeAdapter) Search(_ context.Context, query, collection string, limit int) ([]KnowledgeSearchHit, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil {
		return nil, errors.New("knowledge store is closed")
	}
	if limit <= 0 {
		limit = 8
	}
	ftsExpr := buildFTSQuery(query)
	if ftsExpr == "" {
		return []KnowledgeSearchHit{}, nil
	}

	var args []any
	sqlStr := `SELECT c.document_id, d.collection, d.title, c.version, c.chunk_index, c.section_label, c.content, d.source_ref, bm25(kb_chunks_fts)
	           FROM kb_chunks_fts f
	           JOIN kb_chunks c ON c.id = f.chunk_id
	           JOIN kb_documents d ON d.id = c.document_id
	           WHERE kb_chunks_fts MATCH ?`
	args = append(args, ftsExpr)
	if col := strings.ToLower(strings.TrimSpace(collection)); col != "" && col != "all" {
		sqlStr += ` AND d.collection = ?`
		args = append(args, col)
	}
	sqlStr += ` ORDER BY bm25(kb_chunks_fts) ASC LIMIT ?`
	args = append(args, limit)

	rows, err := a.db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	out := make([]KnowledgeSearchHit, 0, len(rows))
	for i, r := range rows {
		col := asStr(r[1])
		title := asStr(r[2])
		ver := int(asInt(r[3]))
		cIdx := int(asInt(r[4]))
		secLabel := asStr(r[5])
		citation := fmt.Sprintf("kb:%s/%s (v%d, %s)", col, title, ver, secLabel)
		score := 1.0 / (1.0 + float64(i)*0.25)
		out = append(out, KnowledgeSearchHit{
			AdapterID:  a.ID(),
			DocumentID: asStr(r[0]),
			Collection: col,
			Title:      title,
			Version:    ver,
			ChunkIndex: cIdx,
			Excerpt:    truncateRunes(asStr(r[6]), 380),
			Citation:   citation,
			SourceRef:  asStr(r[7]),
			Score:      score,
		})
	}
	return out, nil
}

// ExternalKnowledgeAdapter connects Romy as a pure HTTP API client to an
// independent Knowledge Library service (never touching its database or files).
type ExternalKnowledgeAdapter struct {
	baseURL string
	client  *http.Client
}

func NewExternalKnowledgeAdapter(baseURL string) *ExternalKnowledgeAdapter {
	return &ExternalKnowledgeAdapter{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:  &http.Client{Timeout: 3 * time.Second},
	}
}

func (e *ExternalKnowledgeAdapter) ID() string { return "external-knowledge-library" }

func (e *ExternalKnowledgeAdapter) Status(ctx context.Context) KnowledgeAdapterStatus {
	st := KnowledgeAdapterStatus{
		ID:       e.ID(),
		Name:     "External Knowledge Library",
		Type:     "external_http",
		Endpoint: e.baseURL,
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.baseURL+"/api/v1/health", nil)
	if err != nil {
		st.Note = err.Error()
		return st
	}
	resp, err := e.client.Do(req)
	if err != nil {
		st.Note = "Service unreachable (Romy continues with local memory/KB)"
		return st
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		st.Available = true
		st.Note = "Connected via documented HTTP API"
	} else {
		st.Note = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return st
}

func (e *ExternalKnowledgeAdapter) Search(ctx context.Context, query, collection string, limit int) ([]KnowledgeSearchHit, error) {
	u, err := url.Parse(e.baseURL + "/api/v1/search")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	if collection != "" {
		q.Set("collection", collection)
	}
	if limit > 0 {
		q.Set("limit", fmt.Sprintf("%d", limit))
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("external knowledge library returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Hits []KnowledgeSearchHit `json:"hits"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	for i := range payload.Hits {
		payload.Hits[i].AdapterID = e.ID()
	}
	return payload.Hits, nil
}

func chunkDocument(content string, maxChars int) []string {
	if maxChars <= 100 {
		maxChars = 700
	}
	paragraphs := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n\n")
	var chunks []string
	var cur strings.Builder
	for _, rawP := range paragraphs {
		p := strings.TrimSpace(rawP)
		if p == "" {
			continue
		}
		if cur.Len() > 0 && cur.Len()+len(p)+2 > maxChars {
			chunks = append(chunks, cur.String())
			cur.Reset()
		}
		if len(p) > maxChars {
			if cur.Len() > 0 {
				chunks = append(chunks, cur.String())
				cur.Reset()
			}
			for len(p) > maxChars {
				chunks = append(chunks, strings.TrimSpace(p[:maxChars]))
				p = strings.TrimSpace(p[maxChars:])
			}
			if p != "" {
				cur.WriteString(p)
			}
			continue
		}
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(p)
	}
	if cur.Len() > 0 {
		chunks = append(chunks, cur.String())
	}
	if len(chunks) == 0 {
		chunks = append(chunks, content)
	}
	return chunks
}

func truncateRunes(s string, max int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max-1]) + "…"
}
