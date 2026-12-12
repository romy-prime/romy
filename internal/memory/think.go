package memory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"romy/internal/config"
)

// Engine is the top-level coordinator for Romy's 5-layer Memory, Context &
// Knowledge Engine, cleanly hosting romy-think (active context + tiers +
// Context Manager), romy-learn (idle consolidation + provenance policy), and
// romy-know (knowledge-base integration).
type Engine struct {
	mu                sync.RWMutex
	warmDir           string
	deepDir           string
	policy            config.MemoryTierSettings
	hot               *HotTier
	store             *Store
	media             *MediaStore
	know              *Know
	runner            ModelRunner
	lastConsolidation *time.Time
	lastLifecycle     *time.Time

	bgCancel   context.CancelFunc
	bgDone     chan struct{}
	workerLive bool
}

// OpenEngine initializes all 5 layers cleanly. Empty WarmDir/KnowledgeDir opens
// an in-memory SQLite store suitable for fast unit tests.
func OpenEngine(opts Options) (*Engine, error) {
	policy := opts.Policy
	if policy.Backend == "" {
		policy = config.DefaultMemoryTierSettings()
	}

	warmDB := ":memory:"
	warmDir := strings.TrimSpace(opts.WarmDir)
	if warmDir != "" {
		if err := os.MkdirAll(warmDir, 0o750); err != nil {
			return nil, fmt.Errorf("create warm memory directory: %w", err)
		}
		warmDB = filepath.Join(warmDir, "memory.db")
	}

	store, err := OpenStore(warmDB)
	if err != nil {
		return nil, fmt.Errorf("open warm memory store: %w", err)
	}

	know, err := OpenKnow(strings.TrimSpace(opts.KnowledgeDir), policy.KnowledgeLibraryURL)
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("open romy-know store: %w", err)
	}

	hot := NewHotTier(policy.Enabled, policy.MountPoint, policy.MaxSizeMB)
	media := NewMediaStore(warmDir, policy.EffectiveMediaWebPMaxEdge(), policy.EffectiveMediaWebPQuality())

	eng := &Engine{
		warmDir: warmDir,
		deepDir: strings.TrimSpace(opts.DeepDir),
		policy:  policy,
		hot:     hot,
		store:   store,
		media:   media,
		know:    know,
		runner:  opts.Runner,
	}

	// Pre-warm the volatile RAM working set with top pinned / recently reused records.
	eng.primeHotWorkingSet()
	return eng, nil
}

func (e *Engine) primeHotWorkingSet() {
	if e == nil || e.store == nil || e.hot == nil {
		return
	}
	recs, err := e.store.QueryRecords(QueryFilter{Tier: TierWarm, Limit: 32})
	if err != nil {
		return
	}
	for _, r := range recs {
		if r.Pinned || r.ReuseCount > 0 || r.Importance >= 0.7 {
			e.hot.Stage(r)
		}
	}
}

// StartBackgroundLoop starts romy-learn's idle-session watcher and periodic
// lifecycle housekeeping goroutine. Safe to call once.
func (e *Engine) StartBackgroundLoop(parent context.Context) {
	if e == nil {
		return
	}
	e.mu.Lock()
	if e.workerLive {
		e.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	e.bgCancel = cancel
	e.bgDone = make(chan struct{})
	e.workerLive = true
	e.mu.Unlock()

	go func() {
		defer func() {
			e.mu.Lock()
			e.workerLive = false
			close(e.bgDone)
			e.mu.Unlock()
		}()

		consolidateTick := time.NewTicker(15 * time.Second)
		lifecycleTick := time.NewTicker(30 * time.Minute)
		defer consolidateTick.Stop()
		defer lifecycleTick.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case now := <-consolidateTick.C:
				if e.policy.IsBackgroundCurationEnabled() {
					_, _ = e.ConsolidateIdleSessions(ctx, now.UTC())
				}
			case now := <-lifecycleTick.C:
				_ = e.RunLifecyclePass(now.UTC())
			}
		}
	}()
}

