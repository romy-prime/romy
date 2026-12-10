package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"romy/internal/app"
	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/providers"
)

func TestConnectorHealthAPIProbesManagedRejectsExternalAndUpdatesPassiveViews(t *testing.T) {
	var managedHits atomic.Int32
	var externalHits atomic.Int32

	managedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		managedHits.Add(1)
		switch r.URL.Path {
		case "/api/version":
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "0.40.18"})
		case "/health":
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer managedServer.Close()

	externalServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalHits.Add(1)
		http.Error(w, "external must not be probed", http.StatusInternalServerError)
	}))
	defer externalServer.Close()

	closedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closedServer.URL
	closedServer.Close()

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
			{ID: "llama-down", Name: "Down llama.cpp", Provider: "llama.cpp", BaseURL: closedURL, Enabled: true},
			{ID: "llama-off", Name: "Disabled llama.cpp", Provider: "llama.cpp", BaseURL: managedServer.URL, Enabled: false},
			{ID: "ollama-external", Name: "External Ollama", Provider: "ollama", BaseURL: externalServer.URL, Enabled: true},
		}
		c.Runtime.Providers = []config.ProviderRuntime{
			{BackendID: "ollama-managed", Management: "managed", Executable: "/usr/bin/ollama"},
			{BackendID: "llama-managed", Management: "managed", Executable: "/usr/bin/llama-server"},
			{BackendID: "llama-down", Management: "managed", Executable: "/usr/bin/llama-server"},
			{BackendID: "llama-off", Management: "managed", Executable: "/usr/bin/llama-server"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	service, err := app.NewServiceWithProviders(configPath, filepath.Join(root, "jobs.json"), providers.OllamaAdapter{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	handler := New(service, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Passive GETs must not trigger outbound probes.
	if resp := requestJSON(t, handler, http.MethodGet, "/api/v1/connectors", nil); resp.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/connectors status = %d", resp.Code)
	}
	if resp := requestJSON(t, handler, http.MethodGet, "/api/v1/connectors/ollama-managed/capabilities", nil); resp.Code != http.StatusOK {
		t.Fatalf("GET capabilities status = %d", resp.Code)
	}
	if managedHits.Load() != 0 {
		t.Fatalf("passive GET routes unexpectedly probed native endpoints %d times", managedHits.Load())
	}

	// Explicit health check on managed Ollama succeeds.
	ollamaCheck := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/ollama-managed/health", nil)
	if ollamaCheck.Code != http.StatusOK {
		t.Fatalf("POST ollama health status = %d, body=%s", ollamaCheck.Code, ollamaCheck.Body.String())
	}
	var healthPayload struct {
		OK          bool                           `json:"ok"`
		Observation connectors.InstanceObservation `json:"observation"`
	}
	if err := json.Unmarshal(ollamaCheck.Body.Bytes(), &healthPayload); err != nil {
		t.Fatal(err)
	}
	if !healthPayload.OK || healthPayload.Observation.Connectivity != connectors.ConnectivityReachable || healthPayload.Observation.Version != "0.40.18" {
		t.Fatalf("unexpected Ollama health payload: %#v", healthPayload)
	}

	// Explicit health check on managed llama.cpp verifies connector.health.
	llamaCheck := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/llama-managed/health", nil)
	if llamaCheck.Code != http.StatusOK {
		t.Fatalf("POST llama health status = %d, body=%s", llamaCheck.Code, llamaCheck.Body.String())
	}
	if err := json.Unmarshal(llamaCheck.Body.Bytes(), &healthPayload); err != nil {
		t.Fatal(err)
	}
	if !healthPayload.OK || healthPayload.Observation.Connectivity != connectors.ConnectivityReachable || healthPayload.Observation.Readiness != connectors.ReadinessReady {
		t.Fatalf("unexpected llama.cpp health payload: %#v", healthPayload)
	}

	// Unreachable managed endpoint records unreachable/unavailable while preserving declared operations.
	downCheck := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/llama-down/health", nil)
	if downCheck.Code != http.StatusOK {
		t.Fatalf("POST down health status = %d, body=%s", downCheck.Code, downCheck.Body.String())
	}
	if err := json.Unmarshal(downCheck.Body.Bytes(), &healthPayload); err != nil {
		t.Fatal(err)
	}
	if healthPayload.Observation.Connectivity != connectors.ConnectivityUnreachable {
		t.Fatalf("expected unreachable observation, got %#v", healthPayload.Observation)
	}

	// Passive capability view on unreachable endpoint preserves declared operations.
	downCapsResp := requestJSON(t, handler, http.MethodGet, "/api/v1/connectors/llama-down/capabilities", nil)
	if downCapsResp.Code != http.StatusOK {
		t.Fatalf("GET down capabilities status = %d", downCapsResp.Code)
	}
	var capsPayload struct {
		Capabilities []struct {
			OperationID string `json:"operation_id"`
			Declared    string `json:"declared"`
			Observed    string `json:"observed"`
			Evidence    string `json:"evidence"`
			Detail      string `json:"detail"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(downCapsResp.Body.Bytes(), &capsPayload); err != nil {
		t.Fatal(err)
	}
	if len(capsPayload.Capabilities) < 5 {
		t.Fatalf("failed probe must not erase declared capabilities, got %#v", capsPayload.Capabilities)
	}

	// External, disabled, and unknown connectors return 409 / 409 / 404 without contacting external endpoint.
	if resp := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/ollama-external/health", nil); resp.Code != http.StatusConflict {
		t.Fatalf("external connector health status = %d, want 409", resp.Code)
	}
	if externalHits.Load() != 0 {
		t.Fatalf("external endpoint received %d requests, want 0", externalHits.Load())
	}
	if resp := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/llama-off/health", nil); resp.Code != http.StatusConflict {
		t.Fatalf("disabled connector health status = %d, want 409", resp.Code)
	}
	if resp := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/does-not-exist/health", nil); resp.Code != http.StatusNotFound {
		t.Fatalf("unknown connector health status = %d, want 404", resp.Code)
	}

	// Updating backend resets cached observation back to unknown.
	updateResp := requestJSON(t, handler, http.MethodPut, "/api/v1/backends/llama-managed", map[string]any{
		"name": "Managed llama.cpp", "provider": "llama.cpp", "base_url": managedServer.URL, "enabled": true,
	})
	if updateResp.Code != http.StatusOK {
		t.Fatalf("PUT backend status = %d, body=%s", updateResp.Code, updateResp.Body.String())
	}
	afterUpdate := requestJSON(t, handler, http.MethodGet, "/api/v1/connectors/llama-managed", nil)
	var inst struct {
		Connectivity string `json:"connectivity"`
	}
	if err := json.Unmarshal(afterUpdate.Body.Bytes(), &inst); err != nil {
		t.Fatal(err)
	}
	if inst.Connectivity != "unknown" {
		t.Fatalf("expected connectivity reset to unknown after backend update, got %q", inst.Connectivity)
	}
}
