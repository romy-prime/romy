// Package runtimes supervises provider processes explicitly owned by Romy.
// Existing provider endpoints are external unless the operator registers a
// managed runtime; the supervisor never adopts or signals arbitrary processes.
package runtimes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"romy/internal/connectors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"romy/internal/config"
)

const (
	managementManaged  = "managed"
	managementExternal = "external"
)

const systemRuntimeAccount = "romycore"

func isSystemRuntimeUser(username string) bool {
	return username == systemRuntimeAccount
}

type Identity struct {
	Username string `json:"username"`
	UID      string `json:"uid"`
	Mode     string `json:"mode"`
}

type ProviderStatus struct {
	BackendID       string    `json:"backend_id"`
	Provider        string    `json:"provider"`
	Name            string    `json:"name"`
	BaseURL         string    `json:"base_url"`
	Management      string    `json:"management"`
	ExecutionTarget string    `json:"execution_target,omitempty"`
	ComputeTag      string    `json:"compute_tag,omitempty"`
	PipelineTags    []string  `json:"pipeline_tags,omitempty"`
	TagBadge        string    `json:"tag_badge,omitempty"`
	DisplayLabel    string    `json:"display_label,omitempty"`
	State           string    `json:"state"` // external, stopped, starting, running, exited, error
	PID             int       `json:"pid,omitempty"`
	StartedAt       time.Time `json:"started_at,omitempty"`
	LogPath         string    `json:"log_path,omitempty"`
	AutoStart       bool      `json:"auto_start"`
	Detail          string    `json:"detail,omitempty"`
}

type Snapshot struct {
	Mode      string           `json:"mode"`
	Identity  Identity         `json:"identity"`
	Providers []ProviderStatus `json:"providers"`
}

type process struct {
	cmd       *exec.Cmd
	pid       int
	startedAt time.Time
	logPath   string
	done      chan struct{}
	exited    bool
	stopping  bool
	forced    bool
	exitErr   error
}

type Manager struct {
	store            *config.Store
	mu               sync.Mutex
	procs            map[string]*process
	starting         map[string]bool
	client           *http.Client
	outboundProxyEnv func() map[string]string
}

// SetOutboundProxyEnv registers a callback returning proxy environment
// variables (HTTP_PROXY, HTTPS_PROXY, NO_PROXY) injected into every
// Romy-managed runtime process (Ollama pulls, ComfyUI, etc.) so outbound
// internet calls traverse Romy Core's split-tunnel WireGuard pool.
func (m *Manager) SetOutboundProxyEnv(fn func() map[string]string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.outboundProxyEnv = fn
	m.mu.Unlock()
}

