// Package memory implements Romy's 5-layer Memory, Context & Knowledge Engine:
//   - Layer 1: Transient Context (live active session stream)
//   - Layer 2: Volatile RAM Working Memory (hardware-aware tmpfs working set)
//   - Layer 3: Persistent Warm SSD Memory (SQLite + FTS5 + relations + revisions + WebP/original media)
//   - Layer 4: Structured Knowledge Bases (romy-know local versioned KB + optional external Knowledge Library API)
//   - Layer 5: Deep Retention (Deep HDD archive with reuse-based promotion/demotion)
//
// Responsibilities stay cleanly separated across romy-think (active context
// retrieval, working-set tiers, and internal Context Manager), romy-learn
// (idle-triggered consolidation, provenance-preserving revisions/alternatives,
// and confirmation policy), and romy-know (knowledge-base integration boundary).
package memory

import (
	"context"
	"time"

	"romy/internal/config"
)

const (
	TierTransient = "transient"
	TierHot       = "hot"
	TierWarm      = "warm"
	TierKnowledge = "knowledge"
	TierDeep      = "deep"

	KindFact        = "fact"
	KindPreference  = "preference"
	KindExperience  = "experience"
	KindSessionNote = "session_note"
	KindConcept     = "concept"
	KindMedia       = "media"
	KindKnowledge   = "knowledge"

	ModalityText  = "text"
	ModalityImage = "image"
	ModalityMedia = "media"

	ConfirmTentative  = "tentative"
	ConfirmConfirmed  = "confirmed"
	ConfirmSuperseded = "superseded"
	ConfirmConflict   = "conflict"

	QueuePending     = "pending"
	QueueRunning     = "running"
	QueueCompleted   = "completed"
	QueueFailed      = "failed"
	QueueNeedsReview = "needs_review"
	QueueDismissed   = "dismissed"
)

// ModelCallResult captures one bounded inference call executed on a Romy-managed pipe.
type ModelCallResult struct {
	BackendID string
	Model     string
	Content   string
}

// ModelRunner abstracts Romy Core's managed inference pipes so romy-think and
// romy-learn never duplicate provider orchestration or bypass ownership rules.
type ModelRunner interface {
	RunRolePrompt(ctx context.Context, capabilityID, systemPrompt, userPrompt string, maxTokens int) (ModelCallResult, error)
}

// Provenance records exact origin, evidence, and confirmation status for every
// memory record and revision.
type Provenance struct {
	SourceType      string    `json:"source_type"`                 // session, user, image_gen, knowledge_ingest, curation
	SourceSessionID string    `json:"source_session_id,omitempty"` // linked Romy-Face session ID
	SourceRef       string    `json:"source_ref,omitempty"`        // file path, URL, prompt_id, etc.
	ObservedAt      time.Time `json:"observed_at"`
	Confidence      float64   `json:"confidence"`
	Confirmation    string    `json:"confirmation"` // tentative, confirmed, superseded, conflict
	ModelUsed       string    `json:"model_used,omitempty"`
	Notes           string    `json:"notes,omitempty"`
}

// Record is one durable unit of Romy memory with full provenance, append-only
// original text preservation, tier placement, and reuse metrics.
type Record struct {
	ID             string      `json:"id"`
	ContentHash    string      `json:"content_hash"`
	Tier           string      `json:"tier"`     // hot, warm, deep
	Kind           string      `json:"kind"`     // fact, preference, experience, session_note, concept, media, knowledge
	Modality       string      `json:"modality"` // text, image, media
	Title          string      `json:"title"`
	Content        string      `json:"content"`     // cleaned/normalized searchable text
	RawContent     string      `json:"raw_content"` // verbatim original evidence (never silently overwritten)
	Summary        string      `json:"summary,omitempty"`
	Tags           []string    `json:"tags,omitempty"`
	Provenance     Provenance  `json:"provenance"`
	SupersedesID   string      `json:"supersedes_id,omitempty"`
	Pinned         bool        `json:"pinned"`
	Importance     float64     `json:"importance"`
	ReuseCount     int         `json:"reuse_count"`
	RetentionScore float64     `json:"retention_score"`
	ArchivedPath   string      `json:"archived_path,omitempty"`
	HotCached      bool        `json:"hot_cached"`
	LastAccessedAt time.Time   `json:"last_accessed_at"`
	CreatedAt      time.Time   `json:"created_at"`
	UpdatedAt      time.Time   `json:"updated_at"`
	Media          *MediaAsset `json:"media,omitempty"`
}

// Revision stores an append-only traceable diff, correction, or confirmed
// alternative linked to an original record without destroying prior evidence.
type Revision struct {
	ID             string     `json:"id"`
	RecordID       string     `json:"record_id"`
	RevisionKind   string     `json:"revision_kind"` // correction, alternative, refinement, confirmation
	PreviousValue  string     `json:"previous_value,omitempty"`
	ProposedValue  string     `json:"proposed_value"`
	Rationale      string     `json:"rationale,omitempty"`
	Provenance     Provenance `json:"provenance"`
	Applied        bool       `json:"applied"`
	CreatedAt      time.Time  `json:"created_at"`
}

