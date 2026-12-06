package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewAPIClientRejectsNonHTTPURL(t *testing.T) {
	if _, err := newAPIClient("file:///tmp/romy"); err == nil {
		t.Fatal("expected invalid URL error")
	}
}

func TestAPIClientDecodesProviderError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "model is assigned"})
	}))
	defer server.Close()

	client, err := newAPIClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = client.get("/test", &map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "model is assigned") {
		t.Fatalf("expected provider error to be surfaced, got %v", err)
	}
}

func TestModelInstallRequiresExplicitApprovalBeforeAPIRequest(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	client, err := newAPIClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = modelsCommand(client, []string{"install", "--backend", "test", "--model", "example:1b"}, false)
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("expected explicit-approval error, got %v", err)
	}
	if called {
		t.Fatal("API must not be called without explicit model-download approval")
	}
}

func TestModelInstallSendsApprovedRequest(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/backends/ollama-test/models/install" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Model    string `json:"model"`
			Approved bool   `json:"approved"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Model != "example:1b" || !body.Approved {
			t.Fatalf("unexpected request body: %+v", body)
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "job": map[string]any{"id": "job-1", "status": "queued"}})
	}))
	defer server.Close()

	client, err := newAPIClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := modelsCommand(client, []string{"install", "--backend", "ollama-test", "--model", "example:1b", "--yes"}, false); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("expected approved request to reach API")
	}
}

func TestAPIRequestHonorsContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	client, err := newAPIClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := client.request(ctx, http.MethodGet, "/test", nil, nil); err == nil {
		t.Fatal("expected cancellation error")
	}
}

func TestBackendUpdateChangesTargetAndPreservesEnabledState(t *testing.T) {
	var updateCalled bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/backends":
			_ = json.NewEncoder(w).Encode(map[string]any{"backends": []any{map[string]any{
				"id": "ollama-test", "name": "Ollama test", "provider": "ollama",
				"base_url": "http://127.0.0.1:11437", "enabled": true,
			}}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/backends/ollama-test":
			updateCalled = true
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["execution_target"] != "igpu" || body["enabled"] != true || body["base_url"] != "http://127.0.0.1:11437" {
				t.Fatalf("unexpected backend update body: %#v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	client, err := newAPIClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := backendsCommand(client, []string{"update", "ollama-test", "--target", "igpu"}, true); err != nil {
		t.Fatal(err)
	}
	if !updateCalled {
		t.Fatal("expected backend update request")
	}
}
