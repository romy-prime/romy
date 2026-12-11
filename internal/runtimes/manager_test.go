package runtimes

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"romy/internal/config"
)

func newTestManager(t *testing.T, endpoint string) (*Manager, *config.Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	store, err := config.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = append(c.Backends, config.Backend{
			ID: "test-ollama", Name: "Test Ollama", Provider: "ollama", BaseURL: endpoint,
			Enabled: true, ExecutionTarget: "unverified",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return NewManager(store), store
}

func freeLoopbackEndpoint(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return "http://" + addr
}

func TestRuntimeSubprocessHelper(t *testing.T) {
	for _, arg := range os.Args {
		if strings.HasPrefix(arg, "-test.run=") && strings.Contains(arg, "TestRuntimeSubprocessHelper") {
			endpoint := os.Getenv("OLLAMA_HOST")
			mux := http.NewServeMux()
			mux.HandleFunc("/api/version", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"version":"test"}`)) })
			_ = http.ListenAndServe(endpoint, mux)
			return
		}
	}
}

func TestLlamaCPPSubprocessHelper(t *testing.T) {
	for _, arg := range os.Args {
		if strings.HasPrefix(arg, "-test.run=") && strings.Contains(arg, "TestLlamaCPPSubprocessHelper") {
			host := os.Getenv("LLAMA_ARG_HOST")
			port := os.Getenv("LLAMA_ARG_PORT")
			// Also confirm --host and --port were passed after "--".
			argHost, _ := findFlagValue(os.Args, "--host")
			argPort, _ := findFlagValue(os.Args, "--port")
			if argHost != host || argPort != port || host == "" || port == "" {
				os.Exit(2)
			}
			calls := 0
			mux := http.NewServeMux()
			mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
				calls++
				if calls == 1 {
					// Simulate llama-server loading GGUF model on first poll.
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"error":{"message":"Loading model"}}`))
					return
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"ok"}`))
			})
			_ = http.ListenAndServe(net.JoinHostPort(host, port), mux)
			return
		}
	}
}

func TestComfyUISubprocessHelper(t *testing.T) {
	for _, arg := range os.Args {
		if strings.HasPrefix(arg, "-test.run=") && strings.Contains(arg, "TestComfyUISubprocessHelper") {
			host, _ := findFlagValue(os.Args, "--listen")
			port, _ := findFlagValue(os.Args, "--port")
			if host == "" || port == "" {
				os.Exit(2)
			}
			mux := http.NewServeMux()
			mux.HandleFunc("/system_stats", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"system":{"comfyui_version":"0.3.27"}}`))
			})
			_ = http.ListenAndServe(net.JoinHostPort(host, port), mux)
			return
		}
	}
}

