package native

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"romy/internal/connectors"
)

func resolveBuiltinOperation(t *testing.T, connectorID, operationID string) connectors.Operation {
	t.Helper()
	registry, err := connectors.NewEndpointRegistry(connectors.BuiltinRegistry())
	if err != nil {
		t.Fatal(err)
	}
	operation, err := registry.Resolve(connectorID, operationID)
	if err != nil {
		t.Fatal(err)
	}
	return operation
}

func TestOllamaGenerateTranslatesCommonRequestAndResponse(t *testing.T) {
	temperature, topP, maxTokens := 0.25, 0.8, 128
	var gotMu sync.Mutex
	var got struct {
		Model   string `json:"model"`
		Prompt  string `json:"prompt"`
		Stream  bool   `json:"stream"`
		Options struct {
			Temperature float64  `json:"temperature"`
			TopP        float64  `json:"top_p"`
			NumPredict  int      `json:"num_predict"`
			Stop        []string `json:"stop"`
		} `json:"options"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/generate" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		gotMu.Lock()
		err := json.NewDecoder(r.Body).Decode(&got)
		gotMu.Unlock()
		if err != nil {
			t.Errorf("decode native request: %v", err)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"response": "hello from Ollama", "done": true, "done_reason": "stop",
			"prompt_eval_count": 11, "eval_count": 7,
		})
	}))
	defer server.Close()

	input, err := json.Marshal(connectors.GenerateRequest{
		Model: "qwen2.5:0.5b", Prompt: "say hello",
		Temperature: &temperature, TopP: &topP, MaxTokens: &maxTokens,
		Stop: []string{"END"},
	})
	if err != nil {
		t.Fatal(err)
	}
	output, err := (Ollama{}).Execute(context.Background(),
		connectors.Instance{ID: "ollama-test", TypeID: "ollama", BaseURL: server.URL},
		resolveBuiltinOperation(t, "ollama", "inference.generate"), input)
	if err != nil {
		t.Fatal(err)
	}
	var response connectors.GenerateResponse
	if err := json.Unmarshal(output, &response); err != nil {
		t.Fatal(err)
	}
	gotMu.Lock()
	ollamaRequest := got
	gotMu.Unlock()
	if ollamaRequest.Model != "qwen2.5:0.5b" || ollamaRequest.Prompt != "say hello" || ollamaRequest.Stream {
		t.Fatalf("unexpected Ollama request core fields: %#v", got)
	}
	if ollamaRequest.Options.Temperature != temperature || ollamaRequest.Options.TopP != topP || ollamaRequest.Options.NumPredict != maxTokens || !reflect.DeepEqual(ollamaRequest.Options.Stop, []string{"END"}) {
		t.Fatalf("unexpected Ollama options: %#v", ollamaRequest.Options)
	}
	if response.Text != "hello from Ollama" || !response.Done || response.FinishReason != "stop" ||
		response.Usage == nil || response.Usage.PromptTokens != 11 || response.Usage.CompletionTokens != 7 || response.Usage.TotalTokens != 18 {
		t.Fatalf("unexpected normalized Ollama response: %#v", response)
	}
}

func TestLlamaCPPGenerateTranslatesCommonRequestAndResponse(t *testing.T) {
	temperature, topP, maxTokens := 0.4, 0.9, 64
	var gotMu sync.Mutex
	var got struct {
		Model       string   `json:"model"`
		Prompt      string   `json:"prompt"`
		Stream      bool     `json:"stream"`
		Temperature float64  `json:"temperature"`
		TopP        float64  `json:"top_p"`
		MaxTokens   int      `json:"max_tokens"`
		Stop        []string `json:"stop"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/completions" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		gotMu.Lock()
		err := json.NewDecoder(r.Body).Decode(&got)
		gotMu.Unlock()
		if err != nil {
			t.Errorf("decode native request: %v", err)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"text": "hello from llama.cpp", "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 13, "completion_tokens": 9, "total_tokens": 22},
		})
	}))
	defer server.Close()

	input, err := json.Marshal(connectors.GenerateRequest{
		Model: "served-model", Prompt: "say hello",
		Temperature: &temperature, TopP: &topP, MaxTokens: &maxTokens,
		Stop: []string{"END"},
	})
	if err != nil {
		t.Fatal(err)
	}
	output, err := (LlamaCPP{}).Execute(context.Background(),
		connectors.Instance{ID: "llama-local", TypeID: "llama.cpp", BaseURL: server.URL},
		resolveBuiltinOperation(t, "llama.cpp", "inference.generate"), input)
	if err != nil {
		t.Fatal(err)
	}
	var response connectors.GenerateResponse
	if err := json.Unmarshal(output, &response); err != nil {
		t.Fatal(err)
	}
	gotMu.Lock()
	llamaRequest := got
	gotMu.Unlock()
	if llamaRequest.Model != "served-model" || llamaRequest.Prompt != "say hello" || llamaRequest.Stream {
		t.Fatalf("unexpected llama.cpp request core fields: %#v", got)
	}
	if llamaRequest.Temperature != temperature || llamaRequest.TopP != topP || llamaRequest.MaxTokens != maxTokens || !reflect.DeepEqual(llamaRequest.Stop, []string{"END"}) {
		t.Fatalf("unexpected llama.cpp options: %#v", llamaRequest)
	}
	if response.Text != "hello from llama.cpp" || !response.Done || response.FinishReason != "stop" ||
		response.Usage == nil || response.Usage.PromptTokens != 13 || response.Usage.CompletionTokens != 9 || response.Usage.TotalTokens != 22 {
		t.Fatalf("unexpected normalized llama.cpp response: %#v", response)
	}
}

