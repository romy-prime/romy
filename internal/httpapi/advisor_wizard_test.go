package httpapi

import (
	"context"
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

func TestAdvisorSetupWizardPreviewAndApplyUnifiedStorage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ROMY_CONFIG_DIR", filepath.Join(home, "cfg"))
	t.Setenv("ROMY_STATE_DIR", filepath.Join(home, "state"))
	t.Setenv("ROMY_DATA_DIR", filepath.Join(home, "data"))

	svc, err := app.NewService(filepath.Join(home, "cfg", "config.json"), filepath.Join(home, "state", "jobs.json"))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())

	// Register an external service and confirm wizard never probes or mutates it.
	externalHits := 0
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer extSrv.Close()
	if err := svc.AddBackend(config.Backend{
		ID:       "ext-unowned",
		Name:     "External Ollama",
		Provider: "ollama",
		BaseURL:  extSrv.URL,
		Enabled:  true,
	}); err != nil {
		t.Fatalf("AddBackend external: %v", err)
	}

	handler := New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// 1. GET /api/v1/advisor/setup includes unified storage layout, recommended coach, capabilities.
	setupResp := requestJSON(t, handler, http.MethodGet, "/api/v1/advisor/setup", nil)
	if setupResp.Code != http.StatusOK {
		t.Fatalf("GET /advisor/setup status = %d: %s", setupResp.Code, setupResp.Body.String())
	}
	var setupPayload struct {
		OK    bool `json:"ok"`
		Setup struct {
			RecommendedCoach *struct {
				Item struct {
					InstallRef string `json:"install_ref"`
				} `json:"item"`
			} `json:"recommended_coach"`
			StorageLayout struct {
				Root     string `json:"root"`
				Contexts string `json:"contexts"`
				ComfyUI  string `json:"comfyui"`
			} `json:"storage_layout"`
			Capabilities []struct {
				ID string `json:"id"`
			} `json:"capabilities"`
		} `json:"setup"`
	}
	if err := json.Unmarshal(setupResp.Body.Bytes(), &setupPayload); err != nil {
		t.Fatalf("decode setup: %v", err)
	}
	if setupPayload.Setup.RecommendedCoach == nil || setupPayload.Setup.RecommendedCoach.Item.InstallRef == "" {
		t.Fatalf("expected auto-selected recommended_coach in setup response")
	}
	if len(setupPayload.Setup.Capabilities) == 0 {
		t.Fatalf("expected capabilities in setup response")
	}

	ssdRoot := filepath.Join(home, "fast-ssd-romy")

	// 2. Preview must be strictly read-only: ssdRoot must not exist after preview.
	prevResp := requestJSON(t, handler, http.MethodPost, "/api/v1/advisor/setup/preview", map[string]any{
		"storage_root":          ssdRoot,
		"selected_capabilities": []string{"chat", "code"},
	})
	if prevResp.Code != http.StatusOK {
		t.Fatalf("POST /advisor/setup/preview status = %d: %s", prevResp.Code, prevResp.Body.String())
	}
	if _, statErr := os.Stat(ssdRoot); !os.IsNotExist(statErr) {
		t.Fatalf("preview must not create directories on disk, stat err = %v", statErr)
	}
	var prevPayload struct {
		OK      bool `json:"ok"`
		Preview struct {
			StorageLayout struct {
				Root         string `json:"root"`
				ModelsRoot   string `json:"models_root"`
				OllamaModels string `json:"ollama_models"`
				Contexts     string `json:"contexts"`
				ComfyUI      string `json:"comfyui"`
				Runtimes     string `json:"runtimes"`
			} `json:"storage_layout"`
			PlannedPipes []struct {
				Provider        string            `json:"provider"`
				SharedStorePath string            `json:"shared_store_path"`
				WillCreate      bool              `json:"will_create"`
				Environment     map[string]string `json:"environment"`
			} `json:"planned_pipes"`
			UserChoices          []string `json:"user_choices"`
			HandledAutomatically []string `json:"handled_automatically"`
		} `json:"preview"`
	}
	if err := json.Unmarshal(prevResp.Body.Bytes(), &prevPayload); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if prevPayload.Preview.StorageLayout.Contexts != filepath.Join(ssdRoot, "contexts") {
		t.Fatalf("preview contexts = %q", prevPayload.Preview.StorageLayout.Contexts)
	}
	if len(prevPayload.Preview.UserChoices) == 0 || len(prevPayload.Preview.HandledAutomatically) == 0 {
		t.Fatalf("expected both user_choices and handled_automatically summaries")
	}
	// Every new Ollama pipe must point at the single shared Ollama store.
	sharedStore := prevPayload.Preview.StorageLayout.OllamaModels
	for _, pipe := range prevPayload.Preview.PlannedPipes {
		if pipe.WillCreate && pipe.Provider == "ollama" {
			if pipe.Environment["OLLAMA_MODELS"] != sharedStore {
				t.Fatalf("pipe OLLAMA_MODELS = %q, want shared store %q", pipe.Environment["OLLAMA_MODELS"], sharedStore)
			}
		}
	}

	// 3. Apply without approved=true must be rejected.
	unapproved := requestJSON(t, handler, http.MethodPost, "/api/v1/advisor/setup/apply", map[string]any{
		"approved":     false,
		"storage_root": ssdRoot,
	})
	if unapproved.Code != http.StatusBadRequest {
		t.Fatalf("unapproved apply status = %d, want 400", unapproved.Code)
	}

	// 4. Apply with approved=true creates the unified directory tree and wires managed pipes.
	applyResp := requestJSON(t, handler, http.MethodPost, "/api/v1/advisor/setup/apply", map[string]any{
		"approved":              true,
		"storage_root":          ssdRoot,
		"selected_capabilities": []string{"chat", "code"},
		"auto_start_pipes":      false,
		"pull_coach_model":      false,
	})
	if applyResp.Code != http.StatusOK {
		t.Fatalf("POST /advisor/setup/apply status = %d: %s", applyResp.Code, applyResp.Body.String())
	}

	for _, expectedDir := range []string{
		ssdRoot,
		filepath.Join(ssdRoot, "models"),
		filepath.Join(ssdRoot, "models", "providers", "ollama", "models"),
		filepath.Join(ssdRoot, "models", "providers", "llama.cpp", "models"),
		filepath.Join(ssdRoot, "models", "providers", "comfyui", "models"),
		filepath.Join(ssdRoot, "contexts"),
		filepath.Join(ssdRoot, "comfyui"),
		filepath.Join(ssdRoot, "runtimes"),
		filepath.Join(ssdRoot, "workspace"),
		filepath.Join(ssdRoot, "workspace", "render-staging"),
		filepath.Join(ssdRoot, "workspace", "projects"),
	} {
		info, statErr := os.Stat(expectedDir)
		if statErr != nil || !info.IsDir() {
			t.Fatalf("expected unified dir %q to be created, err=%v", expectedDir, statErr)
		}
	}

	if externalHits != 0 {
		t.Fatalf("wizard probed external unowned service %d time(s); must be 0", externalHits)
	}
}

