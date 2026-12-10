package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/providers"
)

func TestServiceCheckConnectorHealthSupportsManagedRejectsExternalAndInvalidates(t *testing.T) {
	var externalHits atomic.Int32
	managedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	defer managedServer.Close()

	externalServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalHits.Add(1)
		http.Error(w, "external endpoint must never be contacted", http.StatusInternalServerError)
	}))
	defer externalServer.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "ollama-managed", Name: "Managed Ollama", Provider: "ollama", BaseURL: managedServer.URL, Enabled: true},
			{ID: "llama-managed", Name: "Managed llama.cpp", Provider: "llama.cpp", BaseURL: managedServer.URL, Enabled: true},
			{ID: "llama-disabled", Name: "Disabled llama.cpp", Provider: "llama.cpp", BaseURL: managedServer.URL, Enabled: false},
			{ID: "ollama-external", Name: "External Ollama", Provider: "ollama", BaseURL: externalServer.URL, Enabled: true},
		}
		c.Runtime.Providers = []config.ProviderRuntime{
			{BackendID: "ollama-managed", Management: "managed", Executable: "/usr/bin/ollama"},
			{BackendID: "llama-managed", Management: "managed", Executable: "/usr/bin/llama-server"},
			{BackendID: "llama-disabled", Management: "managed", Executable: "/usr/bin/llama-server"},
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

	if _, ok := service.ConnectorObservation("ollama-managed"); ok {
		t.Fatal("expected no observation before health check")
	}

	ollamaObs, err := service.CheckConnectorHealth(context.Background(), "ollama-managed")
	if err != nil {
		t.Fatalf("managed Ollama health check failed: %v", err)
	}
	if ollamaObs.Connectivity != connectors.ConnectivityReachable || ollamaObs.Version != "0.40.18" {
		t.Fatalf("unexpected Ollama observation: %#v", ollamaObs)
	}
	if ollamaObs.Capabilities[connectors.VersionOperationID].State != connectors.ObservedVerified ||
		ollamaObs.Capabilities[connectors.HealthOperationID].State != connectors.ObservedDetected {
		t.Fatalf("unexpected Ollama capabilities: %#v", ollamaObs.Capabilities)
	}

	llamaObs, err := service.CheckConnectorHealth(context.Background(), "llama-managed")
	if err != nil {
		t.Fatalf("managed llama.cpp health check failed: %v", err)
	}
	if llamaObs.Connectivity != connectors.ConnectivityReachable || llamaObs.Readiness != connectors.ReadinessReady {
		t.Fatalf("unexpected llama.cpp observation: %#v", llamaObs)
	}

	// Passive verification on successful inventory call for managed runtime.
	if _, err := service.ListModels(context.Background(), "llama-managed"); err != nil {
		t.Fatalf("ListModels failed: %v", err)
	}
	stored, ok := service.ConnectorObservation("llama-managed")
	if !ok || stored.Capabilities["resource.models.list"].State != connectors.ObservedVerified {
		t.Fatalf("expected resource.models.list verified after ListModels, got %#v", stored)
	}

	// External, disabled, and missing backends must be rejected without contacting external endpoint.
	if _, err := service.CheckConnectorHealth(context.Background(), "ollama-external"); err == nil {
		t.Fatal("expected external connector health check to be rejected")
	}
	if externalHits.Load() != 0 {
		t.Fatalf("external endpoint received %d requests, want 0", externalHits.Load())
	}
	if _, err := service.CheckConnectorHealth(context.Background(), "llama-disabled"); err == nil {
		t.Fatal("expected disabled connector health check to fail")
	}
	if _, err := service.CheckConnectorHealth(context.Background(), "missing"); err == nil {
		t.Fatal("expected missing connector health check to fail")
	}

	// Updating and removing backends invalidate stale observations.
	if err := service.UpdateBackend("llama-managed", config.Backend{
		Name: "Managed llama.cpp renamed", Provider: "llama.cpp", BaseURL: managedServer.URL, Enabled: true,
	}); err != nil {
		t.Fatalf("UpdateBackend failed: %v", err)
	}
	if _, ok := service.ConnectorObservation("llama-managed"); ok {
		t.Fatal("expected observation to be cleared after UpdateBackend")
	}
	if err := service.RemoveBackend("ollama-managed"); err != nil {
		t.Fatalf("RemoveBackend failed: %v", err)
	}
	if _, ok := service.ConnectorObservation("ollama-managed"); ok {
		t.Fatal("expected observation to be cleared after RemoveBackend")
	}
}
