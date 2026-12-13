package connectors

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type payloadTransform func(json.RawMessage) (json.RawMessage, error)

const (
	transformRomyToOllamaGenerate      = "romy-generation-to-ollama-generate"
	transformOllamaToRomyGenerate      = "ollama-generate-to-romy-generation"
	transformRomyToOpenAICompletion    = "romy-generation-to-openai-completion"
	transformOpenAIToRomyCompletion    = "openai-completion-to-romy-generation"
	transformRomyToOllamaChat          = "romy-chat-to-ollama-chat"
	transformOllamaToRomyChat          = "ollama-chat-to-romy-chat"
	transformRomyToOpenAIChat          = "romy-chat-to-openai-chat-completion"
	transformOpenAIToRomyChat          = "openai-chat-completion-to-romy-chat"
	transformServedModelsToResourcesID = "served-model-list-to-romy-resources"
	TransformVersionAsConnectivity     = "version-response-as-connectivity"
)

func (r *EndpointRegistry) TransformRequest(
	binding NativeBinding,
	payload json.RawMessage,
) (json.RawMessage, error) {
	if r == nil {
		return nil, errors.New("endpoint registry is not initialized")
	}
	return applyPayloadTransform(
		r.requestTransforms, binding.RequestTransform, payload,
	)
}

func (r *EndpointRegistry) TransformResponse(
	binding NativeBinding,
	payload json.RawMessage,
) (json.RawMessage, error) {
	if r == nil {
		return nil, errors.New("endpoint registry is not initialized")
	}
	return applyPayloadTransform(
		r.responseTransforms, binding.ResponseTransform, payload,
	)
}

func applyPayloadTransform(
	transforms map[string]payloadTransform,
	name string,
	payload json.RawMessage,
) (json.RawMessage, error) {
	if len(payload) == 0 || !json.Valid(payload) {
		return nil, errors.New("transformation payload must be valid JSON")
	}
	if name == "" {
		return append(json.RawMessage(nil), payload...), nil
	}
	transform, ok := transforms[name]
	if !ok {
		return nil, fmt.Errorf("no registered payload transform %q", name)
	}
	return transform(payload)
}

func builtinRequestTransforms() map[string]payloadTransform {
	return map[string]payloadTransform{
		transformRomyToOllamaGenerate:   transformGenerateToOllama,
		transformRomyToOpenAICompletion: transformGenerateToOpenAI,
		transformRomyToOllamaChat:       transformChatToOllama,
		transformRomyToOpenAIChat:       transformChatToOpenAI,
	}
}

func builtinResponseTransforms() map[string]payloadTransform {
	return map[string]payloadTransform{
		transformOllamaToRomyGenerate:      transformOllamaToGenerate,
		transformOpenAIToRomyCompletion:    transformOpenAIToGenerate,
		transformOllamaToRomyChat:          transformOllamaToChat,
		transformOpenAIToRomyChat:          transformOpenAIToChat,
		transformServedModelsToResourcesID: transformServedModelsToResources,
		TransformVersionAsConnectivity:     transformVersionResponseAsConnectivity,
	}
}

func decodeGenerateRequest(payload json.RawMessage) (GenerateRequest, error) {
	var request GenerateRequest
	if err := json.Unmarshal(payload, &request); err != nil {
		return GenerateRequest{}, fmt.Errorf("decode Romy generation request: %w", err)
	}
	if err := request.Validate(); err != nil {
		return GenerateRequest{}, err
	}
	return request, nil
}

func transformGenerateToOllama(payload json.RawMessage) (json.RawMessage, error) {
	common, err := decodeGenerateRequest(payload)
	if err != nil {
		return nil, err
	}

	options := make(map[string]any)
	if common.Temperature != nil {
		options["temperature"] = *common.Temperature
	}
	if common.TopP != nil {
		options["top_p"] = *common.TopP
	}
	if common.MaxTokens != nil {
		options["num_predict"] = *common.MaxTokens
	}
	if len(common.Stop) > 0 {
		options["stop"] = common.Stop
	}

	native := map[string]any{
		"model":  common.Model,
		"prompt": common.Prompt,
		"stream": false,
	}
	if len(options) > 0 {
		native["options"] = options
	}
	if strings.TrimSpace(common.KeepAlive) != "" {
		native["keep_alive"] = strings.TrimSpace(common.KeepAlive)
	}
	return json.Marshal(native)
}

