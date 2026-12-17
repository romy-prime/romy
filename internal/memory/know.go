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
	"sort"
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

// KnowledgeCollection groups related versioned documents on a topic in romy-know.
type KnowledgeCollection struct {
	Name          string    `json:"name"`
	DisplayName   string    `json:"display_name"`
	Description   string    `json:"description,omitempty"`
	Tags          []string  `json:"tags,omitempty"`
	Enabled       bool      `json:"enabled"` // when true, active in automatic romy-think chat recall
	DocumentCount int       `json:"document_count"`
	ChunkCount    int       `json:"chunk_count"`
	CreatedAt     time.Time `json:"created_at,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// KnowledgeCollectionInput creates or updates a curated Topic Knowledge Base.
type KnowledgeCollectionInput struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Enabled     *bool    `json:"enabled,omitempty"`
}

// KnowledgeDocumentUpdateInput edits a document (creating an immutable new version
// when Content changes) or moves it to another Topic Knowledge Base.
type KnowledgeDocumentUpdateInput struct {
	Title      *string  `json:"title,omitempty"`
	Collection *string  `json:"collection,omitempty"`
	Content    *string  `json:"content,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	ChangeNote string   `json:"change_note,omitempty"`
}

// KnowledgeFolderIngestInput batch-imports supported text/code/markdown files
// from a local directory into a Topic Knowledge Base.
type KnowledgeFolderIngestInput struct {
	Collection string   `json:"collection"`
	FolderPath string   `json:"folder_path"`
	Recursive  bool     `json:"recursive"`
	Tags       []string `json:"tags,omitempty"`
}