// Relation captures a typed semantic link between two memory records.
type Relation struct {
	ID         string    `json:"id"`
	FromID     string    `json:"from_id"`
	ToID       string    `json:"to_id"`
	RelType    string    `json:"rel_type"` // relates_to, corrects, supersedes, conflicts_with, derived_from, visual_reference
	Weight     float64   `json:"weight"`
	Rationale  string    `json:"rationale,omitempty"`
	Provenance string    `json:"provenance,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// MediaAsset retains both an optimized WebP visual representation for fast
// retrieval and the original media file alongside structured visual metadata.
type MediaAsset struct {
	ID             string            `json:"id"`
	RecordID       string            `json:"record_id"`
	Filename       string            `json:"filename"`
	MimeType       string            `json:"mime_type"`
	OriginalPath   string            `json:"original_path"`
	OriginalBytes  int64             `json:"original_bytes"`
	OriginalSHA256 string            `json:"original_sha256"`
	WebPPath       string            `json:"webp_path,omitempty"`
	WebPBytes      int64             `json:"webp_bytes,omitempty"`
	WebPStatus     string            `json:"webp_status"` // converted, native_webp, fallback_original
	Width          int               `json:"width,omitempty"`
	Height         int               `json:"height,omitempty"`
	WebPWidth      int               `json:"webp_width,omitempty"`
	WebPHeight     int               `json:"webp_height,omitempty"`
	Caption        string            `json:"caption,omitempty"`
	Metadata       map[string]string `json:"metadata,omitempty"`
	Tier           string            `json:"tier"` // warm, deep
	ArchivedPath   string            `json:"archived_path,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
}

// RecordDetail bundles a memory record with its append-only revision history,
// semantic relationships, and visual media asset (if any).
type RecordDetail struct {
	Record    Record     `json:"record"`
	Revisions []Revision `json:"revisions"`
	Relations []Relation `json:"relations"`
}

