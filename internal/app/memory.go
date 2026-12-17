package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"romy/internal/connectors"
	"romy/internal/memory"
	"romy/internal/webacquire"
)

// serviceModelRunner bridges romy-think & romy-learn to Romy Core's managed
// local inference pipes without ever calling unmanaged/external services.
type serviceModelRunner struct {
	svc *Service
}

func (r serviceModelRunner) RunRolePrompt(ctx context.Context, capabilityID, systemPrompt, userPrompt string, maxTokens int) (memory.ModelCallResult, error) {
	if r.svc == nil {
		return memory.ModelCallResult{}, errors.New("service unavailable")
	}
	backendID, model := r.pickTarget(capabilityID)
	if backendID == "" || model == "" {
		return memory.ModelCallResult{}, errors.New("no managed local text pipe available for " + capabilityID)
	}
	temp := 0.1
	req := connectors.ChatRequest{
		Model:       model,
		Temperature: &temp,
		MaxTokens:   &maxTokens,
		KeepAlive:   "60s",
		Messages: []connectors.ChatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
	}
	res, err := r.svc.GenerateChat(ctx, backendID, req)
	if err != nil {
		return memory.ModelCallResult{}, err
	}
	return memory.ModelCallResult{
		BackendID: backendID,
		Model:     model,
		Content:   res.Message.Content,
	}, nil
}

func (r serviceModelRunner) pickTarget(capabilityID string) (string, string) {
	cfg := r.svc.Config.Snapshot()
	// 1. Explicit assignment for requested capability (context.enrich / context.curate).
	for _, capID := range []string{capabilityID, "coach.advise"} {
		if assign, ok := cfg.Assignments[capID]; ok && assign.BackendID != "" && assign.Model != "" {
			if hasManagedRuntime(cfg, assign.BackendID) && !r.svc.IsManagedRuntimeStopped(assign.BackendID) {
				return assign.BackendID, assign.Model
			}
		}
	}
	return "", ""
}

func (s *Service) resolveMemoryOptions() memory.Options {
	cfg := s.Config.Snapshot()
	opts := memory.Options{
		Policy: cfg.MemoryTier,
		Runner: serviceModelRunner{svc: s},
	}

	// When a host .conf hierarchy is loaded, honor configured storage roots
	// directly (/etc/romycore.conf + /etc/romycore.d/*.conf). Otherwise keep
	// tests and standalone runs safely isolated inside stateDir (or :memory:).
	useConfiguredStorage := len(cfg.ConfigSources) > 0
	if useConfiguredStorage {
		if cfg.Storage.Contexts.Enabled && strings.TrimSpace(cfg.Storage.Contexts.Path) != "" {
			opts.WarmDir = filepath.Join(cfg.Storage.Contexts.Path, "engine")
		}
		if cfg.Storage.KnowledgeBase.Enabled && strings.TrimSpace(cfg.Storage.KnowledgeBase.Path) != "" {
			opts.KnowledgeDir = cfg.Storage.KnowledgeBase.Path
		}
		if cfg.Storage.AssetArchive.Enabled && strings.TrimSpace(cfg.Storage.AssetArchive.Path) != "" {
			opts.DeepDir = cfg.Storage.AssetArchive.Path
		}
	}

	if opts.WarmDir == "" && strings.TrimSpace(s.stateDir) != "" {
		opts.WarmDir = filepath.Join(s.stateDir, "memory")
	}
	if opts.KnowledgeDir == "" && strings.TrimSpace(s.stateDir) != "" {
		opts.KnowledgeDir = filepath.Join(s.stateDir, "knowledge")
	}
	return opts
}

// ReloadMemoryEngine re-initializes the 5-layer memory engine after loading
// /etc/romycore.conf + /etc/romycore.d/*.conf or updating storage paths.
func (s *Service) ReloadMemoryEngine() error {
	if s == nil {
		return nil
	}
	opts := s.resolveMemoryOptions()
	next, err := memory.OpenEngine(opts)
	if err != nil {
		return err
	}
	s.memoryMu.Lock()
	prev := s.Memory
	s.Memory = next
	s.memoryMu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}
	return nil
}