// KnowledgeFolderIngestReport summarizes one batch folder import.
type KnowledgeFolderIngestReport struct {
	Collection string   `json:"collection"`
	FolderPath string   `json:"folder_path"`
	Added      int      `json:"added"`
	Updated    int      `json:"updated"`
	Unchanged  int      `json:"unchanged"`
	Skipped    int      `json:"skipped"`
	Errors     []string `json:"errors,omitempty"`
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

func (k *Know) UpsertCollection(in KnowledgeCollectionInput) (KnowledgeCollection, error) {
	if k == nil || k.local == nil {
		return KnowledgeCollection{}, errors.New("knowledge store is not initialized")
	}
	return k.local.UpsertCollection(in)
}

func (k *Know) DeleteCollection(name string) error {
	if k == nil || k.local == nil {
		return errors.New("knowledge store is not initialized")
	}
	return k.local.DeleteCollection(name)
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

func (k *Know) UpdateDocument(id string, in KnowledgeDocumentUpdateInput) (KnowledgeDocument, error) {
	if k == nil || k.local == nil {
		return KnowledgeDocument{}, errors.New("knowledge store is not initialized")
	}
	return k.local.UpdateDocument(id, in)
}

func (k *Know) DeleteDocument(id string) error {
	if k == nil || k.local == nil {
		return errors.New("knowledge store is not initialized")
	}
	return k.local.DeleteDocument(id)
}

func (k *Know) IngestFolder(in KnowledgeFolderIngestInput) (KnowledgeFolderIngestReport, error) {
	if k == nil || k.local == nil {
		return KnowledgeFolderIngestReport{}, errors.New("knowledge store is not initialized")
	}
	return k.local.IngestFolder(in)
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
		`CREATE TABLE IF NOT EXISTS kb_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS kb_collections (
			name TEXT PRIMARY KEY,
			display_name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			tags_json TEXT NOT NULL DEFAULT '[]',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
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
	return a.ensureChunkerVersionLocked()
}

const currentChunkerVersion = "5"

// ensureChunkerVersionLocked automatically re-chunks existing documents once
// when upgrading from older mid-line chunking to line- and heading-aware chunking.
func (a *LocalKnowledgeAdapter) ensureChunkerVersionLocked() error {
	rows, err := a.db.Query(`SELECT value FROM kb_meta WHERE key = 'chunker_version' LIMIT 1`)
	if err == nil && len(rows) > 0 && asStr(rows[0][0]) == currentChunkerVersion {
		return nil
	}
	docRows, err := a.db.Query(
		`SELECT d.id, d.collection, d.title, d.tags_json, d.current_version,
		        COALESCE((SELECT content FROM kb_versions WHERE document_id = d.id AND version = d.current_version LIMIT 1), '')
		 FROM kb_documents d`,
	)
	if err == nil {
		for _, r := range docRows {
			docID := asStr(r[0])
			col := asStr(r[1])
			title := asStr(r[2])
			var tags []string
			_ = json.Unmarshal([]byte(asStr(r[3])), &tags)
			ver := int(asInt(r[4]))
			content := asStr(r[5])
			if docID == "" || strings.TrimSpace(content) == "" {
				continue
			}
			_ = a.db.Exec(`DELETE FROM kb_chunks WHERE document_id = ?`, docID)
			_ = a.db.Exec(`DELETE FROM kb_chunks_fts WHERE document_id = ?`, docID)
			chunks := chunkDocument(content, 1600)
			tagsStr := strings.Join(tags, " ")
			for idx, ch := range chunks {
				chunkID, cErr := newID("kchk")
				if cErr != nil {
					continue
				}
				label := fmt.Sprintf("section %d", idx+1)
				_ = a.db.Exec(
					`INSERT INTO kb_chunks (id, document_id, version, chunk_index, section_label, content) VALUES (?, ?, ?, ?, ?, ?)`,
					chunkID, docID, ver, idx+1, label, ch,
				)
				_ = a.db.Exec(
					`INSERT INTO kb_chunks_fts (chunk_id, document_id, collection, title, content, tags) VALUES (?, ?, ?, ?, ?, ?)`,
					chunkID, docID, col, title, ch, tagsStr,
				)
			}
		}
	}
	_ = a.db.Exec(`INSERT OR REPLACE INTO kb_meta (key, value) VALUES ('chunker_version', ?)`, currentChunkerVersion)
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
	collection := normalizeCollectionSlug(in.Collection)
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
		a.ensureCollectionLocked(collection, nowStr)
		if err := a.db.Exec(
			`INSERT INTO kb_documents (id, collection, title, source_type, source_ref, tags_json, current_version, latest_hash, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			docID, collection, title, sourceType, sourceRef, string(tagsJSON), 1, contentHash, nowStr, nowStr,
		); err != nil {
			return KnowledgeDocument{}, false, err
		}
	} else {
		nextVer = existingVer + 1
		a.ensureCollectionLocked(collection, nowStr)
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

	chunks := chunkDocument(content, 1600)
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

func normalizeCollectionSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
			lastDash = false
		} else if r == '-' || r == ' ' || r == '/' {
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "general"
	}
	return res
}

func (a *LocalKnowledgeAdapter) ensureCollectionLocked(slug, nowStr string) {
	slug = normalizeCollectionSlug(slug)
	rows, err := a.db.Query(`SELECT name FROM kb_collections WHERE name = ? LIMIT 1`, slug)
	if err == nil && len(rows) > 0 {
		_ = a.db.Exec(`UPDATE kb_collections SET updated_at = ? WHERE name = ?`, nowStr, slug)
		return
	}
	display := strings.ReplaceAll(slug, "-", " ")
	display = strings.ReplaceAll(display, "_", " ")
	if len(display) > 0 {
		display = strings.ToUpper(display[:1]) + display[1:]
	}
	_ = a.db.Exec(
		`INSERT OR IGNORE INTO kb_collections (name, display_name, description, tags_json, enabled, created_at, updated_at)
		 VALUES (?, ?, '', '[]', 1, ?, ?)`,
		slug, display, nowStr, nowStr,
	)
}

func (a *LocalKnowledgeAdapter) UpsertCollection(in KnowledgeCollectionInput) (KnowledgeCollection, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil {
		return KnowledgeCollection{}, errors.New("knowledge store is closed")
	}
	rawName := strings.TrimSpace(in.Name)
	if rawName == "" && strings.TrimSpace(in.DisplayName) != "" {
		rawName = in.DisplayName
	}
	if rawName == "" {
		return KnowledgeCollection{}, errors.New("knowledge base name is required")
	}
	slug := normalizeCollectionSlug(rawName)
	display := strings.TrimSpace(in.DisplayName)
	if display == "" {
		display = rawName
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	rows, err := a.db.Query(`SELECT display_name, description, tags_json, enabled, created_at FROM kb_collections WHERE name = ? LIMIT 1`, slug)
	if err != nil {
		return KnowledgeCollection{}, err
	}
	if len(rows) == 0 {
		enabled := true
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		tagsJSON, _ := json.Marshal(normalizeTags(in.Tags))
		if err := a.db.Exec(
			`INSERT INTO kb_collections (name, display_name, description, tags_json, enabled, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			slug, display, strings.TrimSpace(in.Description), string(tagsJSON), enabled, nowStr, nowStr,
		); err != nil {
			return KnowledgeCollection{}, err
		}
	} else {
		curDisplay := asStr(rows[0][0])
		curDesc := asStr(rows[0][1])
		curTagsJSON := asStr(rows[0][2])
		curEnabled := asInt(rows[0][3]) != 0

		if strings.TrimSpace(in.DisplayName) != "" {
			curDisplay = strings.TrimSpace(in.DisplayName)
		}
		if in.Description != "" {
			curDesc = strings.TrimSpace(in.Description)
		}
		if in.Tags != nil {
			b, _ := json.Marshal(normalizeTags(in.Tags))
			curTagsJSON = string(b)
		}
		if in.Enabled != nil {
			curEnabled = *in.Enabled
		}
		if err := a.db.Exec(
			`UPDATE kb_collections SET display_name = ?, description = ?, tags_json = ?, enabled = ?, updated_at = ? WHERE name = ?`,
			curDisplay, curDesc, curTagsJSON, curEnabled, nowStr, slug,
		); err != nil {
			return KnowledgeCollection{}, err
		}
	}
	cols, err := a.collectionsLocked()
	if err != nil {
		return KnowledgeCollection{}, err
	}
	for _, c := range cols {
		if c.Name == slug {
			return c, nil
		}
	}
	return KnowledgeCollection{Name: slug, DisplayName: display, Enabled: true, UpdatedAt: now}, nil
}

func (a *LocalKnowledgeAdapter) DeleteCollection(name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil {
		return errors.New("knowledge store is closed")
	}
	slug := normalizeCollectionSlug(name)
	_ = a.db.Exec(`DELETE FROM kb_chunks_fts WHERE collection = ?`, slug)
	_ = a.db.Exec(`DELETE FROM kb_documents WHERE collection = ?`, slug)
	return a.db.Exec(`DELETE FROM kb_collections WHERE name = ?`, slug)
}

func (a *LocalKnowledgeAdapter) UpdateDocument(id string, in KnowledgeDocumentUpdateInput) (KnowledgeDocument, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil {
		return KnowledgeDocument{}, errors.New("knowledge store is closed")
	}
	doc, found, err := a.getDocLocked(strings.TrimSpace(id))
	if err != nil {
		return KnowledgeDocument{}, err
	}
	if !found {
		return KnowledgeDocument{}, fmt.Errorf("knowledge document %q not found", id)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	title := doc.Title
	if in.Title != nil && strings.TrimSpace(*in.Title) != "" {
		title = strings.TrimSpace(*in.Title)
	}
	col := doc.Collection
	if in.Collection != nil && strings.TrimSpace(*in.Collection) != "" {
		col = normalizeCollectionSlug(*in.Collection)
		a.ensureCollectionLocked(col, nowStr)
	}
	tags := doc.Tags
	if in.Tags != nil {
		tags = normalizeTags(in.Tags)
	}
	tagsJSON, _ := json.Marshal(tags)

	nextVer := doc.CurrentVersion
	latestHash := doc.LatestHash
	latestContent := ""
	if len(doc.Versions) > 0 {
		latestContent = doc.Versions[len(doc.Versions)-1].Content
	}
	contentChanged := false
	if in.Content != nil {
		trimmed := strings.TrimSpace(*in.Content)
		if trimmed != "" {
			h := sha256.Sum256([]byte(trimmed))
			newHash := hex.EncodeToString(h[:])
			if newHash != latestHash {
				nextVer++
				latestHash = newHash
				latestContent = trimmed
				contentChanged = true
				verID, vErr := newID("kver")
				if vErr != nil {
					return KnowledgeDocument{}, vErr
				}
				if err := a.db.Exec(
					`INSERT INTO kb_versions (id, document_id, version, content_hash, content, change_note, provenance, created_at)
					 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
					verID, doc.ID, nextVer, latestHash, trimmed,
					nonEmpty(strings.TrimSpace(in.ChangeNote), "Edited in Knowledge Base Builder"),
					"user-edit", nowStr,
				); err != nil {
					return KnowledgeDocument{}, err
				}
			}
		}
	}

	if err := a.db.Exec(
		`UPDATE kb_documents SET collection = ?, title = ?, tags_json = ?, current_version = ?, latest_hash = ?, updated_at = ? WHERE id = ?`,
		col, title, string(tagsJSON), nextVer, latestHash, nowStr, doc.ID,
	); err != nil {
		return KnowledgeDocument{}, err
	}

	// Rebuild FTS chunks if content, title, collection, or tags changed.
	if contentChanged || title != doc.Title || col != doc.Collection || in.Tags != nil {
		_ = a.db.Exec(`DELETE FROM kb_chunks WHERE document_id = ?`, doc.ID)
		_ = a.db.Exec(`DELETE FROM kb_chunks_fts WHERE document_id = ?`, doc.ID)
		chunks := chunkDocument(latestContent, 1600)
		tagsStr := strings.Join(tags, " ")
		for idx, ch := range chunks {
			chunkID, cErr := newID("kchk")
			if cErr != nil {
				return KnowledgeDocument{}, cErr
			}
			label := fmt.Sprintf("section %d", idx+1)
			_ = a.db.Exec(
				`INSERT INTO kb_chunks (id, document_id, version, chunk_index, section_label, content) VALUES (?, ?, ?, ?, ?, ?)`,
				chunkID, doc.ID, nextVer, idx+1, label, ch,
			)
			_ = a.db.Exec(
				`INSERT INTO kb_chunks_fts (chunk_id, document_id, collection, title, content, tags) VALUES (?, ?, ?, ?, ?, ?)`,
				chunkID, doc.ID, col, title, ch, tagsStr,
			)
		}
	}

	updated, _, err := a.getDocLocked(doc.ID)
	return updated, err
}