func transformGenerateToOpenAI(payload json.RawMessage) (json.RawMessage, error) {
	common, err := decodeGenerateRequest(payload)
	if err != nil {
		return nil, err
	}

	native := map[string]any{
		"model":  common.Model,
		"prompt": common.Prompt,
		"stream": false,
	}
	if common.Temperature != nil {
		native["temperature"] = *common.Temperature
	}
	if common.TopP != nil {
		native["top_p"] = *common.TopP
	}
	if common.MaxTokens != nil {
		native["max_tokens"] = *common.MaxTokens
	}
	if len(common.Stop) > 0 {
		native["stop"] = common.Stop
	}
	return json.Marshal(native)
}

func decodeChatRequest(payload json.RawMessage) (ChatRequest, error) {
	var request ChatRequest
	if err := json.Unmarshal(payload, &request); err != nil {
		return ChatRequest{}, fmt.Errorf("decode Romy chat request: %w", err)
	}
	if err := request.Validate(); err != nil {
		return ChatRequest{}, err
	}
	return request, nil
}

func transformChatToOllama(payload json.RawMessage) (json.RawMessage, error) {
	common, err := decodeChatRequest(payload)
	if err != nil {
		return nil, err
	}
	native := map[string]any{
		"model":    common.Model,
		"messages": common.Messages,
		"stream":   false,
	}
	options := make(map[string]any)
	if common.Temperature != nil {
		options["temperature"] = *common.Temperature
	}
	if common.TopP != nil {
		options["top_p"] = *common.TopP
	}
	if common.MaxTokens != nil {
		options["num_predict"] = *common.MaxTokens
	}
	if len(common.Stop) > 0 {
		options["stop"] = common.Stop
	}
	if len(options) > 0 {
		native["options"] = options
	}
	if strings.TrimSpace(common.KeepAlive) != "" {
		native["keep_alive"] = strings.TrimSpace(common.KeepAlive)
	}
	if common.Think != nil {
		native["think"] = *common.Think
	}
	return json.Marshal(native)
}

func transformChatToOpenAI(payload json.RawMessage) (json.RawMessage, error) {
	common, err := decodeChatRequest(payload)
	if err != nil {
		return nil, err
	}
	native := map[string]any{
		"model":    common.Model,
		"messages": common.Messages,
		"stream":   false,
	}
	if common.Temperature != nil {
		native["temperature"] = *common.Temperature
	}
	if common.TopP != nil {
		native["top_p"] = *common.TopP
	}
	if common.MaxTokens != nil {
		native["max_tokens"] = *common.MaxTokens
	}
	if len(common.Stop) > 0 {
		native["stop"] = common.Stop
	}
	return json.Marshal(native)
}

func transformOllamaToGenerate(payload json.RawMessage) (json.RawMessage, error) {
	var native struct {
		Response        string `json:"response"`
		Done            bool   `json:"done"`
		DoneReason      string `json:"done_reason"`
		PromptEvalCount int64  `json:"prompt_eval_count"`
		EvalCount       int64  `json:"eval_count"`
	}
	if err := json.Unmarshal(payload, &native); err != nil {
		return nil, fmt.Errorf("decode Ollama generation response: %w", err)
	}

	reason := native.DoneReason
	if reason == "" && native.Done {
		reason = "stop"
	}

	var usage *GenerateUsage
	if native.PromptEvalCount > 0 || native.EvalCount > 0 {
		usage = &GenerateUsage{
			PromptTokens:     native.PromptEvalCount,
			CompletionTokens: native.EvalCount,
			TotalTokens:      native.PromptEvalCount + native.EvalCount,
		}
	}

	return json.Marshal(GenerateResponse{
		Text:         native.Response,
		Done:         native.Done,
		FinishReason: reason,
		Usage:        usage,
	})
}

