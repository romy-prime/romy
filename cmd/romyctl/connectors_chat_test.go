package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestConnectorsChatUsesCommonRESTContract(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/connectors/llama-external/inference/chat" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			Temperature float64 `json:"temperature"`
			MaxTokens   int     `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode common chat request: %v", err)
			return
		}
		if body.Model != "served-model" || len(body.Messages) != 2 ||
			body.Messages[0].Role != "system" || body.Messages[1].Content != "Hello." ||
			body.Temperature != 0.2 || body.MaxTokens != 64 {
			t.Errorf("unexpected common chat request: %#v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"result": map[string]any{
				"message": map[string]any{"role": "assistant", "content": "hello from Core"},
				"done":    true, "finish_reason": "stop",
			},
		})
	}))
	defer server.Close()

	client, err := newAPIClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = connectorsCommand(client, []string{
		"chat",
		"--backend", "llama-external",
		"--model", "served-model",
		"--message", "system:Be concise.",
		"--message", "user:Hello.",
		"--temperature", "0.2",
		"--max-tokens", "64",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("expected chat request to reach Core REST API")
	}
}

func TestConnectorsChatRequiresBackendModelAndMessages(t *testing.T) {
	client, err := newAPIClient("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	tests := [][]string{
		{"chat"},
		{"chat", "--backend", "test"},
		{"chat", "--backend", "test", "--model", "model"},
	}
	for _, args := range tests {
		if err := connectorsCommand(client, args, false); err == nil {
			t.Errorf("connectors %v unexpectedly succeeded", args)
		}
	}
}