func TestManagedRuntimeStartsAndStopsOwnedChildProcess(t *testing.T) {
	// A globally exported OLLAMA_HOST belongs to the Core environment and must
	// not redirect or block a managed child configured for its own endpoint.
	t.Setenv("OLLAMA_HOST", "http://127.0.0.1:11434")
	endpoint := freeLoopbackEndpoint(t)
	manager, _ := newTestManager(t, endpoint)
	if err := manager.Register(config.ProviderRuntime{
		BackendID: "test-ollama", Management: "managed", Executable: os.Args[0],
		Args: []string{"-test.run=TestRuntimeSubprocessHelper"}, LogPath: filepath.Join(t.TempDir(), "ollama.log"),
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	status, err := manager.Start(ctx, "test-ollama")
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "running" || status.PID <= 0 {
		t.Fatalf("unexpected runtime status: %#v", status)
	}
	processGroup, err := syscall.Getpgid(status.PID)
	if err != nil || processGroup != status.PID {
		t.Fatalf("managed process is not isolated in its own process group: pgid=%d pid=%d err=%v", processGroup, status.PID, err)
	}
	settings := manager.Settings()
	settings.Mode = "system"
	if err := manager.UpdateSettings(settings); err == nil || !strings.Contains(err.Error(), "while a Romy-managed provider is starting or running") {
		t.Fatalf("expected settings update to be blocked while process runs, got %v", err)
	}
	if err := manager.Stop(ctx, "test-ollama"); err != nil {
		t.Fatal(err)
	}
	if manager.IsRunning("test-ollama") {
		t.Fatal("managed process still marked running after stop")
	}
}

func TestExternalRuntimeIsNeverStartedOrSignalled(t *testing.T) {
	manager, _ := newTestManager(t, freeLoopbackEndpoint(t))
	if err := manager.Register(config.ProviderRuntime{BackendID: "test-ollama", Management: "external"}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Start(context.Background(), "test-ollama"); err == nil || !strings.Contains(err.Error(), "externally managed") {
		t.Fatalf("expected external lifecycle refusal, got %v", err)
	}
	if err := manager.Stop(context.Background(), "test-ollama"); err == nil {
		t.Fatal("expected stop to refuse signalling an external process")
	}
}

func TestManagedRuntimeRejectsConflictingExplicitOLLAMAHOST(t *testing.T) {
	manager, _ := newTestManager(t, freeLoopbackEndpoint(t))
	err := manager.Register(config.ProviderRuntime{
		BackendID: "test-ollama", Management: "managed", Executable: os.Args[0],
		Environment: map[string]string{"OLLAMA_HOST": "127.0.0.1:11434"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = manager.Start(context.Background(), "test-ollama")
	if err == nil || !strings.Contains(err.Error(), "runtime OLLAMA_HOST override") {
		t.Fatalf("expected conflicting explicit OLLAMA_HOST override to be rejected, got %v", err)
	}
	if manager.IsRunning("test-ollama") {
		t.Fatal("runtime unexpectedly started with a conflicting explicit endpoint")
	}
}

func TestManagedRuntimeDoesNotProbeAlreadyOccupiedEndpoint(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path == "/api/version" {
			_, _ = w.Write([]byte(`{"version":"external"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	manager, _ := newTestManager(t, server.URL)
	if err := manager.Register(config.ProviderRuntime{BackendID: "test-ollama", Management: "managed", Executable: os.Args[0]}); err != nil {
		t.Fatal(err)
	}
	_, err := manager.Start(context.Background(), "test-ollama")
	if err == nil || !strings.Contains(err.Error(), "already occupied") {
		t.Fatalf("expected local port-occupancy refusal, got %v", err)
	}
	if requests != 0 {
		t.Fatalf("Romy sent %d requests to the non-owned listener", requests)
	}
	if manager.IsRunning("test-ollama") {
		t.Fatal("manager unexpectedly adopted the existing endpoint")
	}
}

func TestManagedRuntimeRequiresLocalOllamaEndpoint(t *testing.T) {
	for _, endpoint := range []string{"https://127.0.0.1:11434", "http://192.0.2.10:11434", "http://127.0.0.1:11434/path", "http://127.0.0.1"} {
		if _, err := ollamaEndpoint(endpoint); err == nil {
			t.Errorf("expected endpoint %q to be rejected", endpoint)
		}
	}
	if _, err := ollamaEndpoint("http://127.0.0.1:11434"); err != nil {
		t.Fatalf("loopback endpoint rejected: %v", err)
	}
}

func TestManagedRuntimeEnvironmentAllowlist(t *testing.T) {
	for _, key := range []string{"OLLAMA_MODELS", "CUDA_VISIBLE_DEVICES", "ROCR_VISIBLE_DEVICES", "GGML_VK_VISIBLE_DEVICES", "HOME"} {
		if !allowedEnvironmentKey(key) {
			t.Errorf("expected %s to be allowed", key)
		}
	}
	for _, key := range []string{"LD_PRELOAD", "BASH_ENV", "FOO", "DYLD_INSERT_LIBRARIES"} {
		if allowedEnvironmentKey(key) {
			t.Errorf("expected %s to be rejected", key)
		}
	}
}

func TestManagedRuntimeRequiresExistingExecutable(t *testing.T) {
	manager, _ := newTestManager(t, freeLoopbackEndpoint(t))
	if err := manager.Register(config.ProviderRuntime{BackendID: "test-ollama", Management: "managed", Executable: filepath.Join(t.TempDir(), "missing-ollama")}); err != nil {
		t.Fatal(err)
	}
	_, err := manager.Start(context.Background(), "test-ollama")
	if err == nil || !strings.Contains(err.Error(), "find provider executable") {
		t.Fatalf("expected executable lookup failure, got %v", err)
	}
}

func TestCurrentTestBinaryIsExecutable(t *testing.T) {
	if _, err := exec.LookPath(os.Args[0]); err != nil {
		t.Fatalf("test binary is not executable: %v", err)
	}
}

func TestAutoStartAndCoreShutdownManageProviderChild(t *testing.T) {
	manager, _ := newTestManager(t, freeLoopbackEndpoint(t))
	if err := manager.Register(config.ProviderRuntime{
		BackendID: "test-ollama", Management: "managed", Executable: os.Args[0],
		Args: []string{"-test.run=TestRuntimeSubprocessHelper"}, AutoStart: true,
		LogPath: filepath.Join(t.TempDir(), "ollama.log"),
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if errs := manager.AutoStart(ctx); len(errs) != 0 {
		t.Fatalf("auto-start errors: %v", errs)
	}
	if !manager.IsRunning("test-ollama") {
		t.Fatal("auto-start did not start the provider")
	}
	if err := manager.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if manager.IsRunning("test-ollama") {
		t.Fatal("Core shutdown left the managed provider running")
	}
	status := manager.Snapshot().Providers[0]
	if status.State != "stopped" {
		t.Fatalf("shutdown state = %q, detail=%q", status.State, status.Detail)
	}
}

func TestSystemModeRefusesToLaunchUnderDifferentAccount(t *testing.T) {
	current, err := user.Current()
	if err != nil {
		t.Skipf("current user unavailable: %v", err)
	}
	if current.Username == "romycore" {
		t.Skip("test process already runs under the required system account")
	}
	manager, _ := newTestManager(t, freeLoopbackEndpoint(t))
	settings := manager.Settings()
	settings.Mode = "system"
	if err := manager.UpdateSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(config.ProviderRuntime{BackendID: "test-ollama", Management: "managed", Executable: os.Args[0]}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Start(context.Background(), "test-ollama"); err == nil || !strings.Contains(err.Error(), "shared 'romycore' service account") {
		t.Fatalf("expected shared system-account enforcement, got %v", err)
	}
	if manager.IsRunning("test-ollama") {
		t.Fatal("system mode unexpectedly launched a process under another account")
	}
}

func TestSystemRuntimeAccountName(t *testing.T) {
	if !isSystemRuntimeUser("romycore") {
		t.Fatal("romycore must be accepted as the system runtime account")
	}
	for _, name := range []string{"romy", "ollama", "h3x", "andi", "root", ""} {
		if isSystemRuntimeUser(name) {
			t.Errorf("%q must not be accepted as the system runtime account", name)
		}
	}
}

func TestMultipleManagedOllamaBackendsKeepIndependentRuntimeEnvironments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store, err := config.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	backends := []config.Backend{
		{ID: "ollama-local", Name: "Ollama CUDA", Provider: "ollama", BaseURL: "http://127.0.0.1:11434", Enabled: true, ExecutionTarget: "gpu"},
		{ID: "ollama-legacy-11435", Name: "Ollama Vulkan", Provider: "ollama", BaseURL: "http://127.0.0.1:11435", Enabled: true, ExecutionTarget: "igpu"},
		{ID: "ollama-legacy-11436", Name: "Ollama CPU", Provider: "ollama", BaseURL: "http://127.0.0.1:11436", Enabled: true, ExecutionTarget: "cpu"},
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = append(c.Backends, backends...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(store)
	profiles := []config.ProviderRuntime{
		{BackendID: "ollama-local", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"CUDA_VISIBLE_DEVICES": "0"}},
		{BackendID: "ollama-legacy-11435", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_VULKAN": "1", "OLLAMA_IGPU_ENABLE": "1", "CUDA_VISIBLE_DEVICES": "-1", "ROCR_VISIBLE_DEVICES": "-1", "GGML_VK_VISIBLE_DEVICES": "1"}},
		{BackendID: "ollama-legacy-11436", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_NUM_GPU": "0", "OLLAMA_VULKAN": "0", "CUDA_VISIBLE_DEVICES": ""}},
	}
	for _, profile := range profiles {
		if err := manager.Register(profile); err != nil {
			t.Fatalf("register %s: %v", profile.BackendID, err)
		}
	}
	registered := store.Snapshot().Runtime.Providers
	if len(registered) != 3 {
		t.Fatalf("registered %d runtimes, want 3", len(registered))
	}
	for _, want := range profiles {
		var got *config.ProviderRuntime
		for i := range registered {
			if registered[i].BackendID == want.BackendID {
				got = &registered[i]
				break
			}
		}
		if got == nil || got.Management != "managed" {
			t.Fatalf("runtime %s was not retained as managed: %#v", want.BackendID, got)
		}
		for key, value := range want.Environment {
			if got.Environment[key] != value {
				t.Errorf("runtime %s environment %s=%q, want %q", want.BackendID, key, got.Environment[key], value)
			}
		}
	}
}

func newLlamaCPPTestManager(t *testing.T, endpoint string) (*Manager, *config.Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	store, err := config.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = append(c.Backends, config.Backend{
			ID: "llama-local", Name: "Managed llama.cpp", Provider: "llama.cpp", BaseURL: endpoint,
			Enabled: true, ExecutionTarget: "gpu",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return NewManager(store), store
}

func TestManagedLlamaCPPRuntimeStartsThroughLoadingAndStops(t *testing.T) {
	endpoint := freeLoopbackEndpoint(t)
	manager, _ := newLlamaCPPTestManager(t, endpoint)

	modelFile := filepath.Join(t.TempDir(), "demo.gguf")
	if err := os.WriteFile(modelFile, []byte("GGUF"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := manager.Register(config.ProviderRuntime{
		BackendID:   "llama-local",
		Management:  "managed",
		Executable:  os.Args[0],
		Args:        []string{"-test.run=TestLlamaCPPSubprocessHelper", "--", "-m", modelFile},
		Environment: map[string]string{"LLAMA_LOG_COLORS": "0", "GGML_VK_VISIBLE_DEVICES": "0"},
		LogPath:     filepath.Join(t.TempDir(), "llama.log"),
	}); err != nil {
		t.Fatalf("Register llama.cpp: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	status, err := manager.Start(ctx, "llama-local")
	if err != nil {
		t.Fatalf("Start llama.cpp: %v", err)
	}
	if status.State != "running" || status.PID <= 0 || status.Provider != "llama.cpp" {
		t.Fatalf("unexpected llama.cpp status: %#v", status)
	}
	if err := manager.Stop(ctx, "llama-local"); err != nil {
		t.Fatalf("Stop llama.cpp: %v", err)
	}
	if manager.IsRunning("llama-local") {
		t.Fatal("managed llama.cpp still running after stop")
	}
}

func TestManagedLlamaCPPValidation(t *testing.T) {
	endpoint := freeLoopbackEndpoint(t)
	manager, _ := newLlamaCPPTestManager(t, endpoint)

	// Conflicting --port rejected at registration.
	if err := manager.Register(config.ProviderRuntime{
		BackendID:  "llama-local",
		Management: "managed",
		Executable: os.Args[0],
		Args:       []string{"--port", "1"},
	}); err == nil || !strings.Contains(err.Error(), "--port") {
		t.Fatalf("expected conflicting --port error, got %v", err)
	}

	// Conflicting LLAMA_ARG_HOST rejected at registration.
	if err := manager.Register(config.ProviderRuntime{
		BackendID:   "llama-local",
		Management:  "managed",
		Executable:  os.Args[0],
		Environment: map[string]string{"LLAMA_ARG_HOST": "localhost"},
	}); err == nil || !strings.Contains(err.Error(), "LLAMA_ARG_HOST") {
		t.Fatalf("expected conflicting LLAMA_ARG_HOST error, got %v", err)
	}

	// Missing model file rejected on Start before spawning.
	if err := manager.Register(config.ProviderRuntime{
		BackendID:  "llama-local",
		Management: "managed",
		Executable: os.Args[0],
		Args:       []string{"-m", filepath.Join(t.TempDir(), "missing.gguf")},
	}); err != nil {
		t.Fatalf("Register with pending model path should succeed: %v", err)
	}
	if _, err := manager.Start(context.Background(), "llama-local"); err == nil || !strings.Contains(err.Error(), "not accessible") {
		t.Fatalf("expected missing model file error on Start, got %v", err)
	}
}

func TestManagedComfyUIRuntimeStartsAndStops(t *testing.T) {
	endpoint := freeLoopbackEndpoint(t)
	path := filepath.Join(t.TempDir(), "config.json")
	store, err := config.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = append(c.Backends, config.Backend{
			ID: "comfy-gpu", Name: "Managed ComfyUI", Provider: "comfyui", BaseURL: endpoint,
			Enabled: true, ExecutionTarget: "gpu",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(store)

	// Reject conflicting --listen override.
	if err := manager.Register(config.ProviderRuntime{
		BackendID:  "comfy-gpu",
		Management: "managed",
		Executable: os.Args[0],
		Args:       []string{"--listen", "0.0.0.0"},
	}); err == nil || !strings.Contains(err.Error(), "--listen") {
		t.Fatalf("expected conflicting --listen error, got %v", err)
	}

	if err := manager.Register(config.ProviderRuntime{
		BackendID:   "comfy-gpu",
		Management:  "managed",
		Executable:  os.Args[0],
		Args:        []string{"-test.run=TestComfyUISubprocessHelper", "--"},
		Environment: map[string]string{"PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:True"},
		LogPath:     filepath.Join(t.TempDir(), "comfyui.log"),
	}); err != nil {
		t.Fatalf("Register comfyui: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	status, err := manager.Start(ctx, "comfy-gpu")
	if err != nil {
		t.Fatalf("Start comfyui: %v", err)
	}
	if status.State != "running" || status.PID <= 0 || status.Provider != "comfyui" {
		t.Fatalf("unexpected comfyui status: %#v", status)
	}
	if err := manager.Stop(ctx, "comfy-gpu"); err != nil {
		t.Fatalf("Stop comfyui: %v", err)
	}
	if manager.IsRunning("comfy-gpu") {
		t.Fatal("managed comfyui still running after stop")
	}
}