func (a *LocalKnowledgeAdapter) DeleteDocument(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil {
		return errors.New("knowledge store is closed")
	}
	id = strings.TrimSpace(id)
	_, found, err := a.getDocLocked(id)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("knowledge document %q not found", id)
	}
	_ = a.db.Exec(`DELETE FROM kb_chunks_fts WHERE document_id = ?`, id)
	return a.db.Exec(`DELETE FROM kb_documents WHERE id = ?`, id)
}

var supportedIntakeExts = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".rst": true, ".org": true,
	".conf": true, ".cfg": true, ".ini": true, ".toml": true, ".yaml": true, ".yml": true,
	".json": true, ".csv": true, ".tsv": true, ".log": true,
	".go": true, ".py": true, ".cpp": true, ".cc": true, ".c": true, ".h": true, ".hpp": true,
	".rs": true, ".js": true, ".ts": true, ".html": true, ".css": true, ".sh": true, ".ebuild": true,
}

func (a *LocalKnowledgeAdapter) IngestFolder(in KnowledgeFolderIngestInput) (KnowledgeFolderIngestReport, error) {
	col := normalizeCollectionSlug(in.Collection)
	folder := filepath.Clean(strings.TrimSpace(in.FolderPath))
	if folder == "" {
		return KnowledgeFolderIngestReport{}, errors.New("folder_path is required")
	}
	info, err := os.Stat(folder)
	if err != nil {
		return KnowledgeFolderIngestReport{}, fmt.Errorf("stat folder: %w", err)
	}
	if !info.IsDir() {
		return KnowledgeFolderIngestReport{}, errors.New("folder_path must be a directory")
	}
	_, _ = a.UpsertCollection(KnowledgeCollectionInput{Name: col})

	rep := KnowledgeFolderIngestReport{
		Collection: col,
		FolderPath: folder,
	}

	var files []string
	walkErr := filepath.WalkDir(folder, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %v", p, err))
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != folder {
				if strings.HasPrefix(name, ".") || name == "node_modules" || name == "build" || name == "__pycache__" {
					return filepath.SkipDir
				}
				if !in.Recursive {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			rep.Skipped++
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if !supportedIntakeExts[ext] {
			rep.Skipped++
			return nil
		}
		files = append(files, p)
		if len(files) >= 500 {
			return filepath.SkipAll
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, filepath.SkipAll) {
		return rep, walkErr
	}

	for _, fpath := range files {
		st, sErr := os.Stat(fpath)
		if sErr != nil || st.Size() == 0 || st.Size() > 2*1024*1024 {
			rep.Skipped++
			continue
		}
		raw, rErr := os.ReadFile(fpath)
		if rErr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %v", filepath.Base(fpath), rErr))
			continue
		}
		rel, _ := filepath.Rel(folder, fpath)
		if rel == "" {
			rel = filepath.Base(fpath)
		}
		doc, changed, iErr := a.Ingest(KnowledgeIngestInput{
			Collection: col,
			Title:      rel,
			Content:    string(raw),
			SourceType: "file",
			SourceRef:  fpath,
			Tags:       in.Tags,
			ChangeNote: "Imported from folder " + filepath.Base(folder),
			Provenance: "folder-import:" + folder,
		})
		if iErr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %v", rel, iErr))
			continue
		}
		if !changed {
			rep.Unchanged++
		} else if doc.CurrentVersion == 1 {
			rep.Added++
		} else {
			rep.Updated++
		}
	}
	return rep, nil
}

func (a *LocalKnowledgeAdapter) Collections() ([]KnowledgeCollection, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.db == nil {
		return nil, errors.New("knowledge store is closed")
	}
	return a.collectionsLocked()
}

func (a *LocalKnowledgeAdapter) collectionsLocked() ([]KnowledgeCollection, error) {
	// Backfill any collections referenced in kb_documents that don't yet have a kb_collections row.
	docCols, err := a.db.Query(`SELECT DISTINCT collection FROM kb_documents`)
	if err == nil {
		nowStr := time.Now().UTC().Format(time.RFC3339Nano)
		for _, r := range docCols {
			if c := asStr(r[0]); c != "" {
				a.ensureCollectionLocked(c, nowStr)
			}
		}
	}

	rows, err := a.db.Query(
		`SELECT c.name, c.display_name, c.description, c.tags_json, c.enabled, c.created_at, c.updated_at,
		        (SELECT COUNT(*) FROM kb_documents d WHERE d.collection = c.name),
		        (SELECT COUNT(*) FROM kb_chunks ch JOIN kb_documents d ON d.id = ch.document_id WHERE d.collection = c.name)
		 FROM kb_collections c
		 ORDER BY c.enabled DESC, c.display_name ASC`,
	)
	if err != nil {
		return nil, err
	}
	out := make([]KnowledgeCollection, 0, len(rows))
	for _, r := range rows {
		var tags []string
		_ = json.Unmarshal([]byte(asStr(r[3])), &tags)
		out = append(out, KnowledgeCollection{
			Name:          asStr(r[0]),
			DisplayName:   asStr(r[1]),
			Description:   asStr(r[2]),
			Tags:          tags,
			Enabled:       asInt(r[4]) != 0,
			CreatedAt:     parseTS(asStr(r[5])),
			UpdatedAt:     parseTS(asStr(r[6])),
			DocumentCount: int(asInt(r[7])),
			ChunkCount:    int(asInt(r[8])),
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
		col = normalizeCollectionSlug(col)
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
	concepts := expandQueryConcepts(query)
	ftsExpr := buildConceptFTSQuery(concepts)
	if ftsExpr == "" {
		return []KnowledgeSearchHit{}, nil
	}

	candLimit := limit * 20
	if candLimit < 80 {
		candLimit = 80
	}
	var args []any
	sqlStr := `SELECT c.document_id, d.collection, d.title, c.version, c.chunk_index, c.section_label, c.content, d.source_ref, bm25(kb_chunks_fts), d.source_type
	           FROM kb_chunks_fts f
	           JOIN kb_chunks c ON c.id = f.chunk_id
	           JOIN kb_documents d ON d.id = c.document_id
	           LEFT JOIN kb_collections col ON col.name = d.collection
	           WHERE kb_chunks_fts MATCH ?`
	args = append(args, ftsExpr)
	if col := strings.ToLower(strings.TrimSpace(collection)); col != "" && col != "all" {
		sqlStr += ` AND d.collection = ?`
		args = append(args, normalizeCollectionSlug(col))
	} else {
		// When searching across all KBs automatically, respect each topic's Enabled toggle!
		sqlStr += ` AND COALESCE(col.enabled, 1) = 1`
	}
	sqlStr += ` ORDER BY bm25(kb_chunks_fts) ASC LIMIT ?`
	args = append(args, candLimit)

	rows, err := a.db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}

	type scoredHit struct {
		hit      KnowledgeSearchHit
		coverage float64
		bm25Rank int
	}
	scored := make([]scoredHit, 0, len(rows))
	for i, r := range rows {
		col := asStr(r[1])
		title := asStr(r[2])
		ver := int(asInt(r[3]))
		cIdx := int(asInt(r[4]))
		secLabel := asStr(r[5])
		chunkText := asStr(r[6])
		sourceType := asStr(r[9])
		citation := fmt.Sprintf("kb:%s/%s (v%d, %s)", col, title, ver, secLabel)

		// Score body content primarily (with title as secondary) so boilerplate SDK
		// files that merely contain the product name in their folder path don't tie
		// with actual documentation chunks matching the user's question!
		bodyCov, bodyMatched, bodySpecific := scoreChunkConcepts(chunkText, concepts)
		allCov, allMatched, allSpecific := scoreChunkConcepts(title+"\n"+chunkText, concepts)
		// Relevance cutoff: if the query has specific (non-generic) concepts (e.g.
		// "ireland", "msp3526", "gentoo"), drop unrelated chunks that match zero
		// specific concepts (only generic filler words like "time", "right", "now")!
		if hasSpecificConcepts(concepts) && allSpecific == 0 {
			continue
		}
		if bodyMatched == 0 && allMatched == 0 {
			continue
		}
		_ = bodySpecific
		covScore := bodyCov*0.75 + allCov*0.25
		docBias := knowledgeDocumentQualityBias(title, sourceType)
		// Combine distinct concept coverage (primary), doc-type quality bias, and BM25 tiebreaker.
		finalScore := covScore + docBias + (0.25 / (1.0 + float64(i)*0.15))
		scored = append(scored, scoredHit{
			hit: KnowledgeSearchHit{
				AdapterID:  a.ID(),
				DocumentID: asStr(r[0]),
				Collection: col,
				Title:      title,
				Version:    ver,
				ChunkIndex: cIdx,
				Excerpt:    extractBestExcerpt(chunkText, concepts, 1400),
				Citation:   citation,
				SourceRef:  asStr(r[7]),
				Score:      finalScore,
			},
			coverage: float64(max(bodyMatched, allMatched)),
			bm25Rank: i,
		})
	}

	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].hit.Score != scored[j].hit.Score {
			return scored[i].hit.Score > scored[j].hit.Score
		}
		return scored[i].bm25Rank < scored[j].bm25Rank
	})

	// Per-document diversity: pick top chunk per distinct document first so one
	// 350-chunk header file can never crowd out datasheets, manuals, or guides!
	out := make([]KnowledgeSearchHit, 0, limit)
	seenDocs := map[string]int{}
	var overflow []scoredHit
	for _, s := range scored {
		if seenDocs[s.hit.DocumentID] == 0 {
			seenDocs[s.hit.DocumentID]++
			out = append(out, s.hit)
			if len(out) >= limit {
				break
			}
		} else {
			overflow = append(overflow, s)
		}
	}
	for _, s := range overflow {
		if len(out) >= limit {
			break
		}
		if seenDocs[s.hit.DocumentID] < 2 {
			seenDocs[s.hit.DocumentID]++
			out = append(out, s.hit)
		}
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

// chunkDocument splits text on paragraph and line boundaries (never slicing a
// line mid-word/mid-address) and carries short section headings (e.g. "PCIE",
// "USB", "# Network") onto continuation chunks so retrieval always knows which
// section a chunk belongs to.
func chunkDocument(content string, maxChars int) []string {
	if maxChars <= 100 {
		maxChars = 1600
	}
	content = compactTablePadding(content)
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var chunks []string
	var cur strings.Builder
	activeHeading := ""
	hasBody := false

	flush := func() {
		txt := strings.TrimSpace(cur.String())
		if txt != "" {
			chunks = append(chunks, txt)
		}
		cur.Reset()
		hasBody = false
	}

	startWithHeading := func() {
		if activeHeading != "" && cur.Len() == 0 {
			cur.WriteString("[Section: ")
			cur.WriteString(activeHeading)
			cur.WriteByte(']')
		}
	}

	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, " \t")
		trimmed := strings.TrimSpace(line)

		if trimmed == "" {
			if cur.Len() > maxChars/2 {
				flush()
			} else if cur.Len() > 0 {
				cur.WriteString("\n")
			}
			continue
		}

		// Headings are context for the following passage, never searchable
		// passages by themselves. This prevents title-only FTS5 hits.
		if looksLikeSectionHeading(trimmed) {
			if cur.Len() > 0 {
				flush()
			}
			activeHeading = strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			continue
		}

		// Every chunk begins with its active heading, including chunks that
		// start after a paragraph boundary or a size-based flush.
		if cur.Len() == 0 {
			startWithHeading()
		}
		// Do not flush a heading label before the first body line, even when
		// that indivisible line is longer than the preferred chunk size.
		if hasBody && cur.Len()+len(line)+1 > maxChars {
			flush()
			startWithHeading()
		}

		if cur.Len() > 0 {
			cur.WriteByte('\n')
		}
		cur.WriteString(line)
		hasBody = true
	}
	flush()
	// Deliberately do not fall back to raw content: a document containing
	// headings only is not useful evidence and must not become a heading-only
	// search result.
	return chunks
}

