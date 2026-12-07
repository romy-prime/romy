package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"romy/internal/config"
)

func TestResolveModelStoreUsesManagedRuntimeEnvironmentAndGroupsConsumers(t *testing.T) {
	root := t.TempDir()
	models := filepath.Join(root, "ollama", "models")
	if err := ensureTestDir(models); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(root, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "cuda", Provider: "ollama", BaseURL: "http://127.0.0.1:11434", Enabled: true},
			{ID: "vulkan", Provider: "ollama", BaseURL: "http://127.0.0.1:11435", Enabled: true},
			{ID: "cpu", Provider: "ollama", BaseURL: "http://127.0.0.1:11436", Enabled: true},
		}
		c.ModelStorage.Stores = []config.ProviderModelStore{{ID: "ollama-primary", Provider: "ollama", Path: models, Enabled: true, Managed: true}}
		c.Runtime = config.RuntimeSettings{Mode: "system", Providers: []config.ProviderRuntime{
			{BackendID: "cuda", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_MODELS": models}},
			{BackendID: "vulkan", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_MODELS": models}},
			{BackendID: "cpu", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_MODELS": models}},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	cfg := store.Snapshot()
	binding, err := resolveModelStore(cfg, cfg.Backends[0])
	if err != nil {
		t.Fatal(err)
	}
	if binding.ID != "ollama-primary" || !binding.Shared || len(binding.Consumers) != 3 {
		t.Fatalf("expected one shared provider store for three endpoints, got %#v", binding)
	}
	if binding.Source != "managed-runtime-environment" || binding.Path != models {
		t.Fatalf("store path did not come from runtime OLLAMA_MODELS: %#v", binding)
	}

	service := &Service{Config: store}
	discovery := service.DiscoverModelStores(context.Background())
	if len(discovery.Stores) != 1 {
		t.Fatalf("expected one physical store group, got %#v", discovery.Stores)
	}
	group := discovery.Stores[0]
	if group.StoreID != "ollama-primary" || !group.Shared || len(group.Consumers) != 3 {
		t.Fatalf("unexpected discovered store group: %#v", group)
	}
	for _, backend := range discovery.Backends {
		if backend.Identity == nil || backend.Identity.Key != group.Identity.Key || !backend.Shared {
			t.Fatalf("backend %s not grouped by filesystem identity: %#v", backend.BackendID, backend)
		}
	}
}

func TestResolveModelStoreDoesNotMergeDifferentPhysicalStoresByProviderName(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first")
	second := filepath.Join(root, "second")
	if err := ensureTestDir(first); err != nil {
		t.Fatal(err)
	}
	if err := ensureTestDir(second); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(root, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "a", Provider: "ollama", BaseURL: "http://127.0.0.1:11434", Enabled: true},
			{ID: "b", Provider: "ollama", BaseURL: "http://127.0.0.1:11435", Enabled: true},
		}
		c.Runtime = config.RuntimeSettings{Mode: "system", Providers: []config.ProviderRuntime{
			{BackendID: "a", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_MODELS": first}},
			{BackendID: "b", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_MODELS": second}},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cfg := store.Snapshot()
	a, err := resolveModelStore(cfg, cfg.Backends[0])
	if err != nil {
		t.Fatal(err)
	}
	b, err := resolveModelStore(cfg, cfg.Backends[1])
	if err != nil {
		t.Fatal(err)
	}
	if a.Key == b.Key || a.Shared || b.Shared || len(a.Consumers) != 1 || len(b.Consumers) != 1 {
		t.Fatalf("different physical store directories were merged: a=%#v b=%#v", a, b)
	}
}

func ensureTestDir(path string) error {
	return os.MkdirAll(path, 0o750)
}

func TestInspectOllamaProviderLockDetectsVersionedMarker(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" {
			t.Errorf("unexpected discovery path %q", r.URL.Path)
		}
		w.Header().Set("X-Romy-Model-Store-Lock", "flock-v1")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"version":"0.40.18"}`))
	}))
	defer server.Close()
	status, version, err := inspectOllamaProviderLock(context.Background(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if status != "verified" || version != "flock-v1" {
		t.Fatalf("unexpected provider lock result: status=%q version=%q", status, version)
	}
}

func TestInspectOllamaProviderLockDetectsDirectoryInodeMarker(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" {
			t.Errorf("unexpected discovery path %q", r.URL.Path)
		}
		w.Header().Set("X-Romy-Model-Store-Lock", "flock-directory-v1")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"version":"0.40.18"}`))
	}))
	defer server.Close()

	status, version, err := inspectOllamaProviderLock(context.Background(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if status != "verified" || version != "flock-directory-v1" {
		t.Fatalf("unexpected provider lock result: status=%q version=%q", status, version)
	}
}

func TestInspectOllamaProviderLockReportsUnpatchedProvider(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"version":"0.40.18"}`))
	}))
	defer server.Close()
	status, version, err := inspectOllamaProviderLock(context.Background(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if status != "not-detected" || version != "" {
		t.Fatalf("unexpected provider lock result: status=%q version=%q", status, version)
	}
}

func TestExternalBackendDoesNotJoinManagedStoreByFallbackOrExplicitPath(t *testing.T) {
	root := t.TempDir()
	models := filepath.Join(root, "ollama", "models")
	if err := ensureTestDir(models); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(root, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "gpu", Provider: "ollama", BaseURL: "http://127.0.0.1:60991", Enabled: true},
			{ID: "igpu", Provider: "ollama", BaseURL: "http://127.0.0.1:60992", Enabled: true},
			{ID: "cpu", Provider: "ollama", BaseURL: "http://127.0.0.1:60993", Enabled: true},
			{ID: "ollama-test-11437", Provider: "ollama", BaseURL: "http://127.0.0.1:60994", StoragePath: models, Enabled: true},
		}
		c.ModelStorage.Stores = []config.ProviderModelStore{
			{ID: "ollama-primary", Provider: "ollama", Path: models, Enabled: true, Managed: true},
		}
		c.Runtime = config.RuntimeSettings{Mode: "system", Providers: []config.ProviderRuntime{
			{BackendID: "gpu", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_MODELS": models}},
			{BackendID: "igpu", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_MODELS": models}},
			{BackendID: "cpu", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_MODELS": models}},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	cfg := store.Snapshot()
	production, err := resolveModelStore(cfg, cfg.Backends[0])
	if err != nil {
		t.Fatal(err)
	}
	if !production.Shared || len(production.Consumers) != 3 {
		t.Fatalf("expected exactly three managed consumers, got %#v", production.Consumers)
	}
	for _, consumer := range production.Consumers {
		if consumer.ID == "ollama-test-11437" {
			t.Fatalf("external test backend was included in managed store consumers: %#v", production.Consumers)
		}
	}

	external, err := resolveModelStore(cfg, cfg.Backends[3])
	if err != nil {
		t.Fatal(err)
	}
	if external.Path != "" || external.Shared || len(external.Consumers) != 1 || external.Consumers[0].ID != "ollama-test-11437" {
		t.Fatalf("external test backend was incorrectly mapped to the managed store: %#v", external)
	}

	discovery := (&Service{Config: store}).DiscoverModelStores(context.Background())
	if len(discovery.Stores) != 1 {
		t.Fatalf("expected only the managed production store group, got %#v", discovery.Stores)
	}
	group := discovery.Stores[0]
	if len(group.Consumers) != 3 || !group.Shared {
		t.Fatalf("external test backend was incorrectly reported as a store consumer: %#v", group)
	}
	for _, consumer := range group.Consumers {
		if consumer == "ollama-test-11437" {
			t.Fatalf("discovery included external test backend in production store: %#v", group.Consumers)
		}
	}
	for _, backend := range discovery.Backends {
		if backend.BackendID == "ollama-test-11437" && (backend.Path != "" || backend.Shared) {
			t.Fatalf("discovery guessed the external test backend's store: %#v", backend)
		}
	}
}

