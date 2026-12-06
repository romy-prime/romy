package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"romy/internal/app"
	"romy/internal/config"
)

func newStorageTestHandler(t *testing.T) http.Handler {
	t.Helper()
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		// A pre-existing backend prevents bootstrap from probing unrelated local
		// services during this isolated HTTP contract test.
		c.Backends = []config.Backend{{ID: "test-backend", Name: "Test", Provider: "ollama", BaseURL: "http://127.0.0.1:1", Enabled: false}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	service, err := app.NewServiceWithProviders(configPath, filepath.Join(root, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	return New(service, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func requestJSON(t *testing.T, handler http.Handler, method, path string, value any) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	if value != nil {
		if err := json.NewEncoder(&body).Encode(value); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &body)
	if value != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder
}

func TestModelStorageAPIUpdateIsNonDestructiveAndPrepareRequiresApproval(t *testing.T) {
	handler := newStorageTestHandler(t)
	root := filepath.Join(t.TempDir(), "models")
	storePath := filepath.Join(root, "providers", "ollama", "models")
	settings := config.ModelStorageSettings{
		Root:   config.DirectorySetting{Label: "Test model root", Path: root, Enabled: true},
		Stores: []config.ProviderModelStore{{ID: "ollama-main", Provider: "ollama", Label: "Ollama", Enabled: true, Managed: true}},
	}

	updated := requestJSON(t, handler, http.MethodPut, "/api/v1/settings/model-storage", settings)
	if updated.Code != http.StatusOK {
		t.Fatalf("update status = %d, body=%s", updated.Code, updated.Body.String())
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("saving settings unexpectedly created model root: %v", err)
	}

	diagnostics := requestJSON(t, handler, http.MethodGet, "/api/v1/settings/model-storage/diagnostics", nil)
	if diagnostics.Code != http.StatusOK {
		t.Fatalf("diagnostics status = %d, body=%s", diagnostics.Code, diagnostics.Body.String())
	}
	if _, err := os.Stat(storePath); !os.IsNotExist(err) {
		t.Fatalf("diagnostics unexpectedly created provider store: %v", err)
	}

	denied := requestJSON(t, handler, http.MethodPost, "/api/v1/settings/model-storage/prepare", map[string]bool{"approved": false})
	if denied.Code != http.StatusBadRequest {
		t.Fatalf("unapproved prepare status = %d, want 400", denied.Code)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("unapproved prepare created model root: %v", err)
	}

	approved := requestJSON(t, handler, http.MethodPost, "/api/v1/settings/model-storage/prepare", map[string]bool{"approved": true})
	if approved.Code != http.StatusOK {
		t.Fatalf("approved prepare status = %d, body=%s", approved.Code, approved.Body.String())
	}
	if info, err := os.Stat(storePath); err != nil || !info.IsDir() {
		t.Fatalf("approved prepare did not create configured provider store: %v", err)
	}
}

func TestModelStoreDiscoveryAPIIsReadOnly(t *testing.T) {
	handler := newStorageTestHandler(t)
	response := requestJSON(t, handler, http.MethodGet, "/api/v1/settings/model-storage/discovery", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("discovery status = %d, body=%s", response.Code, response.Body.String())
	}
	var body struct {
		OK        bool `json:"ok"`
		ReadOnly  bool `json:"read_only"`
		Discovery struct {
			Backends []any `json:"backends"`
			Stores   []any `json:"stores"`
		} `json:"discovery"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || !body.ReadOnly {
		t.Fatalf("unexpected discovery response: %s", response.Body.String())
	}
}
