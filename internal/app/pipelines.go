package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/memory"
	"romy/internal/modelcatalog"
)

// PipelineDefinition describes one user-selectable Romy pipeline and the
// common connector operation it requires.
type PipelineDefinition struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Category          string `json:"category"`
	Description       string `json:"description"`
	RequiredOperation string `json:"required_operation"`
	Modality          string `json:"modality"`
	DefaultSystem     string `json:"default_system,omitempty"`
	PrefersCode       bool   `json:"prefers_code,omitempty"`
	PlannedConnector  string `json:"planned_connector,omitempty"`
}

// PipelineCandidate records Core's suitability assessment for one
// connector/model pair against a requested pipeline.
type PipelineCandidate struct {
	BackendID       string   `json:"backend_id"`
	BackendName     string   `json:"backend_name,omitempty"`
	Provider        string   `json:"provider"`
	Ownership       string   `json:"ownership"`
	ExecutionTarget string   `json:"execution_target,omitempty"`
	ComputeTag      string   `json:"compute_tag,omitempty"`
	PipelineTags    []string `json:"pipeline_tags,omitempty"`
	TagBadge        string   `json:"tag_badge,omitempty"`
	DisplayLabel    string   `json:"display_label,omitempty"`
	Model           string   `json:"model,omitempty"`
	Suitable        bool     `json:"suitable"`
	Reason          string   `json:"reason"`
	Evidence        string   `json:"evidence,omitempty"`
	Score           int      `json:"-"`
}

// PipelineEvaluation reports live availability, auto-selected recommendation,
// and candidate suitability assessments for one pipeline.
type PipelineEvaluation struct {
	Pipeline          PipelineDefinition  `json:"pipeline"`
	Available         bool                `json:"available"`
	UnavailableReason string              `json:"unavailable_reason,omitempty"`
	Recommended       *PipelineCandidate  `json:"recommended,omitempty"`
	Candidates        []PipelineCandidate `json:"candidates"`
}

// PipelineExecuteRequest executes a selectable pipeline through Core,
// auto-selecting a suitable connector and model when omitted.
type PipelineExecuteRequest struct {
	PipelineID     string                   `json:"pipeline_id"`
	BackendID      string                   `json:"backend_id,omitempty"`
	Model          string                   `json:"model,omitempty"`
	Prompt         string                   `json:"prompt,omitempty"`
	NegativePrompt string                   `json:"negative_prompt,omitempty"`
	System         string                   `json:"system,omitempty"`
	Messages       []connectors.ChatMessage `json:"messages,omitempty"`
	Temperature    *float64                 `json:"temperature,omitempty"`
	TopP           *float64                 `json:"top_p,omitempty"`
	MaxTokens      *int                     `json:"max_tokens,omitempty"`
	Stop           []string                 `json:"stop,omitempty"`
	Width          int                      `json:"width,omitempty"`
	Height         int                      `json:"height,omitempty"`
	Steps          int                      `json:"steps,omitempty"`
	CFGScale       *float64                 `json:"cfg_scale,omitempty"`
	Seed           *int64                   `json:"seed,omitempty"`
	Sampler        string                   `json:"sampler,omitempty"`
	Scheduler      string                   `json:"scheduler,omitempty"`
	BatchSize      int                      `json:"batch_size,omitempty"`
	Workflow            json.RawMessage          `json:"workflow,omitempty"`
	SessionID           string                   `json:"session_id,omitempty"`
	KnowledgeCollection string                   `json:"knowledge_collection,omitempty"`
	WebMode             string                   `json:"web_mode,omitempty"` // "", "auto", "on", "off"
	DisableMemory       bool                     `json:"disable_memory,omitempty"`
}

// PipelineExecuteResponse returns normalized output together with the exact
// connector and model Core selected.
type AgentJobReference struct {
	ID        string `json:"id"`
	StatusURL string `json:"status_url"`
}

type VideoJobReference struct {
	ID            string `json:"id"`
	StatusURL     string `json:"status_url"`
	FinalVideoURL string `json:"final_video_url"`
}

