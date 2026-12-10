package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestConnectorsReadCommandsUseCoreREST(t *testing.T) {
	requests := []string{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected method: %s", r.Method)
		}
		requests = append(requests, r.URL.Path)

		switch r.URL.Path {
		case "/api/v1/connector-types":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"connector_types": []any{
					map[string]any{"id": "ollama"},
				},
			})
		case "/api/v1/connectors":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"connectors": []any{
					map[string]any{
						"id": "ollama-local", "type_id": "ollama",
						"name": "Local Ollama", "enabled": true,
						"ownership": "managed", "connectivity": "unknown",
					},
				},
			})
		case "/api/v1/connectors/ollama-local":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "ollama-local", "type_id": "ollama",
			})
		case "/api/v1/connectors/ollama-local/capabilities":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":           true,
				"connector_id": "ollama-local",
				"capabilities": []any{
					map[string]any{
						"operation_id": "inference.generate",
						"declared":     "supported",
						"observed":     "unknown",
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := newAPIClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	commands := [][]string{
		{"types"},
		{"list"},
		{"show", "ollama-local"},
		{"capabilities", "ollama-local"},
	}

	for _, args := range commands {
		if err := connectorsCommand(client, args, true); err != nil {
			t.Errorf("connectors %v: %v", args, err)
		}
	}

	expected := []string{
		"/api/v1/connector-types",
		"/api/v1/connectors",
		"/api/v1/connectors/ollama-local",
		"/api/v1/connectors/ollama-local/capabilities",
	}
	if len(requests) != len(expected) {
		t.Fatalf("got requests %v, want %v", requests, expected)
	}
	for i := range expected {
		if requests[i] != expected[i] {
			t.Errorf("request %d = %q, want %q", i, requests[i], expected[i])
		}
	}
}

func TestConnectorsGenerateUsesCommonRESTContract(t *testing.T) {
	called := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true

		if r.Method != http.MethodPost ||
			r.URL.Path != "/api/v1/connectors/ollama-local/inference/generate" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}

		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}

		if body["model"] != "qwen2.5:0.5b" || body["prompt"] != "hello" {
			t.Errorf("unexpected common request: %#v", body)
		}
		if body["temperature"] != 0.2 || body["top_p"] != 0.8 ||
			body["max_tokens"] != float64(64) {
			t.Errorf("unexpected sampling parameters: %#v", body)
		}
		stops, ok := body["stop"].([]any)
		if !ok || len(stops) != 2 ||
			stops[0] != "END" || stops[1] != "DONE" {
			t.Errorf("unexpected stop sequences: %#v", body["stop"])
		}

		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"result": map[string]any{
				"text":          "hello from Core",
				"done":          true,
				"finish_reason": "stop",
			},
		})
	}))
	defer server.Close()

	client, err := newAPIClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	err = connectorsCommand(client, []string{
		"generate",
		"--backend", "ollama-local",
		"--model", "qwen2.5:0.5b",
		"--prompt", "hello",
		"--temperature", "0.2",
		"--top-p", "0.8",
		"--max-tokens", "64",
		"--stop", "END",
		"--stop", "DONE",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("expected generation request to reach Core REST API")
	}
}

func TestConnectorsGenerateRequiresBackendModelAndPrompt(t *testing.T) {
	client, err := newAPIClient("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}

	tests := [][]string{
		{"generate"},
		{"generate", "--backend", "test"},
		{"generate", "--backend", "test", "--model", "model"},
	}
	for _, args := range tests {
		if err := connectorsCommand(client, args, false); err == nil {
			t.Errorf("connectors %v unexpectedly succeeded", args)
		}
	}
}

func TestConnectorsHealthUsesCoreREST(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/connectors/ollama-local/health" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"observation": map[string]any{
				"instance_id":  "ollama-local",
				"type_id":      "ollama",
				"connectivity": "reachable",
				"readiness":    "not_reported",
				"version":      "0.40.18",
				"evidence":     "GET /api/version",
			},
		})
	}))
	defer server.Close()

	client, err := newAPIClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := connectorsCommand(client, []string{"health", "ollama-local"}, true); err != nil {
		t.Fatalf("connectors health failed: %v", err)
	}
	if !called {
		t.Fatal("expected health request to reach Core REST API")
	}
	if err := connectorsCommand(client, []string{"health"}, false); err == nil {
		t.Fatal("expected missing connector id to fail")
	}
}