func compactTablePadding(raw string) string {
	// Collapse excessive horizontal whitespace from `pdftotext -layout` tables
	// (e.g. 40 spaces between pin number, name, and description) into compact
	// " | " separators so full multi-row pinout tables fit cleanly in one chunk.
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" {
			lines[i] = ""
			continue
		}
		var b strings.Builder
		spaces := 0
		for _, r := range trimmed {
			if r == ' ' || r == '\t' {
				spaces++
				continue
			}
			if spaces >= 3 {
				b.WriteString(" | ")
			} else if spaces > 0 {
				b.WriteByte(' ')
			}
			spaces = 0
			b.WriteRune(r)
		}
		lines[i] = b.String()
	}
	return strings.Join(lines, "\n")
}

func looksLikeSectionHeading(line string) bool {
	if line == "" || len(line) > 56 {
		return false
	}
	if strings.HasPrefix(line, "#") {
		return true
	}
	// Numbered section headings such as "2. Interface Description" or "6.2. FAQ"
	// (never match table rows containing '|' or full sentences ending with '.').
	if looksLikeNumberedHeading(line) {
		return true
	}
	// Short standalone heading without PCI addresses or colons (e.g. "PCIE", "USB", "Storage", "GPU").
	if strings.ContainsAny(line, ":;,.()[]{}/\\=|") {
		return false
	}
	words := strings.Fields(line)
	return len(words) >= 1 && len(words) <= 4
}