func NewManager(store *config.Store) *Manager {
	return &Manager{
		store:    store,
		procs:    make(map[string]*process),
		starting: make(map[string]bool),
		client: &http.Client{
			Timeout:       700 * time.Millisecond,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (m *Manager) Settings() config.RuntimeSettings {
	return m.store.Snapshot().Runtime
}

func (m *Manager) IsRunning(backendID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.procs[backendID]
	return m.starting[backendID] || (p != nil && !p.exited)
}

func (m *Manager) UpdateSettings(settings config.RuntimeSettings) error {
	if settings.Providers == nil {
		settings.Providers = []config.ProviderRuntime{}
	}
	if err := config.ValidateRuntimeSettings(settings); err != nil {
		return err
	}
	cfg := m.store.Snapshot()
	backends := make(map[string]config.Backend, len(cfg.Backends))
	for _, backend := range cfg.Backends {
		backends[backend.ID] = backend
	}
	for _, runtime := range settings.Providers {
		backend, exists := backends[runtime.BackendID]
		if !exists {
			return fmt.Errorf("runtime references unknown backend %q", runtime.BackendID)
		}
		if runtime.Management == managementManaged {
			if !isSupportedManagedProvider(backend.Provider) {
				return fmt.Errorf("Romy-managed process supervision currently supports Ollama, llama.cpp, ComfyUI, vLLM, and SGLang runtimes; backend %q uses %q", backend.ID, backend.Provider)
			}
			host, port, _, err := managedLocalEndpoint(backend.BaseURL)
			if err != nil {
				return fmt.Errorf("managed runtime %q: %w", backend.ID, err)
			}
			for key := range runtime.Environment {
				if !allowedEnvironmentKey(key) {
					return fmt.Errorf("environment key %q is not allowed for a managed %s runtime", key, backend.Provider)
				}
			}
			if strings.EqualFold(backend.Provider, "llama.cpp") {
				if err := validateLlamaCPPEndpointOverrides(host, port, runtime.Args, runtime.Environment); err != nil {
					return fmt.Errorf("managed runtime %q: %w", backend.ID, err)
				}
			} else if strings.EqualFold(backend.Provider, "comfyui") {
				if err := validateComfyUIEndpointOverrides(host, port, runtime.Args); err != nil {
					return fmt.Errorf("managed runtime %q: %w", backend.ID, err)
				}
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, p := range m.procs {
		if m.starting[id] || !p.exited {
			return errors.New("runtime settings cannot be changed while a Romy-managed provider is starting or running")
		}
	}
	for _, starting := range m.starting {
		if starting {
			return errors.New("runtime settings cannot be changed while a Romy-managed provider is starting or running")
		}
	}
	return m.store.Update(func(c *config.Config) error {
		c.Runtime = settings
		return nil
	})
}

func (m *Manager) Register(runtime config.ProviderRuntime) error {
	runtime.BackendID = strings.TrimSpace(runtime.BackendID)
	runtime.Management = strings.ToLower(strings.TrimSpace(runtime.Management))
	runtime.Executable = strings.TrimSpace(runtime.Executable)
	if runtime.Environment == nil {
		runtime.Environment = map[string]string{}
	}
	if err := config.ValidateRuntimeSettings(config.RuntimeSettings{Mode: m.Settings().Mode, Providers: []config.ProviderRuntime{runtime}}); err != nil {
		return err
	}
	if runtime.Management == managementManaged {
		for key := range runtime.Environment {
			if !allowedEnvironmentKey(key) {
				return fmt.Errorf("environment key %q is not allowed for a managed provider runtime", key)
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.starting[runtime.BackendID] {
		return fmt.Errorf("runtime %q is starting; wait for it to finish before changing its registration", runtime.BackendID)
	}
	if p := m.procs[runtime.BackendID]; p != nil && !p.exited {
		return fmt.Errorf("runtime %q is running; stop it before changing its registration", runtime.BackendID)
	}
	return m.store.Update(func(c *config.Config) error {
		var backendExists bool
		for _, b := range c.Backends {
			if b.ID == runtime.BackendID {
				backendExists = true
				if runtime.Management == managementManaged {
					if !isSupportedManagedProvider(b.Provider) {
						return fmt.Errorf("Romy-managed process supervision currently supports Ollama, llama.cpp, and ComfyUI runtimes; backend %q uses %q", b.ID, b.Provider)
					}
					host, port, _, err := managedLocalEndpoint(b.BaseURL)
					if err != nil {
						return fmt.Errorf("managed runtime %q: %w", b.ID, err)
					}
					if strings.EqualFold(b.Provider, "ollama") && runtime.Args == nil {
						runtime.Args = []string{"serve"}
					}
					if strings.EqualFold(b.Provider, "llama.cpp") {
						if err := validateLlamaCPPEndpointOverrides(host, port, runtime.Args, runtime.Environment); err != nil {
							return fmt.Errorf("managed runtime %q: %w", b.ID, err)
						}
					} else if strings.EqualFold(b.Provider, "comfyui") {
						if err := validateComfyUIEndpointOverrides(host, port, runtime.Args); err != nil {
							return fmt.Errorf("managed runtime %q: %w", b.ID, err)
						}
					}
				}
				break
			}
		}
		if !backendExists {
			return fmt.Errorf("backend %q not found", runtime.BackendID)
		}
		for i, existing := range c.Runtime.Providers {
			if existing.BackendID == runtime.BackendID {
				c.Runtime.Providers[i] = runtime
				return nil
			}
		}
		c.Runtime.Providers = append(c.Runtime.Providers, runtime)
		return nil
	})
}

func (m *Manager) Remove(backendID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.starting[backendID] {
		return fmt.Errorf("runtime %q is starting; wait for it before removing its registration", backendID)
	}
	if p := m.procs[backendID]; p != nil && !p.exited {
		return fmt.Errorf("runtime %q is running; stop it before removing its registration", backendID)
	}
	return m.store.Update(func(c *config.Config) error {
		for i, runtime := range c.Runtime.Providers {
			if runtime.BackendID == backendID {
				c.Runtime.Providers = append(c.Runtime.Providers[:i], c.Runtime.Providers[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("runtime registration %q not found", backendID)
	})
}

func (m *Manager) Snapshot() Snapshot {
	cfg := m.store.Snapshot()
	current, _ := user.Current()
	identity := Identity{Mode: cfg.Runtime.Mode}
	if current != nil {
		identity.Username = current.Username
		identity.UID = current.Uid
	}
	registrations := make(map[string]config.ProviderRuntime, len(cfg.Runtime.Providers))
	for _, r := range cfg.Runtime.Providers {
		registrations[r.BackendID] = r
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := Snapshot{Mode: cfg.Runtime.Mode, Identity: identity, Providers: make([]ProviderStatus, 0, len(cfg.Backends))}
	for _, b := range cfg.Backends {
		r, registered := registrations[b.ID]
		status := ProviderStatus{BackendID: b.ID, Provider: b.Provider, Name: b.Name, BaseURL: b.BaseURL, Management: managementExternal, State: "external", Detail: "No Romy runtime registration; this backend is treated as externally managed"}
		if registered {
			status.Management = r.Management
			status.AutoStart = r.AutoStart
			status.LogPath = r.LogPath
			if r.Management == managementExternal {
				status.State = "external"
				status.Detail = "Provider lifecycle is owned outside Romy"
			} else {
				status.State = "stopped"
				status.Detail = "Managed runtime is registered but not running"
			}
		}
		if p := m.procs[b.ID]; p != nil {
			status.PID = p.pid
			status.StartedAt = p.startedAt
			status.LogPath = p.logPath
			if p.exited {
				status.State = "exited"
				if p.stopping {
					status.State = "stopped"
					status.Detail = "Provider process stopped by Romy"
				} else if p.exitErr != nil {
					status.Detail = p.exitErr.Error()
				} else {
					status.Detail = "Managed provider process exited"
				}
				if p.forced {
					status.Detail = "Provider process was force-terminated after a shutdown timeout"
				}
			} else {
				status.State = "running"
				status.Detail = "Managed provider process is running under the Romy installation identity"
			}
		}
		out.Providers = append(out.Providers, status)
	}
	sort.Slice(out.Providers, func(i, j int) bool { return out.Providers[i].BackendID < out.Providers[j].BackendID })
	return out
}

func (m *Manager) Start(ctx context.Context, backendID string) (ProviderStatus, error) {
	// Reserve the backend before reading configuration. This makes runtime mode,
	// registration and backend lifecycle changes atomic with respect to start.
	m.mu.Lock()
	if m.starting[backendID] {
		m.mu.Unlock()
		return ProviderStatus{}, fmt.Errorf("managed runtime %q is already starting", backendID)
	}
	if p := m.procs[backendID]; p != nil && !p.exited {
		pid := p.pid
		m.mu.Unlock()
		return ProviderStatus{}, fmt.Errorf("managed runtime %q is already running with PID %d", backendID, pid)
	}
	m.starting[backendID] = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(m.starting, backendID); m.mu.Unlock() }()

	cfg := m.store.Snapshot()
	var backend config.Backend
	foundBackend := false
	for _, b := range cfg.Backends {
		if b.ID == backendID {
			backend, foundBackend = b, true
			break
		}
	}
	if !foundBackend {
		return ProviderStatus{}, fmt.Errorf("backend %q not found", backendID)
	}
	if !backend.Enabled {
		return ProviderStatus{}, fmt.Errorf("backend %q is disabled", backendID)
	}
	var registration *config.ProviderRuntime
	for i := range cfg.Runtime.Providers {
		if cfg.Runtime.Providers[i].BackendID == backendID {
			registration = &cfg.Runtime.Providers[i]
			break
		}
	}
	if registration == nil || registration.Management != managementManaged {
		return ProviderStatus{}, fmt.Errorf("backend %q is externally managed; Romy will not start or stop it", backendID)
	}
	if err := config.ValidateRuntimeSettings(cfg.Runtime); err != nil {
		return ProviderStatus{}, fmt.Errorf("invalid runtime settings: %w", err)
	}
	for key := range registration.Environment {
		if !allowedEnvironmentKey(key) {
			return ProviderStatus{}, fmt.Errorf("environment key %q is not allowed for a managed %s runtime", key, backend.Provider)
		}
	}
	if !isSupportedManagedProvider(backend.Provider) {
		return ProviderStatus{}, fmt.Errorf("managed %q runtimes are not implemented in this Romy release", backend.Provider)
	}
	if cfg.Runtime.Mode == "system" {
		current, err := user.Current()
		if err != nil || !isSystemRuntimeUser(current.Username) {
			return ProviderStatus{}, errors.New("system runtime mode requires Romy Core and all managed providers to run as the shared 'romycore' service account")
		}
	}
	host, port, endpoint, err := managedLocalEndpoint(backend.BaseURL)
	if err != nil {
		return ProviderStatus{}, err
	}
	// Check local port ownership without sending a request to whatever may
	// already be listening there. Romy never probes a non-owned service.
	listener, listenErr := net.Listen("tcp", endpoint)
	if listenErr != nil {
		return ProviderStatus{}, fmt.Errorf("configured endpoint is already occupied; Romy will not contact or adopt the existing listener: %w", listenErr)
	}
	if closeErr := listener.Close(); closeErr != nil {
		return ProviderStatus{}, fmt.Errorf("release endpoint reservation before starting managed runtime: %w", closeErr)
	}

	executable, err := exec.LookPath(registration.Executable)
	if err != nil {
		return ProviderStatus{}, fmt.Errorf("find provider executable %q: %w", registration.Executable, err)
	}
	if !strings.ContainsRune(executable, filepath.Separator) {
		return ProviderStatus{}, fmt.Errorf("provider executable %q did not resolve to a path", registration.Executable)
	}
	if !filepath.IsAbs(executable) {
		executable, err = filepath.Abs(executable)
		if err != nil {
			return ProviderStatus{}, err
		}
	}
	args := append([]string(nil), registration.Args...)
	env := mergeEnvironment(os.Environ(), registration.Environment)
	m.mu.Lock()
	proxyEnvFn := m.outboundProxyEnv
	m.mu.Unlock()
	if proxyEnvFn != nil {
		for k, v := range proxyEnvFn() {
			// Apply WG pool proxy unless explicitly overridden by the runtime config.
			if _, explicit := registration.Environment[k]; !explicit {
				env[k] = v
			}
		}
	}
	startupTimeout := 20 * time.Second

	switch strings.ToLower(strings.TrimSpace(backend.Provider)) {
	case "ollama":
		if len(args) == 0 {
			args = []string{"serve"}
		}
		// The backend URL is authoritative for a managed runtime. Do not inherit
		// the Core process's OLLAMA_HOST: it may point at a different, external
		// Ollama instance (or be set globally in the user's shell). An explicit
		// per-runtime OLLAMA_HOST override is still validated so a stale runtime
		// registration cannot silently target another endpoint.
		if configuredHost, ok := registration.Environment["OLLAMA_HOST"]; ok && configuredHost != endpoint {
			return ProviderStatus{}, fmt.Errorf("runtime OLLAMA_HOST override %q does not match backend endpoint %q", configuredHost, endpoint)
		}
		env["OLLAMA_HOST"] = endpoint
		// Enforce true CPU-only isolation when OLLAMA_NUM_GPU=0: Ollama/NVML can
		// still claim an idle NVIDIA GPU if CUDA_VISIBLE_DEVICES is "" instead of "-1".
		if strings.TrimSpace(env["OLLAMA_NUM_GPU"]) == "0" {
			if v, ok := env["CUDA_VISIBLE_DEVICES"]; !ok || strings.TrimSpace(v) == "" {
				env["CUDA_VISIBLE_DEVICES"] = "-1"
			}
			if v, ok := env["ROCR_VISIBLE_DEVICES"]; !ok || strings.TrimSpace(v) == "" {
				env["ROCR_VISIBLE_DEVICES"] = "-1"
			}
		}
	case "llama.cpp":
		args, err = prepareLlamaCPPLaunch(host, port, args, registration.Environment, env)
		if err != nil {
			return ProviderStatus{}, err
		}
		// Large GGUF models can take longer than 20s to load into VRAM/RAM.
		startupTimeout = 60 * time.Second
	case "comfyui":
		args, err = prepareComfyUILaunch(host, port, args)
		if err != nil {
			return ProviderStatus{}, err
		}
		startupTimeout = 60 * time.Second
	case "vllm", "sglang":
		args, err = prepareOpenAIServerLaunch(host, port, args)
		if err != nil {
			return ProviderStatus{}, err
		}
		startupTimeout = 120 * time.Second
	}
	if registration.LogPath == "" {
		registration.LogPath = filepath.Join(config.DefaultStateDir(), "runtime", backendID+".log")
	}
	logPath := registration.LogPath
	if expanded, expandErr := config.ExpandUserPath(logPath); expandErr == nil {
		logPath = expanded
	}
	if !filepath.IsAbs(logPath) {
		logPath, err = filepath.Abs(logPath)
		if err != nil {
			return ProviderStatus{}, err
		}
	}
	if registration.WorkingDirectory != "" {
		if st, statErr := os.Stat(registration.WorkingDirectory); statErr != nil || !st.IsDir() {
			return ProviderStatus{}, fmt.Errorf("runtime working directory %q is not an existing directory", registration.WorkingDirectory)
		}
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return ProviderStatus{}, fmt.Errorf("create runtime log directory: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return ProviderStatus{}, fmt.Errorf("open provider log: %w", err)
	}

	cmd := exec.Command(executable, args...)
	prepareManagedProcess(cmd)
	cmd.Env = environmentSlice(env)
	cmd.Dir = registration.WorkingDirectory
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return ProviderStatus{}, fmt.Errorf("start provider process: %w", err)
	}
	_ = logFile.Close()
	p := &process{cmd: cmd, pid: cmd.Process.Pid, startedAt: time.Now().UTC(), logPath: logPath, done: make(chan struct{})}
	m.mu.Lock()
	// Protect against concurrent start requests after the process is created.
	if existing := m.procs[backendID]; existing != nil && !existing.exited {
		m.mu.Unlock()
		_ = killManagedProcess(cmd.Process)
		_, _ = cmd.Process.Wait()
		return ProviderStatus{}, errors.New("another request started this runtime concurrently")
	}
	m.procs[backendID] = p
	m.mu.Unlock()
	go func() {
		err := cmd.Wait()
		m.mu.Lock()
		p.exited, p.exitErr = true, err
		close(p.done)
		m.mu.Unlock()
	}()

	readyCtx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if m.providerResponds(readyCtx, backend.Provider, backend.BaseURL) {
			return m.statusFor(backend, *registration), nil
		}
		m.mu.Lock()
		exited, exitErr := p.exited, p.exitErr
		m.mu.Unlock()
		if exited {
			if exitErr != nil {
				return ProviderStatus{}, fmt.Errorf("provider process exited during startup: %w (see %s)", exitErr, logPath)
			}
			return ProviderStatus{}, fmt.Errorf("provider process exited during startup (see %s)", logPath)
		}
		select {
		case <-readyCtx.Done():
			_ = m.Stop(context.Background(), backendID)
			return ProviderStatus{}, fmt.Errorf("provider did not become ready within %s (see %s)", startupTimeout, logPath)
		case <-ticker.C:
		}
	}
}

func (m *Manager) Stop(ctx context.Context, backendID string) error {
	m.mu.Lock()
	p := m.procs[backendID]
	if p == nil || p.exited {
		m.mu.Unlock()
		return fmt.Errorf("Romy has no running managed process for backend %q; external processes are never signalled", backendID)
	}
	p.stopping = true
	m.mu.Unlock()
	if err := interruptManagedProcess(p.cmd.Process); err != nil && !errors.Is(err, os.ErrProcessDone) {
		m.mu.Lock()
		p.stopping = false
		m.mu.Unlock()
		return fmt.Errorf("signal provider process group %d: %w", p.pid, err)
	}
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		m.mu.Lock()
		p.forced = true
		m.mu.Unlock()
		_ = killManagedProcess(p.cmd.Process)
		select {
		case <-p.done:
			return nil
		case <-time.After(3 * time.Second):
			return fmt.Errorf("provider process %d did not exit after forced termination", p.pid)
		}
	case <-time.After(8 * time.Second):
		m.mu.Lock()
		p.forced = true
		m.mu.Unlock()
		_ = killManagedProcess(p.cmd.Process)
		select {
		case <-p.done:
			return nil
		case <-time.After(3 * time.Second):
			return fmt.Errorf("provider process %d did not exit after forced termination", p.pid)
		}
	}
}

func (m *Manager) AutoStart(ctx context.Context) []error {
	cfg := m.store.Snapshot()
	var errs []error
	for _, r := range cfg.Runtime.Providers {
		if !r.AutoStart || r.Management != managementManaged {
			continue
		}
		if _, err := m.Start(ctx, r.BackendID); err != nil {
			errs = append(errs, fmt.Errorf("auto-start %s: %w", r.BackendID, err))
		}
	}
	return errs
}

func (m *Manager) Close(ctx context.Context) error {
	m.mu.Lock()
	ids := make([]string, 0, len(m.procs))
	for id, p := range m.procs {
		if !p.exited {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	sort.Strings(ids)
	var errs []string
	for _, id := range ids {
		if err := m.Stop(ctx, id); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func (m *Manager) statusFor(backend config.Backend, runtime config.ProviderRuntime) ProviderStatus {
	status := ProviderStatus{BackendID: backend.ID, Provider: backend.Provider, Name: backend.Name, BaseURL: backend.BaseURL, Management: runtime.Management, State: "starting", AutoStart: runtime.AutoStart, LogPath: runtime.LogPath}
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.procs[backend.ID]; p != nil {
		status.PID, status.StartedAt, status.LogPath = p.pid, p.startedAt, p.logPath
		if p.exited {
			status.State = "exited"
			if p.stopping {
				status.State = "stopped"
				status.Detail = "Provider process stopped by Romy"
			} else if p.exitErr != nil {
				status.Detail = p.exitErr.Error()
			}
			if p.forced {
				status.Detail = "Provider process was force-terminated after a shutdown timeout"
			}
		} else {
			status.State = "running"
		}
	}
	return status
}

func isSupportedManagedProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "ollama", "llama.cpp", "comfyui", "vllm", "sglang":
		return true
	default:
		return false
	}
}

func (m *Manager) providerResponds(ctx context.Context, provider, baseURL string) bool {
	provider = strings.ToLower(strings.TrimSpace(provider))
	operationID := "connector.version"
	if provider == "llama.cpp" || provider == "comfyui" || provider == "vllm" || provider == "sglang" {
		operationID = "connector.health"
	}
	operation, err := connectors.BuiltinEndpointRegistry().Resolve(
		provider, operationID,
	)
	if err != nil || len(operation.Bindings) != 1 {
		return false
	}
	binding := operation.Bindings[0]
	if binding.Protocol != "http-json" || binding.Method != http.MethodGet {
		return false
	}
	target, err := connectors.ResolveBindingURL(baseURL, binding)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, binding.Method, target, nil)
	if err != nil {
		return false
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	_ = resp.Body.Close()
	if provider == "llama.cpp" || provider == "vllm" || provider == "sglang" {
		// OpenAI-compatible inference servers return 503 while loading weights and 200 when ready.
		return resp.StatusCode == http.StatusOK
	}
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func managedLocalEndpoint(raw string) (host, port, hostPort string, err error) {
	u, parseErr := url.Parse(raw)
	if parseErr != nil || u.Scheme != "http" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", "", "", errors.New("managed provider runtimes require a plain local http://host:port backend URL")
	}
	host = strings.Trim(u.Hostname(), "[]")
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", "", "", errors.New("managed provider runtimes must bind to localhost or a loopback IP address")
	}
	if u.Port() == "" {
		return "", "", "", errors.New("managed provider endpoint must include an explicit port")
	}
	portNum, portErr := strconv.Atoi(u.Port())
	if portErr != nil || portNum < 1 || portNum > 65535 {
		return "", "", "", errors.New("managed provider endpoint must use a TCP port from 1 through 65535")
	}
	return host, u.Port(), net.JoinHostPort(host, u.Port()), nil
}

func ollamaEndpoint(raw string) (string, error) {
	_, _, hostPort, err := managedLocalEndpoint(raw)
	return hostPort, err
}

// ExtractLlamaCPPModelLocation returns the configured model file (-m/--model or
// LLAMA_ARG_MODEL) and models directory (--models-dir or LLAMA_ARG_MODELS_DIR)
// from a llama.cpp runtime registration.
func ExtractLlamaCPPModelLocation(args []string, env map[string]string) (modelFile, modelsDir string) {
	if v, ok := findFlagValue(args, "-m", "--model"); ok {
		modelFile = strings.TrimSpace(v)
	}
	if modelFile == "" && env != nil {
		modelFile = strings.TrimSpace(env["LLAMA_ARG_MODEL"])
	}
	if v, ok := findFlagValue(args, "--models-dir"); ok {
		modelsDir = strings.TrimSpace(v)
	}
	if modelsDir == "" && env != nil {
		modelsDir = strings.TrimSpace(env["LLAMA_ARG_MODELS_DIR"])
	}
	return modelFile, modelsDir
}

func findFlagValue(args []string, names ...string) (string, bool) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		for _, name := range names {
			if arg == name {
				if i+1 < len(args) {
					return args[i+1], true
				}
				return "", true
			}
			prefix := name + "="
			if strings.HasPrefix(arg, prefix) {
				return strings.TrimPrefix(arg, prefix), true
			}
		}
	}
	return "", false
}

func validateLlamaCPPEndpointOverrides(host, port string, args []string, overrides map[string]string) error {
	if argHost, ok := findFlagValue(args, "--host"); ok && strings.TrimSpace(argHost) != host {
		return fmt.Errorf("runtime --host %q does not match backend host %q", argHost, host)
	}
	if argPort, ok := findFlagValue(args, "--port"); ok && strings.TrimSpace(argPort) != port {
		return fmt.Errorf("runtime --port %q does not match backend port %q", argPort, port)
	}
	if overrides != nil {
		if envHost, ok := overrides["LLAMA_ARG_HOST"]; ok && strings.TrimSpace(envHost) != host {
			return fmt.Errorf("runtime LLAMA_ARG_HOST override %q does not match backend host %q", envHost, host)
		}
		if envPort, ok := overrides["LLAMA_ARG_PORT"]; ok && strings.TrimSpace(envPort) != port {
			return fmt.Errorf("runtime LLAMA_ARG_PORT override %q does not match backend port %q", envPort, port)
		}
	}
	return nil
}

func prepareLlamaCPPLaunch(host, port string, args []string, overrides, env map[string]string) ([]string, error) {
	if err := validateLlamaCPPEndpointOverrides(host, port, args, overrides); err != nil {
		return nil, err
	}
	modelFile, modelsDir := ExtractLlamaCPPModelLocation(args, overrides)
	if modelFile != "" {
		resolved, err := config.ExpandUserPath(modelFile)
		if err != nil {
			return nil, fmt.Errorf("llama.cpp model path %q: %w", modelFile, err)
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil {
			return nil, fmt.Errorf("llama.cpp model file %q is not accessible: %w", resolved, statErr)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("llama.cpp model path %q is a directory; pass a .gguf file to -m/--model or use --models-dir", resolved)
		}
	}
	if modelsDir != "" {
		resolved, err := config.ExpandUserPath(modelsDir)
		if err != nil {
			return nil, fmt.Errorf("llama.cpp models-dir %q: %w", modelsDir, err)
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil || !info.IsDir() {
			return nil, fmt.Errorf("llama.cpp models-dir %q is not an accessible directory", resolved)
		}
	}
	// Validate optional speculative-decoding draft GGUF (-md / --model-draft / LLAMA_ARG_MODEL_DRAFT).
	draftModel := ""
	if v, ok := findFlagValue(args, "-md", "--model-draft"); ok {
		draftModel = strings.TrimSpace(v)
	}
	if draftModel == "" && overrides != nil {
		draftModel = strings.TrimSpace(overrides["LLAMA_ARG_MODEL_DRAFT"])
	}
	if draftModel != "" {
		resolved, err := config.ExpandUserPath(draftModel)
		if err != nil {
			return nil, fmt.Errorf("llama.cpp draft model path %q: %w", draftModel, err)
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil || info.IsDir() {
			return nil, fmt.Errorf("llama.cpp draft model file %q is not an accessible GGUF file", resolved)
		}
	}
	// Validate any configured LoRA adapter GGUF paths (--lora / --lora-scaled).
	for _, loraPath := range findAllFlagValues(args, "--lora", "--lora-scaled") {
		resolved, err := config.ExpandUserPath(loraPath)
		if err != nil {
			return nil, fmt.Errorf("llama.cpp LoRA adapter path %q: %w", loraPath, err)
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil || info.IsDir() {
			return nil, fmt.Errorf("llama.cpp LoRA adapter file %q is not an accessible file", resolved)
		}
	}
	// Always set authoritative host/port in environment and CLI flags so
	// llama-server binds strictly to backend.BaseURL regardless of version.
	env["LLAMA_ARG_HOST"] = host
	env["LLAMA_ARG_PORT"] = port
	outArgs := append([]string(nil), args...)
	if _, hasHost := findFlagValue(outArgs, "--host"); !hasHost {
		outArgs = append(outArgs, "--host", host)
	}
	if _, hasPort := findFlagValue(outArgs, "--port"); !hasPort {
		outArgs = append(outArgs, "--port", port)
	}
	return outArgs, nil
}

func findAllFlagValues(args []string, names ...string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		for _, name := range names {
			if arg == name && i+1 < len(args) {
				if v := strings.TrimSpace(args[i+1]); v != "" {
					out = append(out, v)
				}
				i++
				break
			}
			prefix := name + "="
			if strings.HasPrefix(arg, prefix) {
				if v := strings.TrimSpace(strings.TrimPrefix(arg, prefix)); v != "" {
					out = append(out, v)
				}
				break
			}
		}
	}
	return out
}

func prepareOpenAIServerLaunch(host, port string, args []string) ([]string, error) {
	if argHost, ok := findFlagValue(args, "--host"); ok && strings.TrimSpace(argHost) != host {
		return nil, fmt.Errorf("runtime --host %q does not match backend host %q", argHost, host)
	}
	if argPort, ok := findFlagValue(args, "--port"); ok && strings.TrimSpace(argPort) != port {
		return nil, fmt.Errorf("runtime --port %q does not match backend port %q", argPort, port)
	}
	outArgs := append([]string(nil), args...)
	if _, hasHost := findFlagValue(outArgs, "--host"); !hasHost {
		outArgs = append(outArgs, "--host", host)
	}
	if _, hasPort := findFlagValue(outArgs, "--port"); !hasPort {
		outArgs = append(outArgs, "--port", port)
	}
	return outArgs, nil
}

func validateComfyUIEndpointOverrides(host, port string, args []string) error {
	if argListen, ok := findFlagValue(args, "--listen"); ok && strings.TrimSpace(argListen) != host {
		return fmt.Errorf("runtime --listen %q does not match backend host %q", argListen, host)
	}
	if argPort, ok := findFlagValue(args, "--port"); ok && strings.TrimSpace(argPort) != port {
		return fmt.Errorf("runtime --port %q does not match backend port %q", argPort, port)
	}
	return nil
}

func prepareComfyUILaunch(host, port string, args []string) ([]string, error) {
	if err := validateComfyUIEndpointOverrides(host, port, args); err != nil {
		return nil, err
	}
	outArgs := append([]string(nil), args...)
	if _, hasListen := findFlagValue(outArgs, "--listen"); !hasListen {
		outArgs = append(outArgs, "--listen", host)
	}
	if _, hasPort := findFlagValue(outArgs, "--port"); !hasPort {
		outArgs = append(outArgs, "--port", port)
	}
	return outArgs, nil
}

func allowedEnvironmentKey(key string) bool {
	key = strings.TrimSpace(key)
	for _, prefix := range []string{"OLLAMA_", "LLAMA_", "COMFYUI_", "VLLM_", "SGLANG_", "HF_", "HUGGING_FACE_", "PYTORCH_", "TORCH_", "CUDA_", "ROCR_", "HIP_", "HSA_", "GGML_", "VK_", "VULKAN_"} {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	switch key {
	case "HOME", "PATH", "LD_LIBRARY_PATH", "PYTHONUNBUFFERED":
		return true
	}
	return false
}

func mergeEnvironment(base []string, overrides map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(overrides))
	for _, entry := range base {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			out[key] = value
		}
	}
	for key, value := range overrides {
		out[key] = value
	}
	return out
}

func environmentSlice(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key+"="+values[key])
	}
	return out
}