// StartMemoryBackground starts romy-learn's idle consolidation & tier lifecycle loop.
func (s *Service) StartMemoryBackground(ctx context.Context) {
	if eng := s.memoryEngine(); eng != nil {
		eng.StartBackgroundLoop(ctx)
	}
}

func (s *Service) memoryEngine() *memory.Engine {
	if s == nil {
		return nil
	}
	s.memoryMu.RLock()
	defer s.memoryMu.RUnlock()
	return s.Memory
}

func (s *Service) MemoryStatus(ctx context.Context) memory.EngineStatus {
	eng := s.memoryEngine()
	if eng == nil {
		return memory.EngineStatus{Ready: false}
	}
	return eng.Status(ctx)
}

func (s *Service) QueryMemoryRecords(filter memory.QueryFilter) ([]memory.Record, error) {
	eng := s.memoryEngine()
	if eng == nil {
		return nil, errors.New("memory engine is not initialized")
	}
	return eng.QueryRecords(filter)
}

func (s *Service) CreateMemoryRecord(in memory.CreateRecordInput) (memory.RecordDetail, bool, error) {
	eng := s.memoryEngine()
	if eng == nil {
		return memory.RecordDetail{}, false, errors.New("memory engine is not initialized")
	}
	return eng.CreateRecord(in)
}

func (s *Service) GetMemoryRecord(id string) (memory.RecordDetail, bool, error) {
	eng := s.memoryEngine()
	if eng == nil {
		return memory.RecordDetail{}, false, errors.New("memory engine is not initialized")
	}
	return eng.GetRecord(id)
}

func (s *Service) UpdateMemoryRecord(id string, in memory.UpdateRecordInput) (memory.RecordDetail, error) {
	eng := s.memoryEngine()
	if eng == nil {
		return memory.RecordDetail{}, errors.New("memory engine is not initialized")
	}
	return eng.UpdateRecord(id, in)
}

func (s *Service) DeleteMemoryRecord(id string) error {
	eng := s.memoryEngine()
	if eng == nil {
		return errors.New("memory engine is not initialized")
	}
	return eng.DeleteRecord(id)
}

func (s *Service) ReadMemoryMedia(mediaID, variant string) ([]byte, string, string, error) {
	eng := s.memoryEngine()
	if eng == nil {
		return nil, "", "", errors.New("memory engine is not initialized")
	}
	return eng.ReadMediaBytes(mediaID, variant)
}

func (s *Service) RecallContext(ctx context.Context, query, sessionID string, limit int) memory.RecallResult {
	eng := s.memoryEngine()
	if eng == nil {
		return memory.RecallResult{Query: query, Hits: []memory.RecallHit{}}
	}
	return eng.Recall(ctx, query, sessionID, limit)
}

func (s *Service) ConsolidateMemory(ctx context.Context, sessionID string, additional ...memory.TransientTurn) (memory.ConsolidationReport, error) {
	eng := s.memoryEngine()
	if eng == nil {
		return memory.ConsolidationReport{}, errors.New("memory engine is not initialized")
	}
	var extra []memory.TransientTurn
	// If a specific persisted session was requested and isn't in the transient buffer,
	// pull its messages from the session store cleanly.
	if sid := strings.TrimSpace(sessionID); sid != "" && s.Sessions != nil {
		if detail, found, err := s.Sessions.Get(sid); err == nil && found {
			for _, m := range detail.Messages {
				extra = append(extra, memory.TransientTurn{
					SessionID: sid,
					Role:      m.Role,
					Content:   m.Content,
					Meta:      m.Meta,
					Timestamp: m.CreatedAt,
				})
			}
		}
	}
	extra = append(extra, additional...)
	return eng.ConsolidateNow(ctx, sessionID, extra)
}

func (s *Service) RunMemoryLifecycle() memory.LifecycleReport {
	eng := s.memoryEngine()
	if eng == nil {
		return memory.LifecycleReport{RanAt: time.Now().UTC()}
	}
	return eng.RunLifecyclePass(time.Now().UTC())
}