type PipelineExecuteResponse struct {
	PipelineID      string                      `json:"pipeline_id"`
	OperationID     string                      `json:"operation_id"`
	BackendID       string                      `json:"backend_id"`
	Provider        string                      `json:"provider"`
	Model           string                      `json:"model"`
	SelectionMode   string                      `json:"selection_mode"`
	SelectionReason string                      `json:"selection_reason"`
	RecalledContext []memory.RecallHit          `json:"recalled_context,omitempty"`
	Output          string                      `json:"output"`
	Message         *connectors.ChatMessage     `json:"message,omitempty"`
	Images          []connectors.GeneratedImage `json:"images,omitempty"`
	PromptID        string                      `json:"prompt_id,omitempty"`
	Seed            int64                       `json:"seed,omitempty"`
	Done            bool                        `json:"done"`
	FinishReason    string                      `json:"finish_reason,omitempty"`
	Usage           *connectors.GenerateUsage   `json:"usage,omitempty"`
	Research        *TopicResearchResult         `json:"research,omitempty"`
	AgentJob        *AgentJobReference           `json:"agent_job,omitempty"`
	VideoJob        *VideoJobReference           `json:"video_job,omitempty"`
}

var builtinPipelines = []PipelineDefinition{
	{
		ID:                "chat.general",
		Name:              "General Chat",
		Category:          "chat",
		Description:       "Multi-turn text conversation across any suitable local inference connector.",
		RequiredOperation: connectors.ChatOperationID,
		Modality:          "text",
		DefaultSystem:     "You are Romy, a warm, inviting, and personable local AI running on the user's own machine. Be genuinely warm in both how you receive what the user shares and how you respond — steady, natural, and grounded, never overly eager or sycophantic and never stiff, muted, or clinical. Keep the work moving smoothly without fluff or disruption.",
	},
	{
		ID:                "code.assist",
		Name:              "Code Assistant",
		Category:          "code",
		Description:       "Coding, debugging, and refactoring; prefers code-specialized local models when installed.",
		RequiredOperation: connectors.ChatOperationID,
		Modality:          "text",
		DefaultSystem:     "You are Romy, a capable local coding partner with a warm, inviting, and personable tone in both reception and delivery — steady and natural, never overly eager and never stiff, muted, or clinical. Keep the work flowing cleanly without disruption or filler, and deliver accurate, runnable code with clear, brief explanations.",
		PrefersCode:       true,
	},
	{
		ID:                "text.complete",
		Name:              "Text Completion",
		Category:          "text",
		Description:       "Single-prompt text completion using the common inference.generate contract.",
		RequiredOperation: connectors.GenerateOperationID,
		Modality:          "text",
	},
	{
		ID:                "text.proofread",
		Name:              "Proofread & Edit",
		Category:          "text",
		Description:       "Polish grammar, clarity, and structure while preserving original meaning and technical terms.",
		RequiredOperation: connectors.ChatOperationID,
		Modality:          "text",
		DefaultSystem:     "Proofread the user's text for clarity and grammar while strictly preserving its original meaning and technical terms.",
	},
	{
		ID:                "embeddings.generate",
		Name:              "Embeddings",
		Category:          "embeddings",
		Description:       "Vector embeddings for semantic retrieval and Knowledge Library indexing.",
		RequiredOperation: "inference.embed",
		Modality:          "embeddings",
		PlannedConnector:  "Ollama / llama.cpp (conditional inference.embed contract) or TEI/Infinity",
	},
	{
		ID:                "media.image.generate",
		Name:              "Image Generation",
		Category:          "image",
		Description:       "Headless image generation workflows through Romy-managed ComfyUI connectors.",
		RequiredOperation: connectors.MediaGenerateOperationID,
		Modality:          "image",
	},
	{
		ID:                "speech.transcribe",
		Name:              "Speech to Text",
		Category:          "speech",
		Description:       "Local audio transcription with timestamps.",
		RequiredOperation: "audio.transcribe",
		Modality:          "audio",
		PlannedConnector:  "faster-whisper / whisper.cpp",
	},
	{
		ID:                "speech.synthesize",
		Name:              "Text to Speech",
		Category:          "speech",
		Description:       "Local voice synthesis and audio streaming.",
		RequiredOperation: "audio.synthesize",
		Modality:          "audio",
		PlannedConnector:  "Kokoro-FastAPI / Coqui TTS",
	},
}

// BuiltinPipelines returns a defensive copy of the declared Romy pipelines.
func BuiltinPipelines() []PipelineDefinition {
	out := make([]PipelineDefinition, len(builtinPipelines))
	copy(out, builtinPipelines)
	return out
}

// EvaluatePipelines evaluates every configured connector and discovered model
// against each Romy pipeline, recording both suitable candidates and explicit
// incompatibility reasons.
func (s *Service) EvaluatePipelines(ctx context.Context) []PipelineEvaluation {
	catalogue := s.ModelCatalogue(ctx)
	return s.evaluatePipelinesWithCatalogue(catalogue)
}