func looksLikeNumberedHeading(line string) bool {
	if strings.ContainsAny(line, "|=:;") || strings.HasSuffix(line, ".") {
		return false
	}
	i := 0
	for i < len(line) && ((line[i] >= '0' && line[i] <= '9') || line[i] == '.') {
		i++
	}
	if i == 0 || i >= len(line) || line[i] != ' ' || !strings.Contains(line[:i], ".") {
		return false
	}
	rest := strings.TrimSpace(line[i:])
	if rest == "" || rest[0] < 'A' || rest[0] > 'Z' {
		return false
	}
	words := strings.Fields(rest)
	return len(words) >= 1 && len(words) <= 6
}

type queryConcept struct {
	Primary string
	Terms   []string
	Weight  float64
}

var domainSynonyms = map[string][]string{
	"wireless":  {"wireless", "wi-fi", "wifi", "wlan", "802.11", "network"},
	"wifi":      {"wi-fi", "wifi", "wireless", "wlan", "802.11", "network"},
	"wi-fi":     {"wi-fi", "wifi", "wireless", "wlan", "802.11", "network"},
	"wlan":      {"wlan", "wi-fi", "wifi", "wireless", "network"},
	"pcie":      {"pcie", "pci"},
	"pci":       {"pci", "pcie"},
	"ethernet":  {"ethernet", "gbe", "rtl", "nic", "lan"},
	"gpu":       {"gpu", "vga", "nvidia", "radeon", "graphics", "geforce"},
	"graphics":  {"graphics", "vga", "gpu", "nvidia", "radeon"},
	"ssd":       {"ssd", "nvme", "non-volatile", "micron", "crucial"},
	"nvme":      {"nvme", "ssd", "non-volatile"},
	"storage":   {"storage", "nvme", "sata", "ssd", "hdd"},
	"disk":      {"disk", "nvme", "sata", "ssd", "hdd"},
	"audio":     {"audio", "sound", "hda"},
	"sound":     {"sound", "audio", "hda"},
	"bluetooth":   {"bluetooth", "bt", "ax210"},
	"adapter":     {"adapter", "controller", "card", "receiver", "device"},
	"card":        {"card", "controller", "adapter", "device"},
	"pinout":      {"pinout", "pin", "pins", "wiring", "vcc", "gnd", "mosi", "miso", "sck", "sclk", "cs", "dc", "rst", "led", "interface", "connector"},
	"pin":         {"pin", "pins", "pinout", "wiring", "vcc", "gnd", "mosi", "sck", "cs", "dc", "rst"},
	"pins":        {"pins", "pin", "pinout", "wiring", "vcc", "gnd", "mosi", "sck", "cs", "dc", "rst"},
	"wiring":      {"wiring", "pinout", "pin", "pins", "connection", "vcc", "gnd", "mosi", "sck"},
	"schematic":   {"schematic", "pinout", "circuit", "wiring", "diagram", "pin"},
	"datasheet":   {"datasheet", "specification", "spec", "pinout", "manual", "instructions"},
	"display":     {"display", "lcd", "tft", "screen", "spi", "st7796"},
	"touch":       {"touch", "ft6336", "ctp", "touchscreen", "i2c", "sda", "scl"},
	"use":         {"use", "package.use", "portage", "make.conf"},
	"flag":        {"flag", "flags", "package.use", "use", "portage"},
	"flags":       {"flags", "flag", "package.use", "use", "portage"},
	"gentoo":      {"gentoo", "portage", "package.use", "emerge", "make.conf"},
	"portage":     {"portage", "package.use", "gentoo", "emerge", "make.conf"},
	"kernel":      {"kernel", "gentoo-kernel", "sys-kernel", "package.use"},
}