func (s *Service) ListCurationQueue(status string, limit int) ([]memory.CurationJob, error) {
	eng := s.memoryEngine()
	if eng == nil {
		return nil, errors.New("memory engine is not initialized")
	}
	return eng.ListCurationQueue(status, limit)
}

func (s *Service) ReviewCurationJob(jobID, decision string) (memory.CurationJob, int, error) {
	eng := s.memoryEngine()
	if eng == nil {
		return memory.CurationJob{}, 0, errors.New("memory engine is not initialized")
	}
	return eng.ReviewCurationJob(jobID, decision)
}

func (s *Service) KnowledgeStatus(ctx context.Context) ([]memory.KnowledgeAdapterStatus, memory.LayerStatus) {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return nil, memory.LayerStatus{Layer: 4, ID: memory.TierKnowledge, Name: "Knowledge Bases (romy-know)"}
	}
	return eng.Know().AdapterStatuses(ctx), eng.Know().LayerStatus(ctx)
}

func (s *Service) KnowledgeCollections() ([]memory.KnowledgeCollection, error) {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return nil, errors.New("knowledge subsystem is not initialized")
	}
	return eng.Know().Collections()
}

func (s *Service) KnowledgeUpsertCollection(in memory.KnowledgeCollectionInput) (memory.KnowledgeCollection, error) {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return memory.KnowledgeCollection{}, errors.New("knowledge subsystem is not initialized")
	}
	return eng.Know().UpsertCollection(in)
}

func (s *Service) KnowledgeDeleteCollection(name string) error {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return errors.New("knowledge subsystem is not initialized")
	}
	return eng.Know().DeleteCollection(name)
}

func (s *Service) KnowledgeUpdateDocument(id string, in memory.KnowledgeDocumentUpdateInput) (memory.KnowledgeDocument, error) {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return memory.KnowledgeDocument{}, errors.New("knowledge subsystem is not initialized")
	}
	return eng.Know().UpdateDocument(id, in)
}

func (s *Service) KnowledgeDeleteDocument(id string) error {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return errors.New("knowledge subsystem is not initialized")
	}
	return eng.Know().DeleteDocument(id)
}

func (s *Service) KnowledgeIngestFolder(in memory.KnowledgeFolderIngestInput) (memory.KnowledgeFolderIngestReport, error) {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return memory.KnowledgeFolderIngestReport{}, errors.New("knowledge subsystem is not initialized")
	}
	return eng.Know().IngestFolder(in)
}

func (s *Service) KnowledgeListDocuments(collection string, limit int) ([]memory.KnowledgeDocument, error) {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return nil, errors.New("knowledge subsystem is not initialized")
	}
	return eng.Know().ListDocuments(collection, limit)
}

func (s *Service) KnowledgeGetDocument(id string) (memory.KnowledgeDocument, bool, error) {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return memory.KnowledgeDocument{}, false, errors.New("knowledge subsystem is not initialized")
	}
	return eng.Know().GetDocument(id)
}

func (s *Service) KnowledgeIngest(in memory.KnowledgeIngestInput) (memory.KnowledgeDocument, bool, error) {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return memory.KnowledgeDocument{}, false, errors.New("knowledge subsystem is not initialized")
	}
	doc, changed, err := eng.Know().Ingest(in)
	if err != nil {
		return memory.KnowledgeDocument{}, false, err
	}
	return doc, changed, nil
}

func (s *Service) KnowledgeSearch(ctx context.Context, query, collection string, limit int) ([]memory.KnowledgeSearchHit, error) {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return nil, errors.New("knowledge subsystem is not initialized")
	}
	return eng.Know().Search(ctx, query, collection, limit)
}