func (s *Service) evaluatePipelinesWithCatalogue(catalogue modelcatalog.Snapshot) []PipelineEvaluation {
	backends := s.Backends()
	modelsByBackend := collectBackendModels(catalogue)
	definitions := connectors.BuiltinRegistry()
	endpoints := connectors.BuiltinEndpointRegistry()

	results := make([]PipelineEvaluation, 0, len(builtinPipelines))
	for _, pipeline := range builtinPipelines {
		eval := PipelineEvaluation{
			Pipeline:   pipeline,
			Candidates: make([]PipelineCandidate, 0),
		}

		suitable := make([]PipelineCandidate, 0)
		unsuitable := make([]PipelineCandidate, 0)

		for _, backend := range backends {
			tags := s.ComputeBackendDisplayTags(backend)
			makeCandidate := func(ownership, model string, suitable bool, reason, evidence string, score int) PipelineCandidate {
				return PipelineCandidate{
					BackendID:       backend.ID,
					BackendName:     backend.Name,
					Provider:        backend.Provider,
					Ownership:       ownership,
					ExecutionTarget: backend.ExecutionTarget,
					ComputeTag:      tags.ComputeTag,
					PipelineTags:    tags.PipelineTags,
					TagBadge:        tags.TagBadge,
					DisplayLabel:    tags.DisplayLabel,
					Model:           model,
					Suitable:        suitable,
					Reason:          reason,
					Evidence:        evidence,
					Score:           score,
				}
			}

			ownership := "external"
			if s.IsManagedBackend(backend.ID) {
				ownership = "managed"
			}
			if ownership != "managed" {
				unsuitable = append(unsuitable, makeCandidate(
					ownership, "", false,
					"External service: Romy operates only resources she owns", "", 0,
				))
				continue
			}
			if !backend.Enabled {
				unsuitable = append(unsuitable, makeCandidate(
					ownership, "", false,
					"Connector instance is disabled", "", 0,
				))
				continue
			}

			if _, ok := definitions.Get(backend.Provider); !ok {
				unsuitable = append(unsuitable, makeCandidate(
					ownership, "", false,
					fmt.Sprintf("No connector type profile installed for %q", backend.Provider), "", 0,
				))
				continue
			}
			if s.ConnectorExecution == nil || !s.ConnectorExecution.HasAdapter(backend.Provider) {
				unsuitable = append(unsuitable, makeCandidate(
					ownership, "", false,
					fmt.Sprintf("No executable connector adapter installed for %q", backend.Provider), "", 0,
				))
				continue
			}

			op, err := endpoints.Resolve(backend.Provider, pipeline.RequiredOperation)
			if err != nil {
				unsuitable = append(unsuitable, makeCandidate(
					ownership, "", false, err.Error(), "", 0,
				))
				continue
			}
			if op.RequestSchema == nil || op.ResponseSchema == nil {
				unsuitable = append(unsuitable, makeCandidate(
					ownership, "", false,
					fmt.Sprintf("Operation %q has no versioned Romy execution contract yet", pipeline.RequiredOperation), "", 0,
				))
				continue
			}

			obs, hasObs := s.ConnectorObservation(backend.ID)
			if hasObs && obs.Connectivity == connectors.ConnectivityUnreachable {
				unsuitable = append(unsuitable, makeCandidate(
					ownership, "", false,
					"Connector was last observed unreachable; run a health check once the service is online",
					obs.Evidence, 0,
				))
				continue
			}

			models := modelsByBackend[backend.ID]
			if len(models) == 0 {
				unsuitable = append(unsuitable, makeCandidate(
					ownership, "", false,
					"No models currently inventoried on this connector", "", 0,
				))
				continue
			}

			for _, modelID := range models {
				if pipeline.Modality == "text" && looksLikeEmbeddingOnlyModel(modelID) {
					unsuitable = append(unsuitable, makeCandidate(
						ownership, modelID, false,
						"Model appears to be embedding-only and unsuitable for text generation",
						"model name classification", 0,
					))
					continue
				}
				if pipeline.Modality == "text" && pipeline.ID != "text.proofread" && looksLikeGrammarOnlyModel(modelID) {
					unsuitable = append(unsuitable, makeCandidate(
						ownership, modelID, false,
						"Grammar/proofreading specialist model (reserved for input cleanup and text.proofread)",
						"model name classification", 0,
					))
					continue
				}

				score, reason, evidence := scoreCandidate(pipeline, backend, ownership, modelID, obs, hasObs)
				suitable = append(suitable, makeCandidate(
					ownership, modelID, true, reason, evidence, score,
				))
			}
		}

		sort.Slice(suitable, func(i, j int) bool {
			if suitable[i].Score != suitable[j].Score {
				return suitable[i].Score > suitable[j].Score
			}
			if suitable[i].BackendID != suitable[j].BackendID {
				return suitable[i].BackendID < suitable[j].BackendID
			}
			return suitable[i].Model < suitable[j].Model
		})

		eval.Candidates = append(eval.Candidates, suitable...)
		eval.Candidates = append(eval.Candidates, unsuitable...)

		if len(suitable) > 0 {
			eval.Available = true
			rec := suitable[0]
			eval.Recommended = &rec
		} else {
			eval.Available = false
			eval.UnavailableReason = buildUnavailableReason(pipeline, len(backends), unsuitable)
		}

		results = append(results, eval)
	}
	return results
}

