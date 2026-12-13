package native

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"romy/internal/connectors"
)

const maxStreamLineBytes = 1 << 20

// ExecuteStream streams incremental inference.chat or inference.generate output
// from Ollama's NDJSON endpoints with stream=true.
func (a Ollama) ExecuteStream(
	ctx context.Context,
	instance connectors.Instance,
	operation connectors.Operation,
	input json.RawMessage,
	emit connectors.StreamCallback,
) error {
	if operation.ID != connectors.GenerateOperationID && operation.ID != connectors.ChatOperationID {
		return fmt.Errorf("Ollama streaming adapter does not implement operation %q", operation.ID)
	}
	if len(operation.Bindings) != 1 {
		return fmt.Errorf("Ollama %s requires one resolved endpoint binding", operation.ID)
	}
	binding := operation.Bindings[0]
	if binding.Protocol != "http-json" || binding.Method != http.MethodPost {
		return fmt.Errorf("Ollama %s has an unsupported endpoint binding", operation.ID)
	}

	nativeReq, err := buildStreamingRequestPayload(binding, input)
	if err != nil {
		return fmt.Errorf("Ollama %s stream: %w", operation.ID, err)
	}
	nativeReq, err = injectOllamaRuntimeOptions(nativeReq, instance.CPUOnly)
	if err != nil {
		return fmt.Errorf("Ollama %s stream options: %w", operation.ID, err)
	}

	resp, err := openStreamHTTP(ctx, a.streamClient(), instance.BaseURL, binding, nativeReq)
	if err != nil {
		return fmt.Errorf("Ollama %s stream: %w", operation.ID, err)
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), maxStreamLineBytes)

	var fullText strings.Builder
	var fullThinking strings.Builder
	var lastReason string
	var usage *connectors.GenerateUsage
	emittedDone := false

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}

		if operation.ID == connectors.ChatOperationID {
			var chunk struct {
				Message struct {
					Role     string `json:"role"`
					Content  string `json:"content"`
					Thinking string `json:"thinking"`
				} `json:"message"`
				Done            bool   `json:"done"`
				DoneReason      string `json:"done_reason"`
				PromptEvalCount int64  `json:"prompt_eval_count"`
				EvalCount       int64  `json:"eval_count"`
				Error           string `json:"error"`
			}
			if err := json.Unmarshal(line, &chunk); err != nil {
				return fmt.Errorf("decode Ollama chat stream chunk: %w", err)
			}
			if chunk.Error != "" {
				return fmt.Errorf("Ollama stream error: %s", chunk.Error)
			}
			if chunk.Message.Thinking != "" {
				fullThinking.WriteString(chunk.Message.Thinking)
			}
			if chunk.Message.Content != "" {
				fullText.WriteString(chunk.Message.Content)
				if err := emit(connectors.StreamEvent{
					Event: "delta",
					Delta: chunk.Message.Content,
				}); err != nil {
					return err
				}
			}
			if chunk.DoneReason != "" {
				lastReason = chunk.DoneReason
			}
			if chunk.PromptEvalCount > 0 || chunk.EvalCount > 0 {
				usage = &connectors.GenerateUsage{
					PromptTokens:     chunk.PromptEvalCount,
					CompletionTokens: chunk.EvalCount,
					TotalTokens:      chunk.PromptEvalCount + chunk.EvalCount,
				}
			}
			if chunk.Done {
				if lastReason == "" {
					lastReason = "stop"
				}
				finalContent := fullText.String()
				if strings.TrimSpace(finalContent) == "" && strings.TrimSpace(fullThinking.String()) != "" {
					finalContent = "<think>\n" + strings.TrimSpace(fullThinking.String()) + "\n</think>"
				}
				msg := connectors.ChatMessage{Role: "assistant", Content: finalContent}
				if err := emit(connectors.StreamEvent{
					Event:        "done",
					Text:         msg.Content,
					Message:      &msg,
					Done:         true,
					FinishReason: lastReason,
					Usage:        usage,
				}); err != nil {
					return err
				}
				emittedDone = true
				break
			}
		} else {
			var chunk struct {
				Response        string `json:"response"`
				Done            bool   `json:"done"`
				DoneReason      string `json:"done_reason"`
				PromptEvalCount int64  `json:"prompt_eval_count"`
				EvalCount       int64  `json:"eval_count"`
				Error           string `json:"error"`
			}
			if err := json.Unmarshal(line, &chunk); err != nil {
				return fmt.Errorf("decode Ollama generate stream chunk: %w", err)
			}
			if chunk.Error != "" {
				return fmt.Errorf("Ollama stream error: %s", chunk.Error)
			}
			if chunk.Response != "" {
				fullText.WriteString(chunk.Response)
				if err := emit(connectors.StreamEvent{
					Event: "delta",
					Delta: chunk.Response,
				}); err != nil {
					return err
				}
			}
			if chunk.DoneReason != "" {
				lastReason = chunk.DoneReason
			}
			if chunk.PromptEvalCount > 0 || chunk.EvalCount > 0 {
				usage = &connectors.GenerateUsage{
					PromptTokens:     chunk.PromptEvalCount,
					CompletionTokens: chunk.EvalCount,
					TotalTokens:      chunk.PromptEvalCount + chunk.EvalCount,
				}
			}
			if chunk.Done {
				if lastReason == "" {
					lastReason = "stop"
				}
				if err := emit(connectors.StreamEvent{
					Event:        "done",
					Text:         fullText.String(),
					Done:         true,
					FinishReason: lastReason,
					Usage:        usage,
				}); err != nil {
					return err
				}
				emittedDone = true
				break
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read Ollama stream: %w", err)
	}
	if !emittedDone {
		return errors.New("Ollama stream ended before completion")
	}
	return nil
}