// Close stops background workers and closes SQLite stores cleanly.
func (e *Engine) Close() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	cancel := e.bgCancel
	done := e.bgDone
	e.bgCancel = nil
	e.mu.Unlock()

	if cancel != nil {
		cancel()
		if done != nil {
			select {
			case <-done:
			case <-time.After(3 * time.Second):
			}
		}
	}

	var errs []error
	if e.store != nil {
		if err := e.store.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if e.know != nil {
		if err := e.know.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Know returns the romy-know subsystem interface.
func (e *Engine) Know() *Know { return e.know }

// RecordTurn captures a live conversational turn into Layer 1 (Transient Context).
func (e *Engine) RecordTurn(sessionID, role, content, meta string) {
	if e == nil || e.hot == nil || strings.TrimSpace(content) == "" {
		return
	}
	e.hot.RecordTransientTurn(TransientTurn{
		SessionID: sessionID,
		Role:      strings.ToLower(strings.TrimSpace(role)),
		Content:   strings.TrimSpace(content),
		Meta:      strings.TrimSpace(meta),
		Timestamp: time.Now().UTC(),
	})
}

// CreateRecord ingests a text or modality-preserving visual media memory record
// into Warm SSD (with optional immediate hot-RAM staging).
func (e *Engine) CreateRecord(in CreateRecordInput) (RecordDetail, bool, error) {
	if e == nil || e.store == nil {
		return RecordDetail{}, false, errors.New("memory engine is not initialized")
	}
	content := strings.TrimSpace(in.Content)
	if content == "" && strings.TrimSpace(in.MediaBase64) == "" {
		return RecordDetail{}, false, errors.New("content or media_base64 is required")
	}

	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "" {
		if strings.TrimSpace(in.MediaBase64) != "" {
			kind = KindMedia
		} else {
			kind = KindFact
		}
	}
	modality := strings.ToLower(strings.TrimSpace(in.Modality))
	if modality == "" {
		if strings.TrimSpace(in.MediaBase64) != "" {
			modality = ModalityImage
		} else {
			modality = ModalityText
		}
	}
	if content == "" {
		content = strings.TrimSpace(in.Title)
		if content == "" {
			content = "Visual media asset: " + nonEmpty(in.MediaFilename, "image")
		}
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = truncateRunes(strings.Join(strings.Fields(content), " "), 72)
	}
	rawContent := strings.TrimSpace(in.RawContent)
	if rawContent == "" {
		rawContent = content
	}
	imp := in.Importance
	if imp <= 0 {
		imp = 0.6
	}
	conf := in.Confidence
	if conf <= 0 {
		conf = 0.9
	}
	confirm := strings.ToLower(strings.TrimSpace(in.Confirmation))
	if confirm == "" {
		confirm = ConfirmConfirmed
	}

	recID, err := newID("mem")
	if err != nil {
		return RecordDetail{}, false, err
	}

	var mediaAsset *MediaAsset
	if strings.TrimSpace(in.MediaBase64) != "" {
		if e.media == nil || e.warmDir == "" {
			return RecordDetail{}, false, errors.New("media storage requires a persistent warm memory directory")
		}
		mediaAsset, err = e.media.StoreBase64(recID, in.MediaFilename, in.MediaMimeType, in.MediaBase64, content, in.MediaMetadata)
		if err != nil {
			return RecordDetail{}, false, err
		}
		if strings.HasPrefix(mediaAsset.MimeType, "image/") {
			modality = ModalityImage
		} else {
			modality = ModalityMedia
		}
	}

	now := time.Now().UTC()
	rec := Record{
		ID:         recID,
		Tier:       TierWarm,
		Kind:       kind,
		Modality:   modality,
		Title:      title,
		Content:    content,
		RawContent: rawContent,
		Summary:    strings.TrimSpace(in.Summary),
		Tags:       normalizeTags(in.Tags),
		Provenance: Provenance{
			SourceType:      nonEmpty(strings.TrimSpace(in.SourceType), "user"),
			SourceSessionID: strings.TrimSpace(in.SourceSession),
			SourceRef:       strings.TrimSpace(in.SourceRef),
			ObservedAt:      now,
			Confidence:      conf,
			Confirmation:    confirm,
		},
		Pinned:         in.Pinned,
		Importance:     imp,
		LastAccessedAt: now,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	saved, existed, err := e.store.UpsertRecord(rec, mediaAsset)
	if err != nil {
		return RecordDetail{}, false, err
	}
	if in.StageHot || saved.Pinned || saved.Importance >= 0.7 {
		e.hot.Stage(saved)
		saved.HotCached = true
	}
	detail, _, err := e.store.GetRecord(saved.ID)
	if err != nil {
		return RecordDetail{Record: saved}, existed, nil
	}
	detail.Record.HotCached = e.hot.Contains(detail.Record.ID)
	return detail, existed, nil
}

// CaptureGeneratedImage automatically preserves a ComfyUI-generated image in
// modality-preserving form (WebP preview + original + prompt/seed/model metadata).
func (e *Engine) CaptureGeneratedImage(sessionID, prompt, negativePrompt, model string, seed int64, filename, mimeType, dataBase64 string) (RecordDetail, error) {
	if e == nil || e.warmDir == "" || strings.TrimSpace(dataBase64) == "" {
		return RecordDetail{}, nil
	}
	meta := map[string]string{
		"prompt":          strings.TrimSpace(prompt),
		"negative_prompt": strings.TrimSpace(negativePrompt),
		"model":           strings.TrimSpace(model),
		"seed":            fmt.Sprintf("%d", seed),
		"pipeline":        "media.image.generate",
	}
	detail, _, err := e.CreateRecord(CreateRecordInput{
		Kind:          KindMedia,
		Modality:      ModalityImage,
		Title:         "Generated image: " + truncateRunes(prompt, 56),
		Content:       fmt.Sprintf("Generated image for prompt: %s (model: %s, seed: %d)", strings.TrimSpace(prompt), strings.TrimSpace(model), seed),
		RawContent:    strings.TrimSpace(prompt),
		Summary:       truncateRunes(prompt, 160),
		Tags:          append([]string{"generated-image", "comfyui"}, extractSearchTokens(prompt)...),
		SourceType:    "image_gen",
		SourceSession: sessionID,
		SourceRef:     filename,
		Confidence:    1.0,
		Confirmation:  ConfirmConfirmed,
		Importance:    0.72,
		StageHot:      true,
		MediaFilename: filename,
		MediaMimeType: mimeType,
		MediaBase64:   dataBase64,
		MediaMetadata: meta,
	})
	return detail, err
}

// QueryRecords returns filtered records annotated with live hot-cache & retention score.
func (e *Engine) QueryRecords(filter QueryFilter) ([]Record, error) {
	if e == nil || e.store == nil {
		return nil, errors.New("memory engine is not initialized")
	}
	if strings.EqualFold(strings.TrimSpace(filter.Tier), TierHot) {
		// Filter to records currently staged in Volatile RAM working memory.
		allWarm, err := e.store.QueryRecords(QueryFilter{
			Query:    filter.Query,
			Kind:     filter.Kind,
			Modality: filter.Modality,
			Pinned:   filter.Pinned,
			Limit:    filter.Limit,
		})
		if err != nil {
			return nil, err
		}
		inbound := e.store.InboundRelationCounts()
		now := time.Now().UTC()
		out := make([]Record, 0)
		for _, r := range allWarm {
			if !e.hot.Contains(r.ID) {
				continue
			}
			r.HotCached = true
			r.RetentionScore = ComputeRetentionScore(r, inbound[r.ID], now, e.policy.EffectiveWarmRetentionDays())
			out = append(out, r)
		}
		return out, nil
	}

	recs, err := e.store.QueryRecords(filter)
	if err != nil {
		return nil, err
	}
	inbound := e.store.InboundRelationCounts()
	now := time.Now().UTC()
	warmDays := e.policy.EffectiveWarmRetentionDays()
	for i := range recs {
		recs[i].HotCached = e.hot.Contains(recs[i].ID)
		recs[i].RetentionScore = ComputeRetentionScore(recs[i], inbound[recs[i].ID], now, warmDays)
	}
	return recs, nil
}

// GetRecord returns full record detail with provenance, revisions, relations, and media.
func (e *Engine) GetRecord(id string) (RecordDetail, bool, error) {
	if e == nil || e.store == nil {
		return RecordDetail{}, false, errors.New("memory engine is not initialized")
	}
	detail, found, err := e.store.GetRecord(id)
	if err != nil || !found {
		return detail, found, err
	}
	detail.Record.HotCached = e.hot.Contains(detail.Record.ID)
	inbound := e.store.InboundRelationCounts()
	detail.Record.RetentionScore = ComputeRetentionScore(detail.Record, inbound[detail.Record.ID], time.Now().UTC(), e.policy.EffectiveWarmRetentionDays())
	return detail, true, nil
}

// UpdateRecord modifies metadata, appends non-destructive revisions, or changes tier.
func (e *Engine) UpdateRecord(id string, in UpdateRecordInput) (RecordDetail, error) {
	if e == nil || e.store == nil {
		return RecordDetail{}, errors.New("memory engine is not initialized")
	}
	detail, err := e.store.UpdateMetadata(id, in)
	if err != nil {
		return RecordDetail{}, err
	}
	if in.TargetTier != nil {
		switch strings.ToLower(strings.TrimSpace(*in.TargetTier)) {
		case TierHot:
			if detail.Record.Tier == TierDeep {
				if err := e.PromoteRecordToWarm(detail.Record.ID); err != nil {
					return RecordDetail{}, err
				}
			}
			e.hot.Stage(detail.Record)
		case TierWarm:
			if detail.Record.Tier == TierDeep {
				if err := e.PromoteRecordToWarm(detail.Record.ID); err != nil {
					return RecordDetail{}, err
				}
			}
		case TierDeep:
			if err := e.DemoteRecordToDeep(detail.Record.ID); err != nil {
				return RecordDetail{}, err
			}
		default:
			return RecordDetail{}, fmt.Errorf("unsupported target_tier %q (expected hot, warm, or deep)", *in.TargetTier)
		}
	} else if detail.Record.Pinned {
		if detail.Record.Tier == TierDeep {
			_ = e.PromoteRecordToWarm(detail.Record.ID)
		}
		e.hot.Stage(detail.Record)
	}
	updated, _, err := e.GetRecord(detail.Record.ID)
	return updated, err
}

// DeleteRecord removes a memory record from both hot cache and durable store.
func (e *Engine) DeleteRecord(id string) error {
	if e == nil || e.store == nil {
		return errors.New("memory engine is not initialized")
	}
	e.hot.Remove(id)
	return e.store.DeleteRecord(id)
}

// Recall executes Role 1 (romy-think Active Conversational Context Enrichment):
// retrieves top relevant context across volatile RAM, Warm SSD, romy-know
// Knowledge Bases, and Deep HDD (automatically promoting reused Deep records),
// optionally synthesizes a concise context block with the active enrichment
// model, and falls back deterministically so chat remains snappy.
func (e *Engine) Recall(ctx context.Context, query, sessionID string, maxHits int) RecallResult {
	return e.RecallWithCollection(ctx, query, sessionID, "", maxHits)
}

// RecallWithCollection behaves like Recall but optionally focuses romy-know
// retrieval on a single curated Topic Knowledge Base (when collection != "").
func (e *Engine) RecallWithCollection(ctx context.Context, query, sessionID, collection string, maxHits int) RecallResult {
	start := time.Now()
	if maxHits <= 0 {
		maxHits = 5
	}
	res := RecallResult{
		Query: strings.TrimSpace(query),
		Hits:  []RecallHit{},
	}
	if e == nil || e.store == nil || res.Query == "" {
		res.DurationMS = time.Since(start).Milliseconds()
		return res
	}

	tokens := extractSearchTokens(res.Query)
	if len(tokens) == 0 {
		res.DurationMS = time.Since(start).Milliseconds()
		return res
	}

	seen := map[string]bool{}
	hits := make([]RecallHit, 0, maxHits*2)

	// 1. Check Layer 2 Volatile RAM Working Memory first (zero disk I/O).
	for _, rec := range e.hot.Search(tokens, maxHits) {
		if seen[rec.ID] || rec.Provenance.Confirmation == ConfirmSuperseded {
			continue
		}
		seen[rec.ID] = true
		hits = append(hits, recordToRecallHit(rec, TierHot, 1.15+rec.Importance*0.3, false))
	}

	// 2. Search Layer 3 Warm SSD + Layer 5 Deep HDD metadata via SQLite FTS5.
	dbRecs, err := e.store.QueryRecords(QueryFilter{Query: res.Query, Limit: maxHits * 2})
	if err == nil {
		for idx, rec := range dbRecs {
			if seen[rec.ID] || rec.Provenance.Confirmation == ConfirmSuperseded {
				continue
			}
			seen[rec.ID] = true
			layer := rec.Tier
			if layer == "" {
				layer = TierWarm
			}
			promoted := false
			// Reuse-based automatic promotion: touching a Deep record promotes it back to Warm + Hot!
			if layer == TierDeep {
				if pErr := e.PromoteRecordToWarm(rec.ID); pErr == nil {
					promoted = true
				}
			}
			score := (1.0 / (1.0 + float64(idx)*0.2)) + rec.Importance*0.25 + float64(rec.ReuseCount)*0.03
			if rec.Pinned {
				score += 0.3
			}
			hits = append(hits, recordToRecallHit(rec, layer, score, promoted))
		}
	}

	// 3. Query Layer 4 Structured Knowledge Bases (romy-know).
	if e.know != nil {
		kHits, kErr := e.know.Search(ctx, res.Query, collection, maxHits)
		if kErr == nil {
			for _, kh := range kHits {
				key := "kb:" + kh.DocumentID + ":" + fmt.Sprintf("%d", kh.ChunkIndex)
				if seen[key] {
					continue
				}
				seen[key] = true
				boost := 0.15
				if strings.TrimSpace(collection) != "" {
					boost = 0.45 // prioritize explicitly focused Topic KB
				}
				hits = append(hits, RecallHit{
					ID:           kh.DocumentID,
					SourceLayer:  TierKnowledge,
					Kind:         KindKnowledge,
					Modality:     ModalityText,
					Title:        kh.Title,
					Excerpt:      kh.Excerpt,
					Citation:     kh.Citation,
					Score:        kh.Score + boost,
					Confirmation: ConfirmConfirmed,
				})
			}
		}
	}

	sort.Slice(hits, func(i, j int) bool {
		return hits[i].Score > hits[j].Score
	})
	if len(hits) > maxHits {
		hits = hits[:maxHits]
	}

	// Touch reuse counters & stage recalled warm memory items into Volatile RAM.
	for i := range hits {
		if hits[i].SourceLayer != TierKnowledge {
			if updated, found, tErr := e.store.TouchAccess(hits[i].ID); tErr == nil && found {
				e.hot.Stage(updated)
			}
		}
	}

	res.Hits = hits
	if len(hits) > 0 {
		verbatimBlock := buildDeterministicContextBlock(hits)
		res.ContextBlock = verbatimBlock
		// Optional fast LLM enrichment pass (Role 1) when enabled and a managed pipe is available.
		// Always retain verbatim structured knowledge excerpts (pinouts, tables, specs) so
		// summarization can never drop exact rows or technical facts.
		if e.policy.IsEnrichmentEnabled() && e.runner != nil && len(hits) >= 2 {
			eCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			defer cancel()
			if brief, modelUsed, ok := e.synthesizeEnrichment(eCtx, res.Query, hits); ok {
				res.ContextBlock = brief + "\n\n" + verbatimBlock
				res.EnrichedByLLM = true
				res.ModelUsed = modelUsed
			}
		}
	}
	res.DurationMS = time.Since(start).Milliseconds()
	return res
}

func (e *Engine) synthesizeEnrichment(ctx context.Context, query string, hits []RecallHit) (string, string, bool) {
	var b strings.Builder
	b.WriteString("User prompt: ")
	b.WriteString(query)
	b.WriteString("\n\nCandidate retrieved context items:\n")
	for i, h := range hits {
		fmt.Fprintf(&b, "%d. [%s/%s] %s — %s (citation: %s)\n", i+1, h.SourceLayer, h.Kind, h.Title, h.Excerpt, h.Citation)
	}
	sys := `You are Romy's active context enricher (romy-think).
Given the user prompt and candidate retrieved memory/knowledge items, select ONLY the genuinely relevant facts, preferences, or visual references and output a crisp bulleted context brief (max 5 bullets).
Preserve exact technical terms, file paths, and citations in brackets. If nothing is clearly relevant, reply with NONE.`

	out, err := e.runner.RunRolePrompt(ctx, "context.enrich", sys, b.String(), 220)
	if err != nil {
		return "", "", false
	}
	clean := strings.TrimSpace(out.Content)
	if clean == "" || strings.EqualFold(clean, "NONE") || strings.HasPrefix(strings.ToUpper(clean), "NONE.") {
		return "", out.Model, false
	}
	block := "<romy_context>\nRelevant recalled memory & knowledge (use if helpful; do not invent beyond evidence):\n" + clean + "\n</romy_context>"
	return block, out.Model, true
}

func recordToRecallHit(rec Record, layer string, score float64, promoted bool) RecallHit {
	excerpt := rec.Summary
	if strings.TrimSpace(excerpt) == "" {
		excerpt = truncateRunes(rec.Content, 300)
	}
	citation := fmt.Sprintf("memory:%s (%s, %s)", rec.ID, rec.Kind, rec.Provenance.Confirmation)
	hit := RecallHit{
		ID:           rec.ID,
		SourceLayer:  layer,
		Kind:         rec.Kind,
		Modality:     rec.Modality,
		Title:        rec.Title,
		Excerpt:      excerpt,
		Citation:     citation,
		Score:        score,
		Confirmation: rec.Provenance.Confirmation,
		Promoted:     promoted,
	}
	if rec.Media != nil {
		hit.MediaID = rec.Media.ID
		hit.WebPURL = "/api/v1/memory/media/" + rec.Media.ID + "?variant=webp"
		if rec.Media.Width > 0 && rec.Media.Height > 0 {
			hit.Excerpt = fmt.Sprintf("%s [visual asset %dx%d %s]", hit.Excerpt, rec.Media.Width, rec.Media.Height, rec.Media.WebPStatus)
		}
	}
	return hit
}

func buildDeterministicContextBlock(hits []RecallHit) string {
	var b strings.Builder
	b.WriteString("<romy_context>\nRelevant recalled memory & knowledge (use when helpful; cite accurately):\n")
	for _, h := range hits {
		fmt.Fprintf(&b, "- [%s · %s] %s: %s (%s)\n", h.SourceLayer, h.Kind, h.Title, h.Excerpt, h.Citation)
	}
	b.WriteString("</romy_context>")
	return b.String()
}

// Status returns a complete live snapshot across all 5 memory layers,
// curation backlog, and romy-know adapters.
func (e *Engine) Status(ctx context.Context) EngineStatus {
	if e == nil || e.store == nil {
		return EngineStatus{Ready: false}
	}
	e.mu.RLock()
	policy := e.policy
	warmDir := e.warmDir
	deepDir := e.deepDir
	lastCons := e.lastConsolidation
	lastLife := e.lastLifecycle
	workerLive := e.workerLive
	e.mu.RUnlock()

	counts := e.store.Counts()
	transientLayer, activeSessions := e.hot.TransientStatus()
	hotLayer := e.hot.HotStatus()

	var warmDBSize int64
	if warmDir != "" {
		if info, err := os.Stat(filepath.Join(warmDir, "memory.db")); err == nil {
			warmDBSize = info.Size()
		}
	}
	warmLayer := LayerStatus{
		Layer:       3,
		ID:          TierWarm,
		Name:        "Persistent Memory (Warm SSD)",
		Medium:      "SSD SQLite FTS5 + WebP/Original Media",
		Active:      true,
		Volatile:    false,
		Path:        warmDir,
		RecordCount: counts.WarmRecords,
		UsedBytes:   warmDBSize + counts.WarmMediaBytes,
		Note:        fmt.Sprintf("Default warm retention: %d days (pinned & reused items stay warm)", policy.EffectiveWarmRetentionDays()),
	}

	knowLayer := e.know.LayerStatus(ctx)
	knowAdapters := e.know.AdapterStatuses(ctx)

	deepConfigured := deepDir != ""
	deepLayer := LayerStatus{
		Layer:       5,
		ID:          TierDeep,
		Name:        "Deep Retention (Archive HDD)",
		Medium:      "Deep HDD Archive",
		Active:      deepConfigured,
		Volatile:    false,
		Path:        deepDir,
		RecordCount: counts.DeepRecords,
		UsedBytes:   counts.DeepMediaBytes,
		Note:        "Configure an Archive / Deep HDD path in Storage to enable automatic aging demotion",
	}
	if deepConfigured {
		deepLayer.Note = "Verified archival tier; recalled deep items auto-promote back to Warm SSD"
	}

	return EngineStatus{
		Ready:              true,
		Layers:             []LayerStatus{transientLayer, hotLayer, warmLayer, knowLayer, deepLayer},
		TotalRecords:       counts.TotalRecords,
		MediaRecords:       counts.MediaRecords,
		RelationCount:      counts.RelationCount,
		RevisionCount:      counts.RevisionCount,
		QueuePending:       counts.QueuePending,
		QueueNeedsReview:   counts.QueueNeedsReview,
		QueueFailed:        counts.QueueFailed,
		ActiveSessions:     activeSessions,
		Policy:             policy,
		KnowledgeAdapters:  knowAdapters,
		LastConsolidation:  lastCons,
		LastLifecycleRun:   lastLife,
		CurationWorkerLive: workerLive,
	}
}
