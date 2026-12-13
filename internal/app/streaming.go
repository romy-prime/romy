package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"romy/internal/connectors"
	"romy/internal/memory"
)

// PipelineSelection describes the resolved Romy-managed connector and model
// chosen to execute a pipeline.
type PipelineSelection struct {
	PipelineID      string             `json:"pipeline_id"`
	OperationID     string             `json:"operation_id"`
	BackendID       string             `json:"backend_id"`
	Provider        string             `json:"provider"`
	Model           string             `json:"model"`
	SelectionMode   string             `json:"selection_mode"`
	SelectionReason string             `json:"selection_reason"`
	RecalledContext []memory.RecallHit `json:"recalled_context,omitempty"`
}

// ExecuteConnectorStream validates ownership and dispatches a streaming
// connector operation for a Romy-managed backend. Non-owned external endpoints
// are rejected before any request is sent.
func (s *Service) ExecuteConnectorStream(
	ctx context.Context,
	backendID string,
	operationID string,
	input json.RawMessage,
	emit connectors.StreamCallback,
) error {
	if s == nil {
		return errors.New("Romy Core service is not initialized")
	}
	if ctx == nil {
		return errors.New("connector operation context is required")
	}
	backend, ok := s.GetBackend(backendID)
	if !ok {
		return fmt.Errorf("connector instance %q not found", backendID)
	}
	if !backend.Enabled {
		return fmt.Errorf("connector instance %q is disabled", backendID)
	}
	if err := requireManagedBackend(s.Config.Snapshot(), backendID); err != nil {
		return err
	}
	if s.ConnectorExecution == nil {
		return errors.New("connector execution is not configured")
	}

	return s.ConnectorExecution.ExecuteStream(ctx, connectors.Instance{
		ID:      backend.ID,
		TypeID:  backend.Provider,
		BaseURL: backend.BaseURL,
		CPUOnly: s.isCPUOnlyBackend(backend),
	}, operationID, input, func(ev connectors.StreamEvent) error {
		if ev.Done {
			s.recordVerifiedCapability(backend, operationID)
		}
		return emit(ev)
	})
}

// GenerateChatStream executes a streaming text-only inference.chat request for
// a Romy-managed connector.
func (s *Service) GenerateChatStream(
	ctx context.Context,
	backendID string,
	request connectors.ChatRequest,
	emit connectors.StreamCallback,
) error {
	if err := request.Validate(); err != nil {
		return err
	}
	input, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode Romy chat request: %w", err)
	}
	return s.ExecuteConnectorStream(ctx, backendID, connectors.ChatOperationID, input, emit)
}

// GenerateTextStream executes a streaming text-only inference.generate request
// for a Romy-managed connector.
func (s *Service) GenerateTextStream(
	ctx context.Context,
	backendID string,
	request connectors.GenerateRequest,
	emit connectors.StreamCallback,
) error {
	if err := request.Validate(); err != nil {
		return err
	}
	input, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode Romy generation request: %w", err)
	}
	return s.ExecuteConnectorStream(ctx, backendID, connectors.GenerateOperationID, input, emit)
}

// GenerateImageStream executes a streaming media.generate request for a
// Romy-managed media connector (such as ComfyUI).
func (s *Service) GenerateImageStream(
	ctx context.Context,
	backendID string,
	request connectors.ImageGenerateRequest,
	emit connectors.StreamCallback,
) error {
	if err := request.Validate(); err != nil {
		return err
	}
	input, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode Romy media generation request: %w", err)
	}
	return s.ExecuteConnectorStream(ctx, backendID, connectors.MediaGenerateOperationID, input, emit)
}