func (a Ollama) streamClient() *http.Client {
	if a.HTTPClient != nil {
		return a.HTTPClient
	}
	return &http.Client{Timeout: 0}
}

// ExecuteStream streams incremental inference.chat or inference.generate output
// from llama.cpp's OpenAI-compatible SSE endpoints with stream=true.
func (a LlamaCPP) ExecuteStream(
	ctx context.Context,
	instance connectors.Instance,
	operation connectors.Operation,
	input json.RawMessage,
	emit connectors.StreamCallback,
) error {
	if operation.ID != connectors.GenerateOperationID && operation.ID != connectors.ChatOperationID {
		return fmt.Errorf("llama.cpp streaming adapter does not implement operation %q", operation.ID)
	}
	if len(operation.Bindings) != 1 {
		return fmt.Errorf("llama.cpp %s requires one resolved endpoint binding", operation.ID)
	}
	binding := operation.Bindings[0]
	if binding.Protocol != "openai-compatible" || binding.Method != http.MethodPost {
		return fmt.Errorf("llama.cpp %s has an unsupported endpoint binding", operation.ID)
	}

	nativeReq, err := buildStreamingRequestPayload(binding, input)
	if err != nil {
		return fmt.Errorf("llama.cpp %s stream: %w", operation.ID, err)
	}

	resp, err := openStreamHTTP(ctx, a.streamClient(), instance.BaseURL, binding, nativeReq)
	if err != nil {
		return fmt.Errorf("llama.cpp %s stream: %w", operation.ID, err)
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), maxStreamLineBytes)

	var fullText strings.Builder
	var lastReason string
	var usage *connectors.GenerateUsage

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}

		var chunk struct {
			Choices []struct {
				Text  string `json:"text"`
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int64 `json:"prompt_tokens"`
				CompletionTokens int64 `json:"completion_tokens"`
				TotalTokens      int64 `json:"total_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return fmt.Errorf("decode llama.cpp SSE chunk: %w", err)
		}
		if chunk.Usage != nil && (chunk.Usage.PromptTokens > 0 || chunk.Usage.CompletionTokens > 0 || chunk.Usage.TotalTokens > 0) {
			total := chunk.Usage.TotalTokens
			if total == 0 {
				total = chunk.Usage.PromptTokens + chunk.Usage.CompletionTokens
			}
			usage = &connectors.GenerateUsage{
				PromptTokens:     chunk.Usage.PromptTokens,
				CompletionTokens: chunk.Usage.CompletionTokens,
				TotalTokens:      total,
			}
		}
		if len(chunk.Choices) > 0 {
			choice := chunk.Choices[0]
			delta := choice.Delta.Content
			if operation.ID == connectors.GenerateOperationID {
				delta = choice.Text
			}
			if delta != "" {
				fullText.WriteString(delta)
				if err := emit(connectors.StreamEvent{
					Event: "delta",
					Delta: delta,
				}); err != nil {
					return err
				}
			}
			if choice.FinishReason != "" {
				lastReason = choice.FinishReason
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read llama.cpp stream: %w", err)
	}
	if lastReason == "" {
		lastReason = "stop"
	}
	doneEvent := connectors.StreamEvent{
		Event:        "done",
		Text:         fullText.String(),
		Done:         true,
		FinishReason: lastReason,
		Usage:        usage,
	}
	if operation.ID == connectors.ChatOperationID {
		msg := connectors.ChatMessage{Role: "assistant", Content: fullText.String()}
		doneEvent.Message = &msg
	}
	return emit(doneEvent)
}

func (a LlamaCPP) streamClient() *http.Client {
	if a.HTTPClient != nil {
		return a.HTTPClient
	}
	return &http.Client{Timeout: 0}
}

func buildStreamingRequestPayload(binding connectors.NativeBinding, input json.RawMessage) ([]byte, error) {
	translated, err := connectors.BuiltinEndpointRegistry().TransformRequest(binding, input)
	if err != nil {
		return nil, fmt.Errorf("translate common request: %w", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(translated, &payload); err != nil {
		return nil, fmt.Errorf("decode translated request: %w", err)
	}
	payload["stream"] = true
	return json.Marshal(payload)
}

func openStreamHTTP(
	ctx context.Context,
	client *http.Client,
	baseURL string,
	binding connectors.NativeBinding,
	body []byte,
) (*http.Response, error) {
	target, err := connectors.ResolveBindingURL(baseURL, binding)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, binding.Method, target, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create native stream request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/x-ndjson, application/json")

	// Copy client without forcing a short overall timeout if caller supplied default.
	streamClient := client
	if streamClient == nil {
		streamClient = &http.Client{Timeout: 0}
	}
	_ = time.Second

	resp, err := streamClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("send native stream request: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
		return nil, fmt.Errorf("native API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return resp, nil
}