// enrichChatSystemPrompt performs Role 1 (romy-think) active recall and
// optional fail-closed WebBridge live lookups over Romy's WireGuard pool,
// appending grounded context to the system prompt when relevant evidence exists.
func (s *Service) enrichChatSystemPrompt(ctx context.Context, req PipelineExecuteRequest, pipelineID, baseSystem string) (string, []memory.RecallHit) {
	if pipelineID == "text.proofread" {
		return baseSystem, nil
	}
	query := extractLatestUserText(req)
	if query == "" {
		return baseSystem, nil
	}

	var blocks []string
	if strings.TrimSpace(baseSystem) != "" {
		blocks = append(blocks, strings.TrimSpace(baseSystem))
	}
	var allHits []memory.RecallHit

	// 1. Live WebBridge over split-tunnel WireGuard pool (world clock, weather, URL fetch, web search).
	webMode := strings.ToLower(strings.TrimSpace(req.WebMode))
	if webMode == "" {
		webMode = "auto"
	}
	if webMode != "off" {
		webQuery, followUpTriggered := buildContextualWebQuery(req, query)
		triggerWeb := webMode == "on" || webacquire.QueryNeedsWebBridge(webQuery) || followUpTriggered
		if triggerWeb {
			bridgeMode := "auto"
			if (webMode == "on" || followUpTriggered) && !webacquire.QueryWantsTime(webQuery) && !webacquire.QueryWantsWeather(webQuery) && webacquire.ExtractFirstURL(webQuery) == "" {
				bridgeMode = "search"
			}
			wCtx, cancel := context.WithTimeout(ctx, 11*time.Second)
			wRes, wErr := s.QueryWebBridge(wCtx, webacquire.WebBridgeRequest{
				Query:         webQuery,
				Mode:          bridgeMode,
				MaxResults:    4,
				ReadTopResult: true,
				RequireTunnel: true,
			})
			cancel()
			if wErr == nil && len(wRes.Hits) > 0 {
				webBlock, webHits := formatWebBridgeContextBlock(wRes)
				if webBlock != "" {
					blocks = append(blocks, webBlock)
					allHits = append(allHits, webHits...)
				}
			}
		}
	}

	// 2. Local 5-layer memory & romy-know Topic KB recall.
	eng := s.memoryEngine()
	if eng != nil && !req.DisableMemory {
		recall := eng.RecallWithCollection(ctx, query, req.SessionID, req.KnowledgeCollection, 4)
		if len(recall.Hits) > 0 && strings.TrimSpace(recall.ContextBlock) != "" {
			blocks = append(blocks, recall.ContextBlock)
			allHits = append(allHits, recall.Hits...)
		}
	}

	if len(blocks) == 0 {
		return "", allHits
	}
	return strings.Join(blocks, "\n\n"), allHits
}

// buildContextualWebQuery combines a short clarification follow-up (e.g.
// "USA, American Football") with the immediately preceding live-web user turn
// (e.g. "can you tell me if any football games are on tv tomorrow") so
// WebBridge searches the full intent instead of just the 3-word clarification.
func buildContextualWebQuery(req PipelineExecuteRequest, latest string) (string, bool) {
	if webacquire.QueryNeedsWebBridge(latest) || len(latest) > 90 || len(req.Messages) == 0 {
		return latest, false
	}
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if !strings.EqualFold(req.Messages[i].Role, "user") {
			continue
		}
		prev := strings.TrimSpace(req.Messages[i].Content)
		if prev == "" || strings.EqualFold(prev, latest) {
			continue
		}
		if webacquire.QueryNeedsWebBridge(prev) {
			return prev + " " + latest, true
		}
		break
	}
	return latest, false
}

func (s *Service) captureGeneratedMedia(sessionID, prompt, negativePrompt, model string, seed int64, images []connectors.GeneratedImage) {
	eng := s.memoryEngine()
	if eng == nil || len(images) == 0 {
		return
	}
	for _, img := range images {
		if strings.TrimSpace(img.DataBase64) == "" {
			continue
		}
		_, _ = eng.CaptureGeneratedImage(sessionID, prompt, negativePrompt, model, seed, img.Filename, img.MIMEType, img.DataBase64)
	}
}

func formatRecallSummary(hits []memory.RecallHit) string {
	if len(hits) == 0 {
		return ""
	}
	return fmt.Sprintf(" · recalled %d context item(s)", len(hits))
}
