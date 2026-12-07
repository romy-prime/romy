// Package native contains native API adapters for built-in connector types.
package native

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"romy/internal/connectors"
)

const maxResponseBytes = 4 << 20
const maxErrorBytes = 64 << 10

type Ollama struct {
	HTTPClient *http.Client
}

func (Ollama) TypeID() string { return "ollama" }

func (a Ollama) Execute(ctx context.Context, instance connectors.Instance, operation connectors.Operation, input json.RawMessage) (json.RawMessage, error) {
	if operation.ID != "inference.generate" {
		return nil, fmt.Errorf("Ollama adapter does not implement operation %q", operation.ID)
	}
	var common connectors.GenerateRequest
	if err := json.Unmarshal(input, &common); err != nil {
		return nil, fmt.Errorf("decode Romy generation request: %w", err)
	}
	if err := common.Validate(); err != nil {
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
	nativeRequest := map[string]any{
		"model":  common.Model,
		"prompt": common.Prompt,
		"stream": false,
	}
	if len(options) > 0 {
		nativeRequest["options"] = options
	}
	var nativeResponse struct {
		Response          string `json:"response"`
		Done              bool   `json:"done"`
		DoneReason        string `json:"done_reason"`
		PromptEvalCount   int64  `json:"prompt_eval_count"`
		EvalCount         int64  `json:"eval_count"`
	}
	if err := postJSON(ctx, a.client(), instance.BaseURL, "/api/generate", nativeRequest, &nativeResponse); err != nil {
		return nil, fmt.Errorf("Ollama inference.generate: %w", err)
	}
	finishReason := nativeResponse.DoneReason
	if finishReason == "" && nativeResponse.Done {
		finishReason = "stop"
	}
	var usage *connectors.GenerateUsage
	if nativeResponse.PromptEvalCount > 0 || nativeResponse.EvalCount > 0 {
		usage = &connectors.GenerateUsage{
			PromptTokens:     nativeResponse.PromptEvalCount,
			CompletionTokens: nativeResponse.EvalCount,
			TotalTokens:      nativeResponse.PromptEvalCount + nativeResponse.EvalCount,
		}
	}
	return json.Marshal(connectors.GenerateResponse{
		Text:         nativeResponse.Response,
		Done:         nativeResponse.Done,
		FinishReason: finishReason,
		Usage:        usage,
	})
}

func (a Ollama) client() *http.Client { return clientOrDefault(a.HTTPClient) }

type LlamaCPP struct {
	HTTPClient *http.Client
}

func (LlamaCPP) TypeID() string { return "llama.cpp" }

func (a LlamaCPP) Execute(ctx context.Context, instance connectors.Instance, operation connectors.Operation, input json.RawMessage) (json.RawMessage, error) {
	if operation.ID != "inference.generate" {
		return nil, fmt.Errorf("llama.cpp adapter does not implement operation %q", operation.ID)
	}
	var common connectors.GenerateRequest
	if err := json.Unmarshal(input, &common); err != nil {
		return nil, fmt.Errorf("decode Romy generation request: %w", err)
	}
	if err := common.Validate(); err != nil {
		return nil, err
	}
	nativeRequest := map[string]any{
		"model":  common.Model,
		"prompt": common.Prompt,
		"stream": false,
	}
	if common.Temperature != nil {
		nativeRequest["temperature"] = *common.Temperature
	}
	if common.TopP != nil {
		nativeRequest["top_p"] = *common.TopP
	}
	if common.MaxTokens != nil {
		nativeRequest["max_tokens"] = *common.MaxTokens
	}
	if len(common.Stop) > 0 {
		nativeRequest["stop"] = common.Stop
	}
	var nativeResponse struct {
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
	if err := postJSON(ctx, a.client(), instance.BaseURL, "/v1/completions", nativeRequest, &nativeResponse); err != nil {
		return nil, fmt.Errorf("llama.cpp inference.generate: %w", err)
	}
	if len(nativeResponse.Choices) == 0 {
		return nil, errors.New("llama.cpp completion response contains no choices")
	}
	choice := nativeResponse.Choices[0]
	var usage *connectors.GenerateUsage
	if nativeResponse.Usage.PromptTokens > 0 || nativeResponse.Usage.CompletionTokens > 0 || nativeResponse.Usage.TotalTokens > 0 {
		totalTokens := nativeResponse.Usage.TotalTokens
		if totalTokens == 0 {
			totalTokens = nativeResponse.Usage.PromptTokens + nativeResponse.Usage.CompletionTokens
		}
		usage = &connectors.GenerateUsage{
			PromptTokens:     nativeResponse.Usage.PromptTokens,
			CompletionTokens: nativeResponse.Usage.CompletionTokens,
			TotalTokens:      totalTokens,
		}
	}
	return json.Marshal(connectors.GenerateResponse{
		Text:         choice.Text,
		Done:         true,
		FinishReason: choice.FinishReason,
		Usage:        usage,
	})
}

// ListModelResources reads the model or models served by this llama.cpp
// endpoint. Standard llama-server /v1/models reports the served model, not a
// filesystem-wide inventory; metadata may be absent while the model loads.
func (a LlamaCPP) ListModelResources(ctx context.Context, instance connectors.Instance) ([]connectors.ModelResource, error) {
	var response struct {
		Object string `json:"object"`
		Data   []struct {
			ID   string `json:"id"`
			Meta *struct {
				Size   int64 `json:"size"`
				NParams int64 `json:"n_params"`
			} `json:"meta"`
		} `json:"data"`
	}
	if err := getJSON(ctx, a.client(), instance.BaseURL, "/v1/models", &response); err != nil {
		return nil, fmt.Errorf("llama.cpp model inventory: %w", err)
	}
	if response.Data == nil {
		return nil, errors.New("llama.cpp model inventory response has no data array")
	}
	resources := make([]connectors.ModelResource, 0, len(response.Data))
	for _, model := range response.Data {
		id := strings.TrimSpace(model.ID)
		if id == "" {
			continue
		}
		resource := connectors.ModelResource{ID: id, Name: id}
		if model.Meta != nil {
			resource.SizeBytes = model.Meta.Size
			resource.ParameterCount = model.Meta.NParams
		}
		resources = append(resources, resource)
	}
	return resources, nil
}

func (a LlamaCPP) client() *http.Client { return clientOrDefault(a.HTTPClient) }

// Builtins returns the first executable adapters. The initial operation set
// includes typed text generation and llama.cpp's read-only served-model inventory.
func Builtins() []connectors.Adapter {
	return []connectors.Adapter{Ollama{}, LlamaCPP{}}
}

func clientOrDefault(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

func getJSON(ctx context.Context, client *http.Client, baseURL, endpoint string, output any) error {
	target, err := endpointURL(baseURL, endpoint)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("create native request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("send native request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBytes))
		return fmt.Errorf("native API returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes))
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("decode native response: %w", err)
	}
	return nil
}

func postJSON(ctx context.Context, client *http.Client, baseURL, endpoint string, input any, output any) error {
	target, err := endpointURL(baseURL, endpoint)
	if err != nil {
		return err
	}
	body, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("encode native request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create native request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("send native request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBytes))
		return fmt.Errorf("native API returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes))
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("decode native response: %w", err)
	}
	return nil
}

func endpointURL(baseURL, endpoint string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("connector base URL must be an absolute HTTP or HTTPS URL")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("connector base URL cannot contain credentials, a query or a fragment")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + endpoint
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}