func TestAdvisorSetupWizardDoesNotDuplicateExistingUnverifiedManagedPipesAndDetectsUnwritableRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ROMY_CONFIG_DIR", filepath.Join(home, "cfg"))
	t.Setenv("ROMY_STATE_DIR", filepath.Join(home, "state"))
	t.Setenv("ROMY_DATA_DIR", filepath.Join(home, "data"))

	svc, err := app.NewService(filepath.Join(home, "cfg", "config.json"), filepath.Join(home, "state", "jobs.json"))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())

	// Register 3 existing managed Ollama pipes with legacy execution_target="unverified"
	// whose runtime env vars identify CUDA, Vulkan, and CPU (just like ZN2).
	slots := []struct {
		id  string
		url string
		env map[string]string
	}{
		{"ollama-local", "http://127.0.0.1:11434", map[string]string{"CUDA_VISIBLE_DEVICES": "0"}},
		{"ollama-legacy-11435", "http://127.0.0.1:11435", map[string]string{"OLLAMA_VULKAN": "1"}},
		{"ollama-legacy-11436", "http://127.0.0.1:11436", map[string]string{"CUDA_VISIBLE_DEVICES": "", "ROCR_VISIBLE_DEVICES": "", "OLLAMA_LLM_LIBRARY": "cpu_avx512"}},
	}
	for _, sl := range slots {
		if err := svc.AddBackend(config.Backend{
			ID:              sl.id,
			Name:            sl.id,
			Provider:        "ollama",
			BaseURL:         sl.url,
			Enabled:         true,
			ExecutionTarget: "unverified",
		}); err != nil {
			t.Fatalf("AddBackend %s: %v", sl.id, err)
		}
		if err := svc.RegisterRuntime(config.ProviderRuntime{
			BackendID:   sl.id,
			Management:  "managed",
			Executable:  "ollama",
			Args:        []string{"serve"},
			Environment: sl.env,
		}); err != nil {
			t.Fatalf("RegisterRuntime %s: %v", sl.id, err)
		}
	}

	handler := New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Create a read-only parent dir to verify Preview catches storage_blockers before Finish.
	roDir := filepath.Join(home, "readonly-mount")
	if err := os.MkdirAll(roDir, 0o555); err != nil {
		t.Fatalf("mkdir roDir: %v", err)
	}
	defer os.Chmod(roDir, 0o755)

	prevResp := requestJSON(t, handler, http.MethodPost, "/api/v1/advisor/setup/preview", map[string]any{
		"storage_root": filepath.Join(roDir, "romy"),
	})
	if prevResp.Code != http.StatusOK {
		t.Fatalf("preview status = %d: %s", prevResp.Code, prevResp.Body.String())
	}
	var payload struct {
		Preview struct {
			PlannedPipes []struct {
				BackendID  string `json:"backend_id"`
				Provider   string `json:"provider"`
				WillCreate bool   `json:"will_create"`
			} `json:"planned_pipes"`
			StorageBlockers []string `json:"storage_blockers"`
		} `json:"preview"`
	}
	if err := json.Unmarshal(prevResp.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	for _, p := range payload.Preview.PlannedPipes {
		if p.WillCreate && p.Provider == "ollama" {
			t.Fatalf("expected zero duplicate Ollama pipes when CUDA/Vulkan/CPU are already managed, got planned %+v", p)
		}
	}
	if os.Geteuid() != 0 && len(payload.Preview.StorageBlockers) == 0 {
		t.Fatalf("expected non-empty storage_blockers for read-only storage root")
	}
}