func transformOpenAIToGenerate(payload json.RawMessage) (json.RawMessage, error) {
	var native struct {
		Choices []struct {
			Text         string `json:"text"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(payload, &native); err != nil {
		return nil, fmt.Errorf("decode OpenAI completion response: %w", err)
	}
	if len(native.Choices) == 0 {
		return nil, errors.New("OpenAI completion response contains no choices")
	}

	var usage *GenerateUsage
	if native.Usage.PromptTokens > 0 ||
		native.Usage.CompletionTokens > 0 ||
		native.Usage.TotalTokens > 0 {
		total := native.Usage.TotalTokens
		if total == 0 {
			total = native.Usage.PromptTokens + native.Usage.CompletionTokens
		}
		usage = &GenerateUsage{
			PromptTokens:     native.Usage.PromptTokens,
			CompletionTokens: native.Usage.CompletionTokens,
			TotalTokens:      total,
		}
	}

	choice := native.Choices[0]
	return json.Marshal(GenerateResponse{
		Text:         choice.Text,
		Done:         true,
		FinishReason: choice.FinishReason,
		Usage:        usage,
	})
}

func transformOllamaToChat(payload json.RawMessage) (json.RawMessage, error) {
	var native struct {
		Message struct {
			Role     string `json:"role"`
			Content  string `json:"content"`
			Thinking string `json:"thinking"`
		} `json:"message"`
		Done            bool   `json:"done"`
		DoneReason      string `json:"done_reason"`
		PromptEvalCount int64  `json:"prompt_eval_count"`
		EvalCount       int64  `json:"eval_count"`
	}
	if err := json.Unmarshal(payload, &native); err != nil {
		return nil, fmt.Errorf("decode Ollama chat response: %w", err)
	}
	if native.Message.Role == "" {
		return nil, errors.New("Ollama chat response has no assistant message")
	}
	content := native.Message.Content
	if strings.TrimSpace(content) == "" && strings.TrimSpace(native.Message.Thinking) != "" {
		// Reasoning models (Qwen3, DeepSeek-R1, DeepCoder, Gemma4) emit tokens in
		// message.thinking; never fail with HTTP 502 when thinking populated instead of content.
		content = "<think>\n" + strings.TrimSpace(native.Message.Thinking) + "\n</think>"
	}
	reason := native.DoneReason
	if reason == "" && native.Done {
		reason = "stop"
	}
	var usage *GenerateUsage
	if native.PromptEvalCount > 0 || native.EvalCount > 0 {
		usage = &GenerateUsage{
			PromptTokens:     native.PromptEvalCount,
			CompletionTokens: native.EvalCount,
			TotalTokens:      native.PromptEvalCount + native.EvalCount,
		}
	}
	return json.Marshal(ChatResponse{
		Message: ChatMessage{Role: native.Message.Role, Content: content},
		Done:    native.Done, FinishReason: reason, Usage: usage,
	})
}

func transformOpenAIToChat(payload json.RawMessage) (json.RawMessage, error) {
	var native struct {
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(payload, &native); err != nil {
		return nil, fmt.Errorf("decode OpenAI chat completion response: %w", err)
	}
	if len(native.Choices) == 0 {
		return nil, errors.New("OpenAI chat completion response contains no choices")
	}
	choice := native.Choices[0]
	var usage *GenerateUsage
	if native.Usage.PromptTokens > 0 || native.Usage.CompletionTokens > 0 || native.Usage.TotalTokens > 0 {
		total := native.Usage.TotalTokens
		if total == 0 {
			total = native.Usage.PromptTokens + native.Usage.CompletionTokens
		}
		usage = &GenerateUsage{
			PromptTokens:     native.Usage.PromptTokens,
			CompletionTokens: native.Usage.CompletionTokens,
			TotalTokens:      total,
		}
	}
	return json.Marshal(ChatResponse{
		Message: ChatMessage{Role: choice.Message.Role, Content: choice.Message.Content},
		Done:    true, FinishReason: choice.FinishReason, Usage: usage,
	})
}

func transformServedModelsToResources(payload json.RawMessage) (json.RawMessage, error) {
	var native struct {
		Data []struct {
			ID   string `json:"id"`
			Meta *struct {
				Size    int64 `json:"size"`
				NParams int64 `json:"n_params"`
			} `json:"meta"`
		} `json:"data"`
	}

	if err := json.Unmarshal(payload, &native); err != nil {
		return nil, fmt.Errorf("decode served model list: %w", err)
	}
	if native.Data == nil {
		return nil, errors.New("served model list response has no data array")
	}

	resources := make([]ModelResource, 0, len(native.Data))
	for _, model := range native.Data {
		id := strings.TrimSpace(model.ID)
		if id == "" {
			continue
		}

		resource := ModelResource{ID: id, Name: id}
		if model.Meta != nil {
			resource.SizeBytes = model.Meta.Size
			resource.ParameterCount = model.Meta.NParams
		}
		resources = append(resources, resource)
	}

	return json.Marshal(resources)
}

func transformVersionResponseAsConnectivity(payload json.RawMessage) (json.RawMessage, error) {
	var native struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(payload, &native); err != nil {
		return nil, fmt.Errorf("decode version response: %w", err)
	}
	version := strings.TrimSpace(native.Version)
	if version == "" {
		return nil, errors.New("version response did not include a version string")
	}
	return json.Marshal(HealthCheckResult{
		Connectivity: ConnectivityReachable,
		Readiness:    ReadinessNotReported,
		Version:      version,
		Detail:       "API responded; /api/version is not a dedicated readiness endpoint",
	})
}