func TestLlamaCPPRejectsCompletionWithoutChoices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{}})
	}))
	defer server.Close()
	input := json.RawMessage(`{"model":"served-model","prompt":"say hello"}`)
	_, err := (LlamaCPP{}).Execute(context.Background(),
		connectors.Instance{ID: "llama-local", TypeID: "llama.cpp", BaseURL: server.URL},
		resolveBuiltinOperation(t, "llama.cpp", "inference.generate"), input)
	if err == nil {
		t.Fatal("expected an empty choices response to fail")
	}
}

func TestLlamaCPPListsServedModelAndAvailableMetadata(t *testing.T) {
	var calledPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		calledPath = r.URL.Path
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []any{map[string]any{
				"id":       "../models/Meta-Llama-3.1-8B-Instruct-Q4_K_M.gguf",
				"object":   "model",
				"owned_by": "llamacpp",
				"meta":     map[string]any{"size": 4912898304, "n_params": 8030261312},
			}},
		})
	}))
	defer server.Close()

	resources, err := (LlamaCPP{}).ListModelResources(context.Background(),
		connectors.Instance{ID: "llama-local", TypeID: "llama.cpp", BaseURL: server.URL}, resolveBuiltinOperation(t, "llama.cpp", "resource.models.list"))
	if err != nil {
		t.Fatal(err)
	}
	if calledPath != "/v1/models" {
		t.Fatalf("requested endpoint = %q, want /v1/models", calledPath)
	}
	if len(resources) != 1 {
		t.Fatalf("got %d resources, want 1: %#v", len(resources), resources)
	}
	resource := resources[0]
	if resource.ID != "../models/Meta-Llama-3.1-8B-Instruct-Q4_K_M.gguf" ||
		resource.Name != resource.ID || resource.SizeBytes != 4912898304 ||
		resource.ParameterCount != 8030261312 {
		t.Fatalf("unexpected served model resource: %#v", resource)
	}
}

func TestLlamaCPPInventoryAllowsNullMetadataWhileModelLoads(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data":   []any{map[string]any{"id": "my-served-alias", "meta": nil}},
		})
	}))
	defer server.Close()

	resources, err := (LlamaCPP{}).ListModelResources(context.Background(),
		connectors.Instance{ID: "llama-local", TypeID: "llama.cpp", BaseURL: server.URL}, resolveBuiltinOperation(t, "llama.cpp", "resource.models.list"))
	if err != nil {
		t.Fatal(err)
	}
	if len(resources) != 1 || resources[0].ID != "my-served-alias" ||
		resources[0].SizeBytes != 0 || resources[0].ParameterCount != 0 {
		t.Fatalf("unexpected inventory for model with unavailable metadata: %#v", resources)
	}
}

func TestLlamaCPPInventoryRejectsMissingDataArray(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list"}`))
	}))
	defer server.Close()
	_, err := (LlamaCPP{}).ListModelResources(context.Background(),
		connectors.Instance{ID: "llama-local", TypeID: "llama.cpp", BaseURL: server.URL}, resolveBuiltinOperation(t, "llama.cpp", "resource.models.list"))
	if err == nil {
		t.Fatal("expected missing data array to fail")
	}
}