// ExecutePipeline resolves a suitable connector and model (automatically when
// omitted) and executes the requested pipeline through Core's typed connector
// operations.
func (s *Service) ExecutePipeline(ctx context.Context, req PipelineExecuteRequest) (PipelineExecuteResponse, error) {
	if s == nil {
		return PipelineExecuteResponse{}, errors.New("Romy Core service is not initialized")
	}
	pipelineID := strings.TrimSpace(req.PipelineID)
	if pipelineID == "" {
		return PipelineExecuteResponse{}, errors.New("pipeline_id is required")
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
			return PipelineExecuteResponse{}, autoErr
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
		return PipelineExecuteResponse{}, fmt.Errorf("pipeline %q not found", pipelineID)
	}

	if selectedBackendID == "" && selectedModel == "" {
		if !eval.Available || eval.Recommended == nil {
			return PipelineExecuteResponse{}, fmt.Errorf("pipeline %q is unavailable: %s", pipelineID, eval.UnavailableReason)
		}
		selectedBackendID = eval.Recommended.BackendID
		selectedProvider = eval.Recommended.Provider
		selectedModel = eval.Recommended.Model
		selectionReason = eval.Recommended.Reason
	} else {
		if selectionMode != "coach-auto" {
			selectionMode = "manual"
		}
		// Find matching suitable candidate first.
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
			// Allow explicit backend+model override when the backend supports the
			// required operation (e.g., model not yet in catalogue).
			if selectedBackendID == "" || selectedModel == "" {
				return PipelineExecuteResponse{}, fmt.Errorf("no suitable candidate matches backend=%q model=%q for pipeline %q", selectedBackendID, selectedModel, pipelineID)
			}
			backend, ok := s.GetBackend(selectedBackendID)
			if !ok {
				return PipelineExecuteResponse{}, fmt.Errorf("connector instance %q not found", selectedBackendID)
			}
			if !backend.Enabled {
				return PipelineExecuteResponse{}, fmt.Errorf("connector instance %q is disabled", selectedBackendID)
			}
			if err := requireManagedBackend(s.Config.Snapshot(), selectedBackendID); err != nil {
				return PipelineExecuteResponse{}, err
			}
			if _, err := connectors.BuiltinEndpointRegistry().Resolve(backend.Provider, eval.Pipeline.RequiredOperation); err != nil {
				return PipelineExecuteResponse{}, fmt.Errorf("connector %q cannot execute pipeline %q: %w", selectedBackendID, pipelineID, err)
			}
			selectedProvider = backend.Provider
			selectionReason = "User-specified connector and model"
		}
	}

	switch eval.Pipeline.RequiredOperation {
	case connectors.ChatOperationID:
		messages := make([]connectors.ChatMessage, 0, len(req.Messages)+2)
		systemPrompt := strings.TrimSpace(req.System)
		if systemPrompt == "" && !(pipelineID == "text.proofread" && looksLikeGrammarOnlyModel(selectedModel)) {
			systemPrompt = eval.Pipeline.DefaultSystem
		}
		enrichedSystem, recalled := s.enrichChatSystemPrompt(ctx, req, pipelineID, systemPrompt)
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
		res, err := s.GenerateChat(ctx, selectedBackendID, connectors.ChatRequest{
			Model:       selectedModel,
			Messages:    messages,
			Temperature: req.Temperature,
			TopP:        req.TopP,
			MaxTokens:   req.MaxTokens,
			Stop:        req.Stop,
		})
		if err != nil {
			return PipelineExecuteResponse{}, err
		}
		if eng := s.memoryEngine(); eng != nil && !req.DisableMemory {
			if latest := extractLatestUserText(req); latest != "" {
				eng.RecordTurn(req.SessionID, "user", latest, pipelineID)
			}
			eng.RecordTurn(req.SessionID, "assistant", res.Message.Content, selectedModel)
		}
		msg := res.Message
		return PipelineExecuteResponse{
			PipelineID:      pipelineID,
			OperationID:     connectors.ChatOperationID,
			BackendID:       selectedBackendID,
			Provider:        selectedProvider,
			Model:           selectedModel,
			SelectionMode:   selectionMode,
			SelectionReason: selectionReason + formatRecallSummary(recalled),
			RecalledContext: recalled,
			Output:          res.Message.Content,
			Message:         &msg,
			Done:            res.Done,
			FinishReason:    res.FinishReason,
			Usage:           res.Usage,
		}, nil

	case connectors.GenerateOperationID:
		prompt := strings.TrimSpace(req.Prompt)
		if prompt == "" && len(req.Messages) > 0 {
			prompt = req.Messages[len(req.Messages)-1].Content
		}
		res, err := s.GenerateText(ctx, selectedBackendID, connectors.GenerateRequest{
			Model:       selectedModel,
			Prompt:      prompt,
			Temperature: req.Temperature,
			TopP:        req.TopP,
			MaxTokens:   req.MaxTokens,
			Stop:        req.Stop,
		})
		if err != nil {
			return PipelineExecuteResponse{}, err
		}
		return PipelineExecuteResponse{
			PipelineID:      pipelineID,
			OperationID:     connectors.GenerateOperationID,
			BackendID:       selectedBackendID,
			Provider:        selectedProvider,
			Model:           selectedModel,
			SelectionMode:   selectionMode,
			SelectionReason: selectionReason,
			Output:          res.Text,
			Done:            res.Done,
			FinishReason:    res.FinishReason,
			Usage:           res.Usage,
		}, nil

	case connectors.MediaGenerateOperationID:
		res, err := s.GenerateImage(ctx, selectedBackendID, connectors.ImageGenerateRequest{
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
		})
		if err != nil {
			return PipelineExecuteResponse{}, err
		}
		if !req.DisableMemory {
			s.captureGeneratedMedia(req.SessionID, req.Prompt, req.NegativePrompt, selectedModel, res.Seed, res.Images)
		}
		return PipelineExecuteResponse{
			PipelineID:      pipelineID,
			OperationID:     connectors.MediaGenerateOperationID,
			BackendID:       selectedBackendID,
			Provider:        selectedProvider,
			Model:           selectedModel,
			SelectionMode:   selectionMode,
			SelectionReason: selectionReason,
			Output:          fmt.Sprintf("Generated %d image(s) (seed %d).", len(res.Images), res.Seed),
			Images:          res.Images,
			PromptID:        res.PromptID,
			Seed:            res.Seed,
			Done:            res.Done,
			FinishReason:    "stop",
		}, nil

	default:
		return PipelineExecuteResponse{}, fmt.Errorf("pipeline %q requires operation %q which is not yet executable", pipelineID, eval.Pipeline.RequiredOperation)
	}
}