// CurationJob is one crash-recoverable backlog item managed by romy-think's
// internal Context Manager and gated by romy-learn's confirmation policy.
type CurationJob struct {
	ID           string    `json:"id"`
	JobKind      string    `json:"job_kind"` // session_consolidate, record_normalize, review_candidate
	SessionID    string    `json:"session_id,omitempty"`
	Status       string    `json:"status"` // pending, running, completed, failed, needs_review, dismissed
	Payload      string    `json:"payload,omitempty"`
	ProposedJSON string    `json:"proposed_json,omitempty"`
	Summary      string    `json:"summary,omitempty"`
	ModelUsed    string    `json:"model_used,omitempty"`
	Attempts     int       `json:"attempts"`
	Error        string    `json:"error,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// TransientTurn represents one active live-session turn held in Layer 1 before
// idle consolidation.
type TransientTurn struct {
	SessionID string    `json:"session_id"`
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	Meta      string    `json:"meta,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

// RecallHit is one contextual item retrieved by romy-think across tiers and romy-know.
type RecallHit struct {
	ID           string  `json:"id"`
	SourceLayer  string  `json:"source_layer"` // transient, hot, warm, knowledge, deep
	Kind         string  `json:"kind"`
	Modality     string  `json:"modality"`
	Title        string  `json:"title"`
	Excerpt      string  `json:"excerpt"`
	Citation     string  `json:"citation,omitempty"`
	MediaID      string  `json:"media_id,omitempty"`
	WebPURL      string  `json:"webp_url,omitempty"`
	Score        float64 `json:"score"`
	Confirmation string  `json:"confirmation,omitempty"`
	Promoted     bool    `json:"promoted,omitempty"`
}

// RecallResult is the output of romy-think's active conversational context enrichment.
type RecallResult struct {
	Query         string      `json:"query"`
	Hits          []RecallHit `json:"hits"`
	ContextBlock  string      `json:"context_block,omitempty"`
	EnrichedByLLM bool        `json:"enriched_by_llm"`
	ModelUsed     string      `json:"model_used,omitempty"`
	DurationMS    int64       `json:"duration_ms"`
}

// CreateRecordInput creates a text or modality-preserving media memory record.
type CreateRecordInput struct {
	Kind           string            `json:"kind,omitempty"`
	Modality       string            `json:"modality,omitempty"`
	Title          string            `json:"title,omitempty"`
	Content        string            `json:"content"`
	RawContent     string            `json:"raw_content,omitempty"`
	Summary        string            `json:"summary,omitempty"`
	Tags           []string          `json:"tags,omitempty"`
	SourceType     string            `json:"source_type,omitempty"`
	SourceSession  string            `json:"source_session_id,omitempty"`
	SourceRef      string            `json:"source_ref,omitempty"`
	Confidence     float64           `json:"confidence,omitempty"`
	Confirmation   string            `json:"confirmation,omitempty"`
	Pinned         bool              `json:"pinned,omitempty"`
	Importance     float64           `json:"importance,omitempty"`
	StageHot       bool              `json:"stage_hot,omitempty"`
	MediaFilename  string            `json:"media_filename,omitempty"`
	MediaMimeType  string            `json:"media_mime_type,omitempty"`
	MediaBase64    string            `json:"media_base64,omitempty"`
	MediaMetadata  map[string]string `json:"media_metadata,omitempty"`
}

// UpdateRecordInput updates mutable metadata, applies a non-destructive revision,
// or explicitly requests tier promotion/demotion.
type UpdateRecordInput struct {
	Pinned         *bool    `json:"pinned,omitempty"`
	Importance     *float64 `json:"importance,omitempty"`
	Confirmation   *string  `json:"confirmation,omitempty"`
	TargetTier     *string  `json:"target_tier,omitempty"` // hot, warm, deep
	CorrectionText *string  `json:"correction_text,omitempty"`
	Alternative    *string  `json:"alternative_text,omitempty"`
	Rationale      string   `json:"rationale,omitempty"`
	Tags           []string `json:"tags,omitempty"`
}

// QueryFilter controls listing and searching memory records across tiers.
type QueryFilter struct {
	Query    string
	Tier     string
	Kind     string
	Modality string
	Pinned   *bool
	Limit    int
}

// LayerStatus describes the live operational state of one of Romy's 5 memory layers.
type LayerStatus struct {
	Layer       int    `json:"layer"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Medium      string `json:"medium"`
	Active      bool   `json:"active"`
	Volatile    bool   `json:"volatile"`
	Path        string `json:"path,omitempty"`
	IsTmpfs     bool   `json:"is_tmpfs,omitempty"`
	RecordCount int    `json:"record_count"`
	UsedBytes   int64  `json:"used_bytes"`
	MaxBytes    int64  `json:"max_bytes,omitempty"`
	Note        string `json:"note,omitempty"`
}

// EngineStatus is the complete diagnostic and Everyday-summary snapshot of the
// 5-layer Memory, Context & Knowledge Engine.
type EngineStatus struct {
	Ready              bool                      `json:"ready"`
	Layers             []LayerStatus             `json:"layers"`
	TotalRecords       int                       `json:"total_records"`
	MediaRecords       int                       `json:"media_records"`
	RelationCount      int                       `json:"relation_count"`
	RevisionCount      int                       `json:"revision_count"`
	QueuePending       int                       `json:"queue_pending"`
	QueueNeedsReview   int                       `json:"queue_needs_review"`
	QueueFailed        int                       `json:"queue_failed"`
	ActiveSessions     int                       `json:"active_sessions"`
	Policy             config.MemoryTierSettings `json:"policy"`
	KnowledgeAdapters  []KnowledgeAdapterStatus  `json:"knowledge_adapters"`
	LastConsolidation  *time.Time                `json:"last_consolidation,omitempty"`
	LastLifecycleRun   *time.Time                `json:"last_lifecycle_run,omitempty"`
	CurationWorkerLive bool                      `json:"curation_worker_live"`
}

// LifecycleReport summarizes one tier promotion/demotion & hot-eviction pass.
type LifecycleReport struct {
	HotEvicted   int       `json:"hot_evicted"`
	HotStaged    int       `json:"hot_staged"`
	DemotedDeep  int       `json:"demoted_deep"`
	PromotedWarm int       `json:"promoted_warm"`
	Skipped      int       `json:"skipped"`
	Errors       []string  `json:"errors,omitempty"`
	RanAt        time.Time `json:"ran_at"`
}

// ConsolidationReport summarizes one romy-learn batch consolidation pass.
type ConsolidationReport struct {
	SessionsProcessed int       `json:"sessions_processed"`
	RecordsCreated    int       `json:"records_created"`
	RevisionsAdded    int       `json:"revisions_added"`
	RelationsAdded    int       `json:"relations_added"`
	KnowledgePromoted int       `json:"knowledge_promoted"`
	PendingReview     int       `json:"pending_review"`
	DuplicatesSkipped int       `json:"duplicates_skipped"`
	ModelUsed         string    `json:"model_used,omitempty"`
	UsedLLM           bool      `json:"used_llm"`
	RanAt             time.Time `json:"ran_at"`
	Errors            []string  `json:"errors,omitempty"`
}

// Options configures where each of the 5 tiers stores its state.
type Options struct {
	WarmDir      string
	KnowledgeDir string
	DeepDir      string
	Policy       config.MemoryTierSettings
	Runner       ModelRunner
}
