package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/providers"
)

func TestServiceCheckConnectorHealthSupportsExternalAndInvalidatesOnUpdate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "0.40.18"})
		case "/health":
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		case "/v1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"object": "list",
				"data":   []any{map[string]any{"id": "served-model"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "ollama-ext", Name: "External Ollama", Provider: "ollama", BaseURL: server.URL, Enabled: true},
			{ID: "llama-ext", Name: "External llama.cpp", Provider: "llama.cpp", BaseURL: server.URL, Enabled: true},
			{ID: "llama-disabled", Name: "Disabled llama.cpp", Provider: "llama.cpp", BaseURL: server.URL, Enabled: false},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	service, err := NewServiceWithProviders(configPath, filepath.Join(root, "jobs.json"), providers.OllamaAdapter{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = service.Close(context.Background()) }()

	if _, ok := service.ConnectorObservation("ollama-ext"); ok {
		t.Fatal("expected no observation before health check")
	}

	ollamaObs, err := service.CheckConnectorHealth(context.Background(), "ollama-ext")
	if err != nil {
		t.Fatalf("external Ollama health check failed: %v", err)
	}
	if ollamaObs.Connectivity != connectors.ConnectivityReachable || ollamaObs.Version != "0.40.18" {
		t.Fatalf("unexpected Ollama observation: %#v", ollamaObs)
	}
	if ollamaObs.Capabilities[connectors.VersionOperationID].State != connectors.ObservedVerified ||
		ollamaObs.Capabilities[connectors.HealthOperationID].State != connectors.ObservedDetected {
		t.Fatalf("unexpected Ollama capabilities: %#v", ollamaObs.Capabilities)
	}

	llamaObs, err := service.CheckConnectorHealth(context.Background(), "llama-ext")
	if err != nil {
		t.Fatalf("external llama.cpp health check failed: %v", err)
	}
	if llamaObs.Connectivity != connectors.ConnectivityReachable || llamaObs.Readiness != connectors.ReadinessReady {
		t.Fatalf("unexpected llama.cpp observation: %#v", llamaObs)
	}
	if llamaObs.Capabilities[connectors.HealthOperationID].State != connectors.ObservedVerified {
		t.Fatalf("expected llama.cpp connector.health verified, got %#v", llamaObs.Capabilities)
	}

	// Passive verification on successful inventory call.
	if _, err := service.ListModels(context.Background(), "llama-ext"); err != nil {
		t.Fatalf("ListModels failed: %v", err)
	}
	stored, ok := service.ConnectorObservation("llama-ext")
	if !ok || stored.Capabilities["resource.models.list"].State != connectors.ObservedVerified {
		t.Fatalf("expected resource.models.list verified after ListModels, got %#v", stored)
	}

	// Disabled and missing backends must be rejected.
	if _, err := service.CheckConnectorHealth(context.Background(), "llama-disabled"); err == nil {
		t.Fatal("expected disabled connector health check to fail")
	}
	if _, err := service.CheckConnectorHealth(context.Background(), "missing"); err == nil {
		t.Fatal("expected missing connector health check to fail")
	}

	// Updating backend invalidates stale observations.
	if err := service.UpdateBackend("llama-ext", config.Backend{
		Name: "External llama.cpp renamed", Provider: "llama.cpp", BaseURL: server.URL, Enabled: true,
	}); err != nil {
		t.Fatalf("UpdateBackend failed: %v", err)
	}
	if _, ok := service.ConnectorObservation("llama-ext"); ok {
		t.Fatal("expected observation to be cleared after UpdateBackend")
	}

	// Removing backend invalidates stale observations.
	if err := service.RemoveBackend("ollama-ext"); err != nil {
		t.Fatalf("RemoveBackend failed: %v", err)
	}
	if _, ok := service.ConnectorObservation("ollama-ext"); ok {
		t.Fatal("expected observation to be cleared after RemoveBackend")
	}
}