var genericQueryTokens = map[string]bool{
	"tell": true, "device": true, "adapter": true, "card": true, "show": true,
	"list": true, "find": true, "which": true, "what": true, "machine": true,
	"system": true, "computer": true, "specs": true, "hardware": true, "teh": true,
	"hey": true, "romy": true, "give": true, "inch": true, "module": true, "please": true,
	"correct": true, "way": true, "add": true, "change": true, "cahnge": true, "set": true,
	"time": true, "right": true, "now": true, "today": true, "weather": true, "forecast": true,
	"current": true, "there": true, "here": true, "whats": true, "how": true, "live": true,
}

func knowledgeDocumentQualityBias(title, sourceType string) float64 {
	lowTitle := strings.ToLower(title)
	lowSrc := strings.ToLower(sourceType)
	bias := 0.0
	if strings.Contains(lowSrc, "pdf") || strings.Contains(lowSrc, "document") || strings.Contains(lowSrc, "ebook") || strings.Contains(lowSrc, "mesh3d") || lowSrc == "note" {
		bias += 0.30
	}
	for _, good := range []string{"instruction", "manual", "datasheet", "schematic", "pinout", "readme", "spec"} {
		if strings.Contains(lowTitle, good) {
			bias += 0.25
			break
		}
	}
	if strings.HasSuffix(lowTitle, "_en") || strings.Contains(lowTitle, "_en_") {
		bias += 0.22
	} else if strings.HasSuffix(lowTitle, "_cn") || strings.Contains(lowTitle, "_cn_") {
		bias -= 0.12
	}
	for _, boiler := range []string{"fwlib/", "/fwlib", "core_cm", "cmsis", "stdperiph", "hal_driver"} {
		if strings.Contains(lowTitle, boiler) {
			bias -= 0.45
			break
		}
	}
	return bias
}

