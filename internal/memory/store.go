package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"romy/internal/sqlite"
)

// Store is the durable SQLite + FTS5 metadata, index, provenance, relation,
// revision, and curation-queue store residing on Romy's Warm SSD tier.
type Store struct {
	mu   sync.Mutex
	path string
	db   *sqlite.DB
}

func OpenStore(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		path = ":memory:"
	}
	db, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}
	s := &Store{path: path, db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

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

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS memory_records (
			id TEXT PRIMARY KEY,
			content_hash TEXT NOT NULL,
			tier TEXT NOT NULL DEFAULT 'warm',
			kind TEXT NOT NULL DEFAULT 'fact',
			modality TEXT NOT NULL DEFAULT 'text',
			title TEXT NOT NULL,
			content TEXT NOT NULL,
			raw_content TEXT NOT NULL,
			summary TEXT NOT NULL DEFAULT '',
			tags_json TEXT NOT NULL DEFAULT '[]',
			provenance_json TEXT NOT NULL DEFAULT '{}',
			supersedes_id TEXT NOT NULL DEFAULT '',
			pinned INTEGER NOT NULL DEFAULT 0,
			importance REAL NOT NULL DEFAULT 0.5,
			reuse_count INTEGER NOT NULL DEFAULT 0,
			archived_path TEXT NOT NULL DEFAULT '',
			last_accessed_at TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_memory_records_hash ON memory_records(content_hash)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_records_tier ON memory_records(tier, last_accessed_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_records_kind ON memory_records(kind, updated_at DESC)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS memory_records_fts USING fts5(
			record_id UNINDEXED,
			title,
			content,
			summary,
			tags
		)`,
		`CREATE TABLE IF NOT EXISTS memory_revisions (
			id TEXT PRIMARY KEY,
			record_id TEXT NOT NULL REFERENCES memory_records(id) ON DELETE CASCADE,
			revision_kind TEXT NOT NULL,
			previous_value TEXT NOT NULL DEFAULT '',
			proposed_value TEXT NOT NULL,
			rationale TEXT NOT NULL DEFAULT '',
			provenance_json TEXT NOT NULL DEFAULT '{}',
			applied INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_revisions_rec ON memory_revisions(record_id, created_at ASC)`,
		`CREATE TABLE IF NOT EXISTS memory_relations (
			id TEXT PRIMARY KEY,
			from_id TEXT NOT NULL REFERENCES memory_records(id) ON DELETE CASCADE,
			to_id TEXT NOT NULL REFERENCES memory_records(id) ON DELETE CASCADE,
			rel_type TEXT NOT NULL,
			weight REAL NOT NULL DEFAULT 0.7,
			rationale TEXT NOT NULL DEFAULT '',
			provenance TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_relations_from ON memory_relations(from_id)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_relations_to ON memory_relations(to_id)`,
		`CREATE TABLE IF NOT EXISTS memory_media (
			id TEXT PRIMARY KEY,
			record_id TEXT NOT NULL REFERENCES memory_records(id) ON DELETE CASCADE,
			filename TEXT NOT NULL,
			mime_type TEXT NOT NULL,
			original_path TEXT NOT NULL,
			original_bytes INTEGER NOT NULL DEFAULT 0,
			original_sha256 TEXT NOT NULL,
			webp_path TEXT NOT NULL DEFAULT '',
			webp_bytes INTEGER NOT NULL DEFAULT 0,
			webp_status TEXT NOT NULL DEFAULT 'fallback_original',
			width INTEGER NOT NULL DEFAULT 0,
			height INTEGER NOT NULL DEFAULT 0,
			webp_width INTEGER NOT NULL DEFAULT 0,
			webp_height INTEGER NOT NULL DEFAULT 0,
			caption TEXT NOT NULL DEFAULT '',
			metadata_json TEXT NOT NULL DEFAULT '{}',
			tier TEXT NOT NULL DEFAULT 'warm',
			archived_path TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_media_rec ON memory_media(record_id)`,
		`CREATE TABLE IF NOT EXISTS curation_queue (
			id TEXT PRIMARY KEY,
			job_kind TEXT NOT NULL,
			session_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			payload TEXT NOT NULL DEFAULT '',
			proposed_json TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '',
			model_used TEXT NOT NULL DEFAULT '',
			attempts INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_curation_queue_status ON curation_queue(status, updated_at DESC)`,
	}
	for _, stmt := range stmts {
		if err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate memory schema: %w", err)
		}
	}
	return nil
}

func computeContentHash(kind, modality, content, mediaSHA string) string {
	norm := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(content)), " "))
	h := sha256.Sum256([]byte(kind + "|" + modality + "|" + norm + "|" + mediaSHA))
	return hex.EncodeToString(h[:])
}

// UpsertRecord inserts a new memory record or deduplicates against an existing
// record with the same content hash (returning existed=true and incrementing
// reuse_count so repeated observations boost retention naturally).
func (s *Store) UpsertRecord(rec Record, media *MediaAsset) (Record, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return Record{}, false, errors.New("memory store is closed")
	}

	mediaSHA := ""
	if media != nil {
		mediaSHA = media.OriginalSHA256
	}
	if rec.ContentHash == "" {
		rec.ContentHash = computeContentHash(rec.Kind, rec.Modality, rec.Content, mediaSHA)
	}

	// Check for duplicate by content hash.
	rows, err := s.db.Query(`SELECT id FROM memory_records WHERE content_hash = ?`, rec.ContentHash)
	if err != nil {
		return Record{}, false, err
	}
	if len(rows) > 0 {
		existingID := asStr(rows[0][0])
		nowStr := time.Now().UTC().Format(time.RFC3339Nano)
		_ = s.db.Exec(`UPDATE memory_records SET reuse_count = reuse_count + 1, last_accessed_at = ?, updated_at = ? WHERE id = ?`, nowStr, nowStr, existingID)
		existing, _, gErr := s.getLocked(existingID)
		return existing, true, gErr
	}

	if rec.ID == "" {
		id, err := newID("mem")
		if err != nil {
			return Record{}, false, err
		}
		rec.ID = id
	}
	now := time.Now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = now
	}
	if rec.LastAccessedAt.IsZero() {
		rec.LastAccessedAt = now
	}
	if rec.Tier == "" {
		rec.Tier = TierWarm
	}
	if rec.Kind == "" {
		rec.Kind = KindFact
	}
	if rec.Modality == "" {
		rec.Modality = ModalityText
	}
	if rec.RawContent == "" {
		rec.RawContent = rec.Content
	}
	if rec.Provenance.ObservedAt.IsZero() {
		rec.Provenance.ObservedAt = now
	}
	if rec.Provenance.Confirmation == "" {
		rec.Provenance.Confirmation = ConfirmConfirmed
	}

	tagsJSON, _ := json.Marshal(normalizeTags(rec.Tags))
	provJSON, _ := json.Marshal(rec.Provenance)

	if err := s.db.Exec(
		`INSERT INTO memory_records (
			id, content_hash, tier, kind, modality, title, content, raw_content, summary,
			tags_json, provenance_json, supersedes_id, pinned, importance, reuse_count,
			archived_path, last_accessed_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.ContentHash, rec.Tier, rec.Kind, rec.Modality,
		rec.Title, rec.Content, rec.RawContent, rec.Summary,
		string(tagsJSON), string(provJSON), rec.SupersedesID,
		rec.Pinned, rec.Importance, rec.ReuseCount, rec.ArchivedPath,
		rec.LastAccessedAt.Format(time.RFC3339Nano),
		rec.CreatedAt.Format(time.RFC3339Nano),
		rec.UpdatedAt.Format(time.RFC3339Nano),
	); err != nil {
		return Record{}, false, err
	}

	if err := s.syncFTSLocked(rec.ID, rec.Title, rec.Content, rec.Summary, rec.Tags); err != nil {
		return Record{}, false, err
	}

	if media != nil {
		media.RecordID = rec.ID
		if err := s.insertMediaLocked(media); err != nil {
			return Record{}, false, err
		}
		rec.Media = media
	}

	saved, _, err := s.getLocked(rec.ID)
	return saved, false, err
}

func (s *Store) insertMediaLocked(m *MediaAsset) error {
	metaJSON, _ := json.Marshal(m.Metadata)
	return s.db.Exec(
		`INSERT INTO memory_media (
			id, record_id, filename, mime_type, original_path, original_bytes, original_sha256,
			webp_path, webp_bytes, webp_status, width, height, webp_width, webp_height,
			caption, metadata_json, tier, archived_path, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.RecordID, m.Filename, m.MimeType, m.OriginalPath, m.OriginalBytes, m.OriginalSHA256,
		m.WebPPath, m.WebPBytes, m.WebPStatus, m.Width, m.Height, m.WebPWidth, m.WebPHeight,
		m.Caption, string(metaJSON), nonEmpty(m.Tier, TierWarm), m.ArchivedPath,
		m.CreatedAt.Format(time.RFC3339Nano),
	)
}

func (s *Store) syncFTSLocked(id, title, content, summary string, tags []string) error {
	_ = s.db.Exec(`DELETE FROM memory_records_fts WHERE record_id = ?`, id)
	return s.db.Exec(
		`INSERT INTO memory_records_fts (record_id, title, content, summary, tags) VALUES (?, ?, ?, ?, ?)`,
		id, title, content, summary, strings.Join(tags, " "),
	)
}

func (s *Store) GetRecord(id string) (RecordDetail, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return RecordDetail{}, false, errors.New("memory store is closed")
	}
	rec, found, err := s.getLocked(strings.TrimSpace(id))
	if err != nil || !found {
		return RecordDetail{}, found, err
	}
	revs, err := s.listRevisionsLocked(rec.ID)
	if err != nil {
		return RecordDetail{}, false, err
	}
	rels, err := s.listRelationsLocked(rec.ID)
	if err != nil {
		return RecordDetail{}, false, err
	}
	return RecordDetail{Record: rec, Revisions: revs, Relations: rels}, true, nil
}

func (s *Store) GetMedia(mediaID string) (*MediaAsset, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, false, errors.New("memory store is closed")
	}
	rows, err := s.db.Query(
		`SELECT id, record_id, filename, mime_type, original_path, original_bytes, original_sha256,
		        webp_path, webp_bytes, webp_status, width, height, webp_width, webp_height,
		        caption, metadata_json, tier, archived_path, created_at
		 FROM memory_media WHERE id = ?`,
		strings.TrimSpace(mediaID),
	)
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	m := decodeMediaRow(rows[0])
	return &m, true, nil
}

func (s *Store) getLocked(id string) (Record, bool, error) {
	rows, err := s.db.Query(
		`SELECT id, content_hash, tier, kind, modality, title, content, raw_content, summary,
		        tags_json, provenance_json, supersedes_id, pinned, importance, reuse_count,
		        archived_path, last_accessed_at, created_at, updated_at
		 FROM memory_records WHERE id = ?`,
		id,
	)
	if err != nil || len(rows) == 0 {
		return Record{}, false, err
	}
	rec := decodeRecordRow(rows[0])
	mRows, err := s.db.Query(
		`SELECT id, record_id, filename, mime_type, original_path, original_bytes, original_sha256,
		        webp_path, webp_bytes, webp_status, width, height, webp_width, webp_height,
		        caption, metadata_json, tier, archived_path, created_at
		 FROM memory_media WHERE record_id = ? LIMIT 1`,
		rec.ID,
	)
	if err == nil && len(mRows) > 0 {
		m := decodeMediaRow(mRows[0])
		rec.Media = &m
	}
	return rec, true, nil
}

// QueryRecords searches and filters records across warm & deep tiers using FTS5
// when a text query is supplied, with automatic safe LIKE fallback.
func (s *Store) QueryRecords(filter QueryFilter) ([]Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errors.New("memory store is closed")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}

	var args []any
	var where []string

	q := strings.TrimSpace(filter.Query)
	ftsExpr := buildFTSQuery(q)

	var sqlStr string
	if ftsExpr != "" {
		sqlStr = `SELECT r.id, r.content_hash, r.tier, r.kind, r.modality, r.title, r.content, r.raw_content, r.summary,
		                 r.tags_json, r.provenance_json, r.supersedes_id, r.pinned, r.importance, r.reuse_count,
		                 r.archived_path, r.last_accessed_at, r.created_at, r.updated_at
		          FROM memory_records r
		          JOIN memory_records_fts f ON f.record_id = r.id
		          WHERE memory_records_fts MATCH ?`
		args = append(args, ftsExpr)
	} else {
		sqlStr = `SELECT r.id, r.content_hash, r.tier, r.kind, r.modality, r.title, r.content, r.raw_content, r.summary,
		                 r.tags_json, r.provenance_json, r.supersedes_id, r.pinned, r.importance, r.reuse_count,
		                 r.archived_path, r.last_accessed_at, r.created_at, r.updated_at
		          FROM memory_records r
		          WHERE 1=1`
		if q != "" {
			like := "%" + strings.ToLower(q) + "%"
			where = append(where, `(LOWER(r.title) LIKE ? OR LOWER(r.content) LIKE ? OR LOWER(r.summary) LIKE ?)`)
			args = append(args, like, like, like)
		}
	}

	if t := strings.ToLower(strings.TrimSpace(filter.Tier)); t != "" && t != "all" {
		where = append(where, `r.tier = ?`)
		args = append(args, t)
	}
	if k := strings.ToLower(strings.TrimSpace(filter.Kind)); k != "" && k != "all" {
		where = append(where, `r.kind = ?`)
		args = append(args, k)
	}
	if m := strings.ToLower(strings.TrimSpace(filter.Modality)); m != "" && m != "all" {
		where = append(where, `r.modality = ?`)
		args = append(args, m)
	}
	if filter.Pinned != nil {
		if *filter.Pinned {
			where = append(where, `r.pinned = 1`)
		} else {
			where = append(where, `r.pinned = 0`)
		}
	}

	if len(where) > 0 {
		sqlStr += " AND " + strings.Join(where, " AND ")
	}
	if ftsExpr != "" {
		sqlStr += ` ORDER BY bm25(memory_records_fts) ASC, r.pinned DESC, r.reuse_count DESC LIMIT ?`
	} else {
		sqlStr += ` ORDER BY r.pinned DESC, r.last_accessed_at DESC, r.updated_at DESC LIMIT ?`
	}
	args = append(args, limit)

	rows, err := s.db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}

	// If FTS5 returned 0 hits for a query with partial tokens, do a gentle LIKE fallback.
	if len(rows) == 0 && ftsExpr != "" && q != "" {
		like := "%" + strings.ToLower(q) + "%"
		rows, err = s.db.Query(
			`SELECT id, content_hash, tier, kind, modality, title, content, raw_content, summary,
			        tags_json, provenance_json, supersedes_id, pinned, importance, reuse_count,
			        archived_path, last_accessed_at, created_at, updated_at
			 FROM memory_records
			 WHERE LOWER(title) LIKE ? OR LOWER(content) LIKE ? OR LOWER(summary) LIKE ? OR LOWER(tags_json) LIKE ?
			 ORDER BY pinned DESC, reuse_count DESC, last_accessed_at DESC
			 LIMIT ?`,
			like, like, like, like, limit,
		)
		if err != nil {
			return nil, err
		}
	}

	out := make([]Record, 0, len(rows))
	for _, row := range rows {
		rec := decodeRecordRow(row)
		mRows, mErr := s.db.Query(
			`SELECT id, record_id, filename, mime_type, original_path, original_bytes, original_sha256,
			        webp_path, webp_bytes, webp_status, width, height, webp_width, webp_height,
			        caption, metadata_json, tier, archived_path, created_at
			 FROM memory_media WHERE record_id = ? LIMIT 1`,
			rec.ID,
		)
		if mErr == nil && len(mRows) > 0 {
			m := decodeMediaRow(mRows[0])
			rec.Media = &m
		}
		out = append(out, rec)
	}
	return out, nil
}

// UpdateMetadata updates pinned/importance/confirmation/tags and optionally
// records a non-destructive revision (correction or alternative). Original
// raw_content is NEVER overwritten.
func (s *Store) UpdateMetadata(id string, in UpdateRecordInput) (RecordDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return RecordDetail{}, errors.New("memory store is closed")
	}
	rec, found, err := s.getLocked(strings.TrimSpace(id))
	if err != nil {
		return RecordDetail{}, err
	}
	if !found {
		return RecordDetail{}, fmt.Errorf("memory record %q not found", id)
	}

	if in.Pinned != nil {
		rec.Pinned = *in.Pinned
	}
	if in.Importance != nil {
		imp := *in.Importance
		if imp < 0 {
			imp = 0
		}
		if imp > 1 {
			imp = 1
		}
		rec.Importance = imp
	}
	if in.Confirmation != nil && strings.TrimSpace(*in.Confirmation) != "" {
		rec.Provenance.Confirmation = strings.ToLower(strings.TrimSpace(*in.Confirmation))
	}
	if in.Tags != nil {
		rec.Tags = normalizeTags(in.Tags)
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	// Append-only correction preserves raw_content verbatim and logs a traceable revision.
	if in.CorrectionText != nil && strings.TrimSpace(*in.CorrectionText) != "" {
		prev := rec.Content
		proposed := strings.TrimSpace(*in.CorrectionText)
		if err := s.insertRevisionLocked(Revision{
			RecordID:      rec.ID,
			RevisionKind:  "correction",
			PreviousValue: prev,
			ProposedValue: proposed,
			Rationale:     strings.TrimSpace(in.Rationale),
			Provenance: Provenance{
				SourceType:   "user",
				ObservedAt:   now,
				Confidence:   1.0,
				Confirmation: ConfirmConfirmed,
			},
			Applied:   true,
			CreatedAt: now,
		}); err != nil {
			return RecordDetail{}, err
		}
		rec.Content = proposed
		rec.Provenance.Confirmation = ConfirmConfirmed
	}

	// Append-only alternative preserves original content AND records the conflicting/alternate view.
	if in.Alternative != nil && strings.TrimSpace(*in.Alternative) != "" {
		if err := s.insertRevisionLocked(Revision{
			RecordID:      rec.ID,
			RevisionKind:  "alternative",
			PreviousValue: rec.Content,
			ProposedValue: strings.TrimSpace(*in.Alternative),
			Rationale:     strings.TrimSpace(in.Rationale),
			Provenance: Provenance{
				SourceType:   "user",
				ObservedAt:   now,
				Confidence:   0.9,
				Confirmation: ConfirmConflict,
			},
			Applied:   false,
			CreatedAt: now,
		}); err != nil {
			return RecordDetail{}, err
		}
	}

	tagsJSON, _ := json.Marshal(rec.Tags)
	provJSON, _ := json.Marshal(rec.Provenance)
	if err := s.db.Exec(
		`UPDATE memory_records
		 SET content = ?, tags_json = ?, provenance_json = ?, pinned = ?, importance = ?, updated_at = ?
		 WHERE id = ?`,
		rec.Content, string(tagsJSON), string(provJSON), rec.Pinned, rec.Importance, nowStr, rec.ID,
	); err != nil {
		return RecordDetail{}, err
	}
	if err := s.syncFTSLocked(rec.ID, rec.Title, rec.Content, rec.Summary, rec.Tags); err != nil {
		return RecordDetail{}, err
	}

	revs, _ := s.listRevisionsLocked(rec.ID)
	rels, _ := s.listRelationsLocked(rec.ID)
	updated, _, err := s.getLocked(rec.ID)
	return RecordDetail{Record: updated, Revisions: revs, Relations: rels}, err
}

func (s *Store) AppendRevision(rev Revision) (Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return Revision{}, errors.New("memory store is closed")
	}
	if err := s.insertRevisionLocked(rev); err != nil {
		return Revision{}, err
	}
	return rev, nil
}

func (s *Store) insertRevisionLocked(rev Revision) error {
	if rev.ID == "" {
		id, err := newID("rev")
		if err != nil {
			return err
		}
		rev.ID = id
	}
	if rev.CreatedAt.IsZero() {
		rev.CreatedAt = time.Now().UTC()
	}
	provJSON, _ := json.Marshal(rev.Provenance)
	return s.db.Exec(
		`INSERT INTO memory_revisions (id, record_id, revision_kind, previous_value, proposed_value, rationale, provenance_json, applied, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rev.ID, rev.RecordID, rev.RevisionKind, rev.PreviousValue, rev.ProposedValue,
		rev.Rationale, string(provJSON), rev.Applied, rev.CreatedAt.Format(time.RFC3339Nano),
	)
}

func (s *Store) AddRelation(rel Relation) (Relation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return Relation{}, errors.New("memory store is closed")
	}
	if rel.FromID == "" || rel.ToID == "" || rel.FromID == rel.ToID {
		return Relation{}, errors.New("relation requires two distinct record IDs")
	}
	if rel.RelType == "" {
		rel.RelType = "relates_to"
	}
	if rel.Weight <= 0 {
		rel.Weight = 0.7
	}
	// Deduplicate identical edge.
	rows, err := s.db.Query(
		`SELECT id FROM memory_relations WHERE from_id = ? AND to_id = ? AND rel_type = ? LIMIT 1`,
		rel.FromID, rel.ToID, rel.RelType,
	)
	if err == nil && len(rows) > 0 {
		rel.ID = asStr(rows[0][0])
		return rel, nil
	}
	if rel.ID == "" {
		id, err := newID("rel")
		if err != nil {
			return Relation{}, err
		}
		rel.ID = id
	}
	if rel.CreatedAt.IsZero() {
		rel.CreatedAt = time.Now().UTC()
	}
	if err := s.db.Exec(
		`INSERT INTO memory_relations (id, from_id, to_id, rel_type, weight, rationale, provenance, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		rel.ID, rel.FromID, rel.ToID, rel.RelType, rel.Weight, rel.Rationale, rel.Provenance,
		rel.CreatedAt.Format(time.RFC3339Nano),
	); err != nil {
		return Relation{}, err
	}
	return rel, nil
}

func (s *Store) TouchAccess(id string) (Record, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return Record{}, false, errors.New("memory store is closed")
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	if err := s.db.Exec(
		`UPDATE memory_records SET reuse_count = reuse_count + 1, last_accessed_at = ? WHERE id = ?`,
		nowStr, id,
	); err != nil {
		return Record{}, false, err
	}
	return s.getLocked(id)
}

func (s *Store) SetRecordTier(id, tier, archivedPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return errors.New("memory store is closed")
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	return s.db.Exec(
		`UPDATE memory_records SET tier = ?, archived_path = ?, updated_at = ? WHERE id = ?`,
		tier, archivedPath, nowStr, id,
	)
}

func (s *Store) SetMediaTier(mediaID, tier, archivedPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return errors.New("memory store is closed")
	}
	return s.db.Exec(
		`UPDATE memory_media SET tier = ?, archived_path = ? WHERE id = ?`,
		tier, archivedPath, mediaID,
	)
}

func (s *Store) DeleteRecord(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return errors.New("memory store is closed")
	}
	id = strings.TrimSpace(id)
	_, found, err := s.getLocked(id)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("memory record %q not found", id)
	}
	_ = s.db.Exec(`DELETE FROM memory_records_fts WHERE record_id = ?`, id)
	return s.db.Exec(`DELETE FROM memory_records WHERE id = ?`, id)
}

func (s *Store) InboundRelationCounts() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	if s.db == nil {
		return out
	}
	rows, err := s.db.Query(`SELECT to_id, COUNT(*) FROM memory_relations GROUP BY to_id`)
	if err != nil {
		return out
	}
	for _, r := range rows {
		out[asStr(r[0])] = int(asInt(r[1]))
	}
	return out
}

func (s *Store) EnqueueCuration(job CurationJob) (CurationJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return CurationJob{}, errors.New("memory store is closed")
	}
	if job.ID == "" {
		id, err := newID("cur")
		if err != nil {
			return CurationJob{}, err
		}
		job.ID = id
	}
	if job.Status == "" {
		job.Status = QueuePending
	}
	now := time.Now().UTC()
	job.CreatedAt = now
	job.UpdatedAt = now
	if err := s.db.Exec(
		`INSERT INTO curation_queue (id, job_kind, session_id, status, payload, proposed_json, summary, model_used, attempts, error, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		job.ID, job.JobKind, job.SessionID, job.Status, job.Payload, job.ProposedJSON,
		job.Summary, job.ModelUsed, job.Attempts, job.Error,
		job.CreatedAt.Format(time.RFC3339Nano), job.UpdatedAt.Format(time.RFC3339Nano),
	); err != nil {
		return CurationJob{}, err
	}
	return job, nil
}

func (s *Store) UpdateCurationJob(job CurationJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return errors.New("memory store is closed")
	}
	job.UpdatedAt = time.Now().UTC()
	return s.db.Exec(
		`UPDATE curation_queue
		 SET status = ?, proposed_json = ?, summary = ?, model_used = ?, attempts = ?, error = ?, updated_at = ?
		 WHERE id = ?`,
		job.Status, job.ProposedJSON, job.Summary, job.ModelUsed, job.Attempts, job.Error,
		job.UpdatedAt.Format(time.RFC3339Nano), job.ID,
	)
}

func (s *Store) GetCurationJob(id string) (CurationJob, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return CurationJob{}, false, errors.New("memory store is closed")
	}
	rows, err := s.db.Query(
		`SELECT id, job_kind, session_id, status, payload, proposed_json, summary, model_used, attempts, error, created_at, updated_at
		 FROM curation_queue WHERE id = ?`,
		strings.TrimSpace(id),
	)
	if err != nil || len(rows) == 0 {
		return CurationJob{}, false, err
	}
	return decodeCurationRow(rows[0]), true, nil
}

func (s *Store) ListCurationQueue(status string, limit int) ([]CurationJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errors.New("memory store is closed")
	}
	if limit <= 0 {
		limit = 50
	}
	var rows []sqlite.Row
	var err error
	if st := strings.TrimSpace(status); st != "" && st != "all" {
		rows, err = s.db.Query(
			`SELECT id, job_kind, session_id, status, payload, proposed_json, summary, model_used, attempts, error, created_at, updated_at
			 FROM curation_queue WHERE status = ? ORDER BY updated_at DESC LIMIT ?`,
			st, limit,
		)
	} else {
		rows, err = s.db.Query(
			`SELECT id, job_kind, session_id, status, payload, proposed_json, summary, model_used, attempts, error, created_at, updated_at
			 FROM curation_queue ORDER BY updated_at DESC LIMIT ?`,
			limit,
		)
	}
	if err != nil {
		return nil, err
	}
	out := make([]CurationJob, 0, len(rows))
	for _, r := range rows {
		out = append(out, decodeCurationRow(r))
	}
	return out, nil
}

type storeCounts struct {
	WarmRecords      int
	DeepRecords      int
	TotalRecords     int
	MediaRecords     int
	RelationCount    int
	RevisionCount    int
	QueuePending     int
	QueueNeedsReview int
	QueueFailed      int
	WarmMediaBytes   int64
	DeepMediaBytes   int64
}

func (s *Store) Counts() storeCounts {
	s.mu.Lock()
	defer s.mu.Unlock()
	var c storeCounts
	if s.db == nil {
		return c
	}
	queryInt := func(q string, args ...any) int {
		rows, err := s.db.Query(q, args...)
		if err != nil || len(rows) == 0 {
			return 0
		}
		return int(asInt(rows[0][0]))
	}
	queryInt64 := func(q string, args ...any) int64 {
		rows, err := s.db.Query(q, args...)
		if err != nil || len(rows) == 0 {
			return 0
		}
		return asInt(rows[0][0])
	}
	c.TotalRecords = queryInt(`SELECT COUNT(*) FROM memory_records`)
	c.WarmRecords = queryInt(`SELECT COUNT(*) FROM memory_records WHERE tier != 'deep'`)
	c.DeepRecords = queryInt(`SELECT COUNT(*) FROM memory_records WHERE tier = 'deep'`)
	c.MediaRecords = queryInt(`SELECT COUNT(*) FROM memory_media`)
	c.RelationCount = queryInt(`SELECT COUNT(*) FROM memory_relations`)
	c.RevisionCount = queryInt(`SELECT COUNT(*) FROM memory_revisions`)
	c.QueuePending = queryInt(`SELECT COUNT(*) FROM curation_queue WHERE status IN ('pending','running')`)
	c.QueueNeedsReview = queryInt(`SELECT COUNT(*) FROM curation_queue WHERE status = 'needs_review'`)
	c.QueueFailed = queryInt(`SELECT COUNT(*) FROM curation_queue WHERE status = 'failed'`)
	c.WarmMediaBytes = queryInt64(`SELECT COALESCE(SUM(original_bytes + webp_bytes), 0) FROM memory_media WHERE tier != 'deep'`)
	c.DeepMediaBytes = queryInt64(`SELECT COALESCE(SUM(original_bytes), 0) FROM memory_media WHERE tier = 'deep'`)
	return c
}

func (s *Store) listRevisionsLocked(recordID string) ([]Revision, error) {
	rows, err := s.db.Query(
		`SELECT id, record_id, revision_kind, previous_value, proposed_value, rationale, provenance_json, applied, created_at
		 FROM memory_revisions WHERE record_id = ? ORDER BY created_at ASC`,
		recordID,
	)
	if err != nil {
		return nil, err
	}
	out := make([]Revision, 0, len(rows))
	for _, r := range rows {
		var prov Provenance
		_ = json.Unmarshal([]byte(asStr(r[6])), &prov)
		out = append(out, Revision{
			ID:            asStr(r[0]),
			RecordID:      asStr(r[1]),
			RevisionKind:  asStr(r[2]),
			PreviousValue: asStr(r[3]),
			ProposedValue: asStr(r[4]),
			Rationale:     asStr(r[5]),
			Provenance:    prov,
			Applied:       asInt(r[7]) != 0,
			CreatedAt:     parseTS(asStr(r[8])),
		})
	}
	return out, nil
}

func (s *Store) listRelationsLocked(recordID string) ([]Relation, error) {
	rows, err := s.db.Query(
		`SELECT id, from_id, to_id, rel_type, weight, rationale, provenance, created_at
		 FROM memory_relations WHERE from_id = ? OR to_id = ? ORDER BY weight DESC, created_at DESC`,
		recordID, recordID,
	)
	if err != nil {
		return nil, err
	}
	out := make([]Relation, 0, len(rows))
	for _, r := range rows {
		out = append(out, Relation{
			ID:         asStr(r[0]),
			FromID:     asStr(r[1]),
			ToID:       asStr(r[2]),
			RelType:    asStr(r[3]),
			Weight:     asFloat(r[4]),
			Rationale:  asStr(r[5]),
			Provenance: asStr(r[6]),
			CreatedAt:  parseTS(asStr(r[7])),
		})
	}
	return out, nil
}

func decodeRecordRow(r sqlite.Row) Record {
	var tags []string
	_ = json.Unmarshal([]byte(asStr(r[9])), &tags)
	var prov Provenance
	_ = json.Unmarshal([]byte(asStr(r[10])), &prov)
	return Record{
		ID:             asStr(r[0]),
		ContentHash:    asStr(r[1]),
		Tier:           asStr(r[2]),
		Kind:           asStr(r[3]),
		Modality:       asStr(r[4]),
		Title:          asStr(r[5]),
		Content:        asStr(r[6]),
		RawContent:     asStr(r[7]),
		Summary:        asStr(r[8]),
		Tags:           tags,
		Provenance:     prov,
		SupersedesID:   asStr(r[11]),
		Pinned:         asInt(r[12]) != 0,
		Importance:     asFloat(r[13]),
		ReuseCount:     int(asInt(r[14])),
		ArchivedPath:   asStr(r[15]),
		LastAccessedAt: parseTS(asStr(r[16])),
		CreatedAt:      parseTS(asStr(r[17])),
		UpdatedAt:      parseTS(asStr(r[18])),
	}
}

func decodeMediaRow(r sqlite.Row) MediaAsset {
	var meta map[string]string
	_ = json.Unmarshal([]byte(asStr(r[15])), &meta)
	return MediaAsset{
		ID:             asStr(r[0]),
		RecordID:       asStr(r[1]),
		Filename:       asStr(r[2]),
		MimeType:       asStr(r[3]),
		OriginalPath:   asStr(r[4]),
		OriginalBytes:  asInt(r[5]),
		OriginalSHA256: asStr(r[6]),
		WebPPath:       asStr(r[7]),
		WebPBytes:      asInt(r[8]),
		WebPStatus:     asStr(r[9]),
		Width:          int(asInt(r[10])),
		Height:         int(asInt(r[11])),
		WebPWidth:      int(asInt(r[12])),
		WebPHeight:     int(asInt(r[13])),
		Caption:        asStr(r[14]),
		Metadata:       meta,
		Tier:           asStr(r[16]),
		ArchivedPath:   asStr(r[17]),
		CreatedAt:      parseTS(asStr(r[18])),
	}
}

func decodeCurationRow(r sqlite.Row) CurationJob {
	return CurationJob{
		ID:           asStr(r[0]),
		JobKind:      asStr(r[1]),
		SessionID:    asStr(r[2]),
		Status:       asStr(r[3]),
		Payload:      asStr(r[4]),
		ProposedJSON: asStr(r[5]),
		Summary:      asStr(r[6]),
		ModelUsed:    asStr(r[7]),
		Attempts:     int(asInt(r[8])),
		Error:        asStr(r[9]),
		CreatedAt:    parseTS(asStr(r[10])),
		UpdatedAt:    parseTS(asStr(r[11])),
	}
}

func buildFTSQuery(raw string) string {
	tokens := extractSearchTokens(raw)
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tokens))
	for _, t := range tokens {
		parts = append(parts, `"`+t+`"*`)
	}
	return strings.Join(parts, " OR ")
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "that": true, "with": true, "this": true,
	"from": true, "have": true, "what": true, "when": true, "where": true, "which": true,
	"about": true, "into": true, "your": true, "just": true, "please": true, "could": true,
	"would": true, "should": true, "there": true, "their": true, "then": true, "than": true,
	"some": true, "more": true, "very": true, "also": true, "like": true, "make": true,
	"romy": true, "can": true, "you": true, "are": true, "was": true, "were": true,
}

func extractSearchTokens(raw string) []string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			return unicode.ToLower(r)
		}
		return ' '
	}, raw)
	fields := strings.Fields(cleaned)
	seen := map[string]bool{}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.Trim(f, "-_")
		if len(f) < 3 || stopWords[f] || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
		if len(out) >= 12 {
			break
		}
	}
	return out
}

func normalizeTags(tags []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		c := strings.ToLower(strings.TrimSpace(t))
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}

func asStr(v any) string {
	s, _ := v.(string)
	return s
}

func asInt(v any) int64 {
	n, _ := v.(int64)
	return n
}

func asFloat(v any) float64 {
	f, _ := v.(float64)
	return f
}

func parseTS(raw string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	t, _ := time.Parse(time.RFC3339, raw)
	return t
}
