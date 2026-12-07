package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPullUsesRequestContextInsteadOfShortClientTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/pull" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		time.Sleep(35 * time.Millisecond)
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = fmt.Fprintln(w, `{"status":"pulling manifest"}`)
		_, _ = fmt.Fprintln(w, `{"status":"success"}`)
	}))
	defer srv.Close()

	client := New(srv.URL)
	client.HTTPClient = &http.Client{Timeout: time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	var statuses []string
	err := client.Pull(ctx, "test-model:latest", func(ev PullEvent) {
		statuses = append(statuses, ev.Status)
	})
	if err != nil {
		t.Fatalf("Pull should use the request context, not the short shared client timeout: %v", err)
	}
	if len(statuses) != 2 || statuses[1] != "success" {
		t.Fatalf("unexpected streamed statuses: %#v", statuses)
	}
}

func TestPullReturnsProviderError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = fmt.Fprintln(w, `{"status":"error","error":"model not found"}`)
	}))
	defer srv.Close()

	err := New(srv.URL).Pull(context.Background(), "missing-model", nil)
	if err == nil || !strings.Contains(err.Error(), "model not found") {
		t.Fatalf("expected provider error, got %v", err)
	}
}

func TestPullRequiresSuccessEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = fmt.Fprintln(w, `{"status":"pulling manifest"}`)
	}))
	defer srv.Close()

	err := New(srv.URL).Pull(context.Background(), "partial-model", nil)
	if err == nil || !strings.Contains(err.Error(), "before reporting success") {
		t.Fatalf("expected incomplete-stream error, got %v", err)
	}
}

func TestValidateModelName(t *testing.T) {
	valid := []string{"llama3.2", "someorg/model:latest", "qwen3:8b-instruct"}
	for _, name := range valid {
		if err := ValidateModelName(name); err != nil {
			t.Errorf("expected %q to be valid: %v", name, err)
		}
	}
	invalid := []string{"", "model name", "../escape", "model\\name", "model?x=1"}
	for _, name := range invalid {
		if err := ValidateModelName(name); err == nil {
			t.Errorf("expected %q to be invalid", name)
		}
	}
}

func TestNormalizeModelNameAddsDefaultLatestTag(t *testing.T) {
	cases := map[string]string{
		"dolphin-mixtral":          "dolphin-mixtral:latest",
		"namespace/model":          "namespace/model:latest",
		"dolphin-mixtral:latest":   "dolphin-mixtral:latest",
		"namespace/model:q4_k_m":           "namespace/model:q4_k_m",
		"registry.example.com:5000/ns/model": "registry.example.com:5000/ns/model:latest",
	}
	for input, expected := range cases {
		if got := NormalizeModelName(input); got != expected {
			t.Errorf("NormalizeModelName(%q) = %q, want %q", input, got, expected)
		}
	}
}

func TestGenerateJSONUsesConstrainedNonStreamingRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/generate" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Model   string         `json:"model"`
			Prompt  string         `json:"prompt"`
			Stream  bool           `json:"stream"`
			Format  map[string]any `json:"format"`
			Options map[string]any `json:"options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Model != "qwen2.5:0.5b" || body.Format["type"] != "object" || body.Stream || body.Prompt == "" {
			t.Fatalf("unexpected router request: %#v", body)
		}
		if body.Options["temperature"] != float64(0) {
			t.Fatalf("expected deterministic temperature, got %#v", body.Options)
		}
		if body.Options["num_predict"] != float64(512) {
			t.Fatalf("expected bounded structured response, got num_predict=%#v", body.Options["num_predict"])
		}
		properties, ok := body.Format["properties"].(map[string]any)
		if !ok || properties["steps"] == nil || properties["confidence"] == nil {
			t.Fatalf("routing schema omitted required output fields: %#v", body.Format)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"response": `{"intent":"test","steps":[]}`})
	}))
	defer server.Close()

	got, err := New(server.URL).GenerateJSON(context.Background(), "qwen2.5:0.5b", "route this task")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"intent":"test"`) {
		t.Fatalf("unexpected generated response: %s", got)
	}
}

func TestGenerateJSONFallsBackWhenServerRejectsSchemaFormat(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct {
			Format any `json:"format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if calls == 1 {
			if _, ok := body.Format.(map[string]any); !ok {
				t.Fatalf("first request should use JSON Schema, got %#v", body.Format)
			}
			http.Error(w, "json: cannot unmarshal object into Go struct field .format of type string", http.StatusBadRequest)
			return
		}
		if body.Format != "json" {
			t.Fatalf("fallback request should use JSON mode, got %#v", body.Format)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"response": `{"intent":"proofread","summary":"ok","steps":[],"missing_integrations":[],"clarification":"","confidence":0.8}`})
	}))
	defer server.Close()

	response, err := New(server.URL).GenerateJSON(context.Background(), "qwen2.5:0.5b", "route this task")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("expected schema attempt and JSON-mode compatibility retry, got %d calls", calls)
	}
	if !strings.Contains(response, `"intent":"proofread"`) {
		t.Fatalf("unexpected fallback response: %s", response)
	}
}