// matchFuzzySynonym repairs 1-character typing slips (e.g. "opinout" -> "pinout",
// "schematc" -> "schematic") against known domainSynonyms keys cleanly.
func matchFuzzySynonym(tok string) ([]string, bool) {
	if syns, ok := domainSynonyms[tok]; ok {
		return syns, true
	}
	if len(tok) < 5 {
		return nil, false
	}
	for key, syns := range domainSynonyms {
		if len(key) < 5 {
			continue
		}
		if editDistanceAtMostOne(tok, key) {
			return syns, true
		}
	}
	return nil, false
}

func editDistanceAtMostOne(a, b string) bool {
	la, lb := len(a), len(b)
	diff := la - lb
	if diff < -1 || diff > 1 {
		return false
	}
	i, j, edits := 0, 0, 0
	for i < la && j < lb {
		if a[i] == b[j] {
			i++
			j++
			continue
		}
		edits++
		if edits > 1 {
			return false
		}
		// Adjacent-character transposition (Damerau-Levenshtein <= 1, e.g. "getnoo" <-> "gentoo").
		if la == lb && i+1 < la && a[i] == b[j+1] && a[i+1] == b[j] {
			i += 2
			j += 2
			continue
		}
		if la > lb {
			i++
		} else if lb > la {
			j++
		} else {
			i++
			j++
		}
	}
	if i < la || j < lb {
		edits++
	}
	return edits <= 1
}

func expandQueryConcepts(raw string) []queryConcept {
	// Lightly repair accidental single-letter splits like "w ireless" -> "wireless".
	normalized := strings.ReplaceAll(strings.ToLower(raw), "w ireless", "wireless")
	normalized = strings.ReplaceAll(normalized, "dadapter", "adapter")
	tokens := extractSearchTokens(normalized)
	if len(tokens) == 0 {
		return nil
	}
	concepts := make([]queryConcept, 0, len(tokens)*2)
	seenPrimary := map[string]bool{}
	addConcept := func(tok string, weightOverride float64) {
		if tok == "" || len(tok) < 3 || seenPrimary[tok] {
			return
		}
		if tok == "tell" || tok == "teh" || tok == "hey" || tok == "romy" || tok == "give" || tok == "please" {
			return
		}
		seenPrimary[tok] = true
		terms := []string{tok}
		if syns, ok := matchFuzzySynonym(tok); ok {
			terms = append([]string(nil), syns...)
		}
		weight := 1.0
		if genericQueryTokens[tok] {
			weight = 0.25
		}
		if weightOverride > 0 && weightOverride < weight {
			weight = weightOverride
		}
		concepts = append(concepts, queryConcept{Primary: tok, Terms: terms, Weight: weight})
	}
	for _, tok := range tokens {
		addConcept(tok, 0)
		if strings.Contains(tok, "-") {
			for _, sub := range strings.Split(tok, "-") {
				if sub != "" && !stopWords[sub] {
					addConcept(sub, 0.85)
				}
			}
		}
	}
	if len(concepts) == 0 {
		for _, tok := range tokens {
			concepts = append(concepts, queryConcept{Primary: tok, Terms: []string{tok}, Weight: 1.0})
		}
	}
	return concepts
}