// PreparePipelineStream validates the pipeline request and resolves the
// Romy-managed connector and model BEFORE an HTTP handler switches to SSE,
// returning the resolved selection plus a starter closure that streams events.
func (s *Service) PreparePipelineStream(
	ctx context.Context,
	req PipelineExecuteRequest,
) (PipelineSelection, func(context.Context, connectors.StreamCallback) error, error) {
	if s == nil {
		return PipelineSelection{}, nil, errors.New("Romy Core service is not initialized")
	}
	pipelineID := strings.TrimSpace(req.PipelineID)
	if pipelineID == "" {
		return PipelineSelection{}, nil, errors.New("pipeline_id is required")
	}

	evals := s.EvaluatePipelines(ctx)
	selectedBackendID := strings.TrimSpace(req.BackendID)
	selectedModel := strings.TrimSpace(req.Model)
	selectedProvider := ""
	selectionMode := "auto"
	selectionReason := ""

	if strings.EqualFold(pipelineID, "auto") {
		autoPipe, autoBackend, autoModel, autoMode, autoReason, effPrompt, refreshed, autoErr := s.resolveOrchestratedPipeline(ctx, req, evals)
		if autoErr != nil {
			return PipelineSelection{}, nil, autoErr
		}
		evals = refreshed
		pipelineID = autoPipe
		if effPrompt != "" {
			req.Prompt = effPrompt
		}
		if selectedBackendID == "" && selectedModel == "" {
			selectedBackendID = autoBackend
			selectedModel = autoModel
			selectionMode = autoMode
			selectionReason = autoReason
		}
	}

	var eval *PipelineEvaluation
	for i := range evals {
		if evals[i].Pipeline.ID == pipelineID {
			eval = &evals[i]
			break
		}
	}
	if eval == nil {
		return PipelineSelection{}, nil, fmt.Errorf("pipeline %q not found", pipelineID)
	}

	if selectedBackendID == "" && selectedModel == "" {
		if !eval.Available || eval.Recommended == nil {
			return PipelineSelection{}, nil, fmt.Errorf("pipeline %q is unavailable: %s", pipelineID, eval.UnavailableReason)
		}
		selectedBackendID = eval.Recommended.BackendID
		selectedProvider = eval.Recommended.Provider
		selectedModel = eval.Recommended.Model
		selectionReason = eval.Recommended.Reason
	} else {
		if selectionMode != "coach-auto" {
			selectionMode = "manual"
		}
		var matched *PipelineCandidate
		for i := range eval.Candidates {
			c := &eval.Candidates[i]
			if !c.Suitable {
				continue
			}
			if selectedBackendID != "" && c.BackendID != selectedBackendID {
				continue
			}
			if selectedModel != "" && !strings.EqualFold(c.Model, selectedModel) {
				continue
			}
			matched = c
			break
		}
		if matched != nil {
			selectedBackendID = matched.BackendID
			selectedProvider = matched.Provider
			selectedModel = matched.Model
			if selectionMode != "coach-auto" {
				selectionReason = "User selected (" + matched.Reason + ")"
			}
		} else {
			if selectedBackendID == "" || selectedModel == "" {
				return PipelineSelection{}, nil, fmt.Errorf("no suitable candidate matches backend=%q model=%q for pipeline %q", selectedBackendID, selectedModel, pipelineID)
			}
			backend, ok := s.GetBackend(selectedBackendID)
			if !ok {
				return PipelineSelection{}, nil, fmt.Errorf("connector instance %q not found", selectedBackendID)
			}
			if !backend.Enabled {
				return PipelineSelection{}, nil, fmt.Errorf("connector instance %q is disabled", selectedBackendID)
			}
			if err := requireManagedBackend(s.Config.Snapshot(), selectedBackendID); err != nil {
				return PipelineSelection{}, nil, err
			}
			if _, err := connectors.BuiltinEndpointRegistry().Resolve(backend.Provider, eval.Pipeline.RequiredOperation); err != nil {
				return PipelineSelection{}, nil, fmt.Errorf("connector %q cannot execute pipeline %q: %w", selectedBackendID, pipelineID, err)
			}
			selectedProvider = backend.Provider
			selectionReason = "User-specified connector and model"
		}
	}

	selection := PipelineSelection{
		PipelineID:      pipelineID,
		OperationID:     eval.Pipeline.RequiredOperation,
		BackendID:       selectedBackendID,
		Provider:        selectedProvider,
		Model:           selectedModel,
		SelectionMode:   selectionMode,
		SelectionReason: selectionReason,
	}

	switch eval.Pipeline.RequiredOperation {
	case connectors.ChatOperationID:
		messages := make([]connectors.ChatMessage, 0, len(req.Messages)+2)
		systemPrompt := strings.TrimSpace(req.System)
		if systemPrompt == "" && !(pipelineID == "text.proofread" && looksLikeGrammarOnlyModel(selectedModel)) {
			systemPrompt = eval.Pipeline.DefaultSystem
		}
		enrichedSystem, recalled := s.enrichChatSystemPrompt(ctx, req, pipelineID, systemPrompt)
		selection.RecalledContext = recalled
		if len(recalled) > 0 {
			selection.SelectionReason += formatRecallSummary(recalled)
		}
		hasSystem := false
		for _, m := range req.Messages {
			if m.Role == "system" {
				hasSystem = true
				break
			}
		}
		if enrichedSystem != "" && !hasSystem {
			messages = append(messages, connectors.ChatMessage{Role: "system", Content: enrichedSystem})
		}
		messages = append(messages, req.Messages...)
		if strings.TrimSpace(req.Prompt) != "" {
			messages = append(messages, connectors.ChatMessage{Role: "user", Content: req.Prompt})
		}
		chatReq := connectors.ChatRequest{
			Model:       selectedModel,
			Messages:    messages,
			Temperature: req.Temperature,
			TopP:        req.TopP,
			MaxTokens:   req.MaxTokens,
			Stop:        req.Stop,
		}
		if err := chatReq.Validate(); err != nil {
			return PipelineSelection{}, nil, err
		}
		latestUser := extractLatestUserText(req)
		return selection, func(streamCtx context.Context, emit connectors.StreamCallback) error {
			var assistantBuf strings.Builder
			err := s.GenerateChatStream(streamCtx, selectedBackendID, chatReq, func(ev connectors.StreamEvent) error {
				if ev.Delta != "" {
					assistantBuf.WriteString(ev.Delta)
				}
				return emit(ev)
			})
			if err == nil && !req.DisableMemory {
				if eng := s.memoryEngine(); eng != nil {
					if latestUser != "" {
						eng.RecordTurn(req.SessionID, "user", latestUser, pipelineID)
					}
					if respText := strings.TrimSpace(assistantBuf.String()); respText != "" {
						eng.RecordTurn(req.SessionID, "assistant", respText, selectedModel)
					}
				}
			}
			return err
		}, nil

	case connectors.GenerateOperationID:
		prompt := strings.TrimSpace(req.Prompt)
		if prompt == "" && len(req.Messages) > 0 {
			prompt = req.Messages[len(req.Messages)-1].Content
		}
		genReq := connectors.GenerateRequest{
			Model:       selectedModel,
			Prompt:      prompt,
			Temperature: req.Temperature,
			TopP:        req.TopP,
			MaxTokens:   req.MaxTokens,
			Stop:        req.Stop,
		}
		if err := genReq.Validate(); err != nil {
			return PipelineSelection{}, nil, err
		}
		return selection, func(streamCtx context.Context, emit connectors.StreamCallback) error {
			return s.GenerateTextStream(streamCtx, selectedBackendID, genReq, emit)
		}, nil

	case connectors.MediaGenerateOperationID:
		imgReq := connectors.ImageGenerateRequest{
			Model:          selectedModel,
			Prompt:         req.Prompt,
			NegativePrompt: req.NegativePrompt,
			Width:          req.Width,
			Height:         req.Height,
			Steps:          req.Steps,
			CFGScale:       req.CFGScale,
			Seed:           req.Seed,
			Sampler:        req.Sampler,
			Scheduler:      req.Scheduler,
			BatchSize:      req.BatchSize,
			Workflow:       req.Workflow,
		}
		if err := imgReq.Validate(); err != nil {
			return PipelineSelection{}, nil, err
		}
		return selection, func(streamCtx context.Context, emit connectors.StreamCallback) error {
			return s.GenerateImageStream(streamCtx, selectedBackendID, imgReq, func(ev connectors.StreamEvent) error {
				if ev.Done && len(ev.Images) > 0 && !req.DisableMemory {
					s.captureGeneratedMedia(req.SessionID, req.Prompt, req.NegativePrompt, selectedModel, ev.Seed, ev.Images)
				}
				return emit(ev)
			})
		}, nil

	default:
		return PipelineSelection{}, nil, fmt.Errorf("pipeline %q requires operation %q which is not yet executable", pipelineID, eval.Pipeline.RequiredOperation)
	}
}