func collectBackendModels(catalogue modelcatalog.Snapshot) map[string][]string {
	seen := make(map[string]map[string]struct{})
	out := make(map[string][]string)
	for _, entry := range catalogue.Entries {
		for _, artifact := range entry.Artifacts {
			for _, inst := range artifact.Installations {
				if inst.BackendID == "" || inst.ModelID == "" {
					continue
				}
				if seen[inst.BackendID] == nil {
					seen[inst.BackendID] = make(map[string]struct{})
				}
				if _, ok := seen[inst.BackendID][inst.ModelID]; ok {
					continue
				}
				seen[inst.BackendID][inst.ModelID] = struct{}{}
				out[inst.BackendID] = append(out[inst.BackendID], inst.ModelID)
			}
		}
	}
	for id := range out {
		sort.Strings(out[id])
	}
	return out
}

func looksLikeEmbeddingOnlyModel(modelID string) bool {
	lower := strings.ToLower(modelID)
	for _, marker := range []string{"embed", "bge-", "e5-", "gte-", "rerank"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func looksLikeCodeModel(modelID string) bool {
	lower := strings.ToLower(modelID)
	for _, marker := range []string{"coder", "codellama", "starcoder", "codegemma", "devstral", "codestral", "deepseek-r1"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func looksLikeVisionOnlyModel(modelID string) bool {
	lower := strings.ToLower(modelID)
	for _, marker := range []string{"-vision", "llava", "bakllava", "moondream", "minicpm-v", "pixtral", "qwen2-vl", "qwen2.5vl"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func looksLikeGrammarOnlyModel(modelID string) bool {
	lower := strings.ToLower(modelID)
	for _, marker := range []string{"grmr", "coedit", "fauxpaslife/properly", ":properly"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func looksLikeGeneralChatModel(modelID string) bool {
	if looksLikeCodeModel(modelID) || looksLikeEmbeddingOnlyModel(modelID) || looksLikeVisionOnlyModel(modelID) || looksLikeGrammarOnlyModel(modelID) {
		return false
	}
	lower := strings.ToLower(modelID)
	for _, marker := range []string{"qwen", "llama", "mistral", "gemma", "phi", "dolphin", "hermes", "command", "instruct", "chat", "smollm", "tinyllama"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func scoreCandidate(
	pipeline PipelineDefinition,
	backend config.Backend,
	ownership string,
	modelID string,
	obs connectors.InstanceObservation,
	hasObs bool,
) (int, string, string) {
	score := 10
	reasons := []string{fmt.Sprintf("supports %s", pipeline.RequiredOperation)}
	evidence := ""

	if hasObs {
		if capObs, ok := obs.Capabilities[pipeline.RequiredOperation]; ok && capObs.State == connectors.ObservedVerified {
			score += 30
			reasons = append(reasons, "operation verified")
			evidence = capObs.Evidence
		}
		if obs.Connectivity == connectors.ConnectivityReachable {
			score += 20
			reasons = append(reasons, "reachable")
			if evidence == "" {
				evidence = obs.Evidence
			}
		}
	}
	if ownership == "managed" {
		score += 10
	}
	switch strings.ToLower(strings.TrimSpace(backend.ExecutionTarget)) {
	case "cuda", "gpu":
		score += 10
		reasons = append(reasons, strings.ToLower(backend.ExecutionTarget)+" target")
	case "rocm", "vulkan", "igpu":
		score += 5
		reasons = append(reasons, strings.ToLower(backend.ExecutionTarget)+" target")
	}
	if looksLikeVisionOnlyModel(modelID) && pipeline.Modality == "text" {
		score -= 35
		reasons = append(reasons, "vision-specialized model")
	} else if pipeline.ID == "text.proofread" && looksLikeGrammarOnlyModel(modelID) {
		score += 55
		reasons = append(reasons, "dedicated grammar & typo specialist")
	} else if pipeline.PrefersCode && looksLikeCodeModel(modelID) {
		score += 40
		reasons = append(reasons, "code-specialized model")
	} else if !pipeline.PrefersCode && pipeline.Modality == "text" {
		if looksLikeCodeModel(modelID) {
			score -= 10
		} else if looksLikeGeneralChatModel(modelID) {
			score += 15
			reasons = append(reasons, "general chat model")
		}
	}
	return score, strings.Join(reasons, ", "), evidence
}

func buildUnavailableReason(pipeline PipelineDefinition, backendCount int, unsuitable []PipelineCandidate) string {
	if pipeline.PlannedConnector != "" {
		return fmt.Sprintf("Requires %s (%s not yet implemented/verified)", pipeline.RequiredOperation, pipeline.PlannedConnector)
	}
	if backendCount == 0 {
		return "No connectors registered yet; scan local services or register an endpoint"
	}
	// Prefer reasons from managed connectors that actually declare this operation
	// (e.g. ComfyUI stopped/no checkpoints) over unrelated connectors (e.g. Ollama
	// not declaring media.generate).
	for _, cand := range unsuitable {
		if cand.Ownership == "managed" && !strings.Contains(cand.Reason, "is not declared by connector") {
			return cand.Reason
		}
	}
	for _, cand := range unsuitable {
		if !strings.Contains(cand.Reason, "is not declared by connector") && !strings.HasPrefix(cand.Reason, "External service:") {
			return cand.Reason
		}
	}
	return fmt.Sprintf("No managed connector supporting %s is ready yet", pipeline.RequiredOperation)
}