func buildConceptFTSQuery(concepts []queryConcept) string {
	seen := map[string]bool{}
	var parts []string
	for _, c := range concepts {
		for _, t := range c.Terms {
			clean := strings.TrimSpace(t)
			if clean == "" || seen[clean] {
				continue
			}
			seen[clean] = true
			quoted := `"` + strings.ReplaceAll(clean, `"`, "") + `"`
			if len(clean) >= 5 {
				parts = append(parts, quoted+"*")
			} else {
				parts = append(parts, quoted)
			}
		}
	}
	return strings.Join(parts, " OR ")
}

func hasSpecificConcepts(concepts []queryConcept) bool {
	for _, c := range concepts {
		if c.Weight >= 0.5 {
			return true
		}
	}
	return false
}

func isWordASCII(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

// containsTerm matches short acronyms/tokens (<=4 chars like "usa", "pin", "use",
// "spi") on word boundaries so "usa" never falsely matches "usart" or "usable",
// while longer terms allow natural suffix/stem matches.
func containsTerm(lowText, term string) bool {
	if term == "" {
		return false
	}
	if len(term) > 4 || strings.ContainsAny(term, ".-_/") {
		return strings.Contains(lowText, term)
	}
	offset := 0
	for {
		idx := strings.Index(lowText[offset:], term)
		if idx < 0 {
			return false
		}
		abs := offset + idx
		leftOK := abs == 0 || !isWordASCII(lowText[abs-1])
		end := abs + len(term)
		rightOK := end >= len(lowText) || !isWordASCII(lowText[end])
		if leftOK && rightOK {
			return true
		}
		offset = abs + 1
		if offset >= len(lowText) {
			return false
		}
	}
}

func scoreChunkConcepts(text string, concepts []queryConcept) (float64, int, int) {
	if len(concepts) == 0 {
		return 0, 0, 0
	}
	low := strings.ToLower(text)
	var score float64
	var totalWeight float64
	matched := 0
	specificMatched := 0
	for _, c := range concepts {
		totalWeight += c.Weight
		bestTermScore := 0.0
		for idx, t := range c.Terms {
			if containsTerm(low, t) {
				// Exact primary term gets full weight; close synonym gets 0.9x.
				mult := 1.0
				if idx > 0 {
					mult = 0.9
				}
				if mult > bestTermScore {
					bestTermScore = mult
				}
			}
		}
		if bestTermScore > 0 {
			matched++
			if c.Weight >= 0.5 {
				specificMatched++
			}
			score += c.Weight * bestTermScore
		}
	}
	if totalWeight > 0 {
		score = score / totalWeight
	}
	// Bonus for matching multiple distinct concepts in the same chunk (e.g. BOTH PCIE and Wi-Fi!).
	if matched >= 2 {
		score += float64(matched-1) * 0.45
	}
	return score, matched, specificMatched
}

// extractBestExcerpt centers the returned snippet window around the line(s)
// matching the most specific query concepts (using inverse line frequency so
// rare answer terms like "wi-fi" beat repeated background terms like "pcie" or
// "devices" when choosing which lines of a chunk to display).
func extractBestExcerpt(chunk string, concepts []queryConcept, maxChars int) string {
	chunk = strings.TrimSpace(chunk)
	if len([]rune(chunk)) <= maxChars {
		return chunk
	}
	lines := strings.Split(chunk, "\n")
	if len(lines) <= 2 {
		return truncateRunes(chunk, maxChars)
	}

	// Count how many lines in this chunk match each concept (inverse line frequency).
	lineHits := make([]int, len(concepts))
	lineMatched := make([][]bool, len(lines))
	for i, line := range lines {
		low := strings.ToLower(line)
		lineMatched[i] = make([]bool, len(concepts))
		for ci, c := range concepts {
			for _, t := range c.Terms {
				if containsTerm(low, t) {
					lineMatched[i][ci] = true
					lineHits[ci]++
					break
				}
			}
		}
	}

	bestIdx := 0
	bestScore := -1.0
	for i := range lines {
		s := 0.0
		for ci, c := range concepts {
			if !lineMatched[i][ci] || lineHits[ci] == 0 {
				continue
			}
			// Lines matching a concept that occurs on only 1 line in the chunk get full IDF boost!
			idf := 1.0 / float64(lineHits[ci])
			s += c.Weight * (0.3 + 2.0*idf)
		}
		if s > bestScore {
			bestScore = s
			bestIdx = i
		}
	}

	// Build a clean window starting 1 line before bestIdx (and preserving [Section: ...] header if present).
	var out strings.Builder
	start := bestIdx - 1
	if start < 0 {
		start = 0
	}
	if start > 0 && strings.HasPrefix(lines[0], "[Section:") {
		out.WriteString(lines[0])
		out.WriteByte('\n')
	}
	for i := start; i < len(lines); i++ {
		if out.Len()+len(lines[i])+1 > maxChars && i > bestIdx {
			out.WriteString("\n…")
			break
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(lines[i])
	}
	return truncateRunes(out.String(), maxChars)
}

func truncateRunes(s string, max int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max-1]) + "…"
}
