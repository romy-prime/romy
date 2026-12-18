package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"romy/internal/advisor"
	"romy/internal/capabilities"
	"romy/internal/coder"
	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/connectors/native"
	"romy/internal/credentials"
	"romy/internal/hardware"
	"romy/internal/jobs"
	"romy/internal/memory"
	"romy/internal/modelcatalog"
	"romy/internal/ownership"
	"romy/internal/providers"
	"romy/internal/restore"
	"romy/internal/runtimes"
	"romy/internal/sessions"
	"romy/internal/speech"
	"romy/internal/storage"
	"romy/internal/videogen"
	"romy/internal/webacquire"
)

type Service struct {
	arenaMu sync.Mutex

	Config                *config.Store
	Jobs                  *jobs.Manager
	Ownership             *ownership.Ledger
	Sessions              *sessions.Store
	Memory                *memory.Engine
	Credentials           *credentials.Store
	Providers             *providers.Registry
	ConnectorExecution    *connectors.ExecutionRegistry
	ConnectorObservations *connectors.ObservationStore
	RuntimeManager        *runtimes.Manager
	ObserveExecution      func(context.Context, string) hardware.ExecutionObservation
	StoreCoordinator      *storage.Coordinator

	stateDir     string
	memoryMu     sync.RWMutex
	webCrawlMu   sync.RWMutex
	webCrawlLogs  map[string]webacquire.CrawlProgress
	webCrawlSlots chan struct{}
	visionMu      sync.Mutex

	pullsMu     sync.Mutex
	pullCancels map[string]context.CancelFunc
	pullWG      sync.WaitGroup
	closing     bool

	coachMu             sync.Mutex
	coachInFlight       map[string]int
	coachOverflowTimers map[string]*time.Timer

	speechMu  sync.Mutex
	speechMgr *speech.Manager

	restoreMu  sync.Mutex
	restoreMgr *restore.Manager

	videogenMu  sync.Mutex
	videogenMgr *videogen.Manager

	coderMu  sync.Mutex
	coderMgr *coder.Manager

	wgRouter *webacquire.WGPoolRouter
	wgProxy  *webacquire.WGPoolProxy
}

func NewService(configPath, jobsPath string) (*Service, error) {
	return NewServiceWithProviders(configPath, jobsPath, providers.OllamaAdapter{})
}

// NewServiceWithProviders constructs the core with an explicit set of model
// lifecycle provider adapters and the built-in native connector adapters.
// Model lifecycle remains separate from general connector operation execution.
func NewServiceWithProviders(configPath, jobsPath string, adapters ...providers.Adapter) (*Service, error) {
	return NewServiceWithAdapters(configPath, jobsPath, adapters, native.Builtins())
}

// NewServiceWithAdapters keeps model-provider lifecycle adapters separate from
// connector operation adapters. Neither interface is required to implement the
// other's responsibilities.
func NewServiceWithAdapters(configPath, jobsPath string, providerAdapters []providers.Adapter, connectorAdapters []connectors.Adapter) (*Service, error) {
	store, err := config.NewStore(configPath)
	if err != nil {
		return nil, err
	}
	jm, err := jobs.NewManager(jobsPath)
	if err != nil {
		return nil, err
	}
	providerRegistry, err := providers.NewRegistry(providerAdapters...)
	if err != nil {
		return nil, fmt.Errorf("initialize provider registry: %w", err)
	}
	connectorExecution, err := connectors.NewExecutionRegistryWithEndpoints(connectors.BuiltinEndpointRegistry(), connectorAdapters...)
	if err != nil {
		return nil, fmt.Errorf("initialize connector execution registry: %w", err)
	}
	lockDir := filepath.Join(filepath.Dir(jobsPath), "model-store-locks")
	ledgerPath := ""
	sessionsPath := ":memory:"
	stateDir := ""
	if strings.TrimSpace(jobsPath) == "" {
		lockDir = filepath.Join(os.TempDir(), "romy-model-store-locks")
	} else {
		stateDir = filepath.Dir(jobsPath)
		ledgerPath = filepath.Join(stateDir, "ownership-ledger.json")
		sessionsPath = filepath.Join(stateDir, "sessions.db")
	}
	ledger, err := ownership.NewLedger(ledgerPath)
	if err != nil {
		return nil, fmt.Errorf("initialize ownership ledger: %w", err)
	}
	sessionStore, err := sessions.Open(sessionsPath)
	if err != nil {
		return nil, fmt.Errorf("initialize SQLite session store: %w", err)
	}
	if stateDir != "" {
		_ = os.MkdirAll(filepath.Join(stateDir, "wireguard-staging"), 0o700)
	}
	credStore, err := credentials.Open(stateDir)
	if err != nil {
		_ = sessionStore.Close()
		return nil, fmt.Errorf("initialize encrypted credential store: %w", err)
	}
	s := &Service{Config: store, Jobs: jm, Ownership: ledger, Sessions: sessionStore, Credentials: credStore, Providers: providerRegistry, ConnectorExecution: connectorExecution, ConnectorObservations: connectors.NewObservationStore(), RuntimeManager: runtimes.NewManager(store), ObserveExecution: hardware.ObserveBackendExecution, StoreCoordinator: storage.NewCoordinator(lockDir), stateDir: stateDir, webCrawlLogs: make(map[string]webacquire.CrawlProgress), webCrawlSlots: make(chan struct{}, maxConcurrentWebCrawls), pullCancels: make(map[string]context.CancelFunc)}
	s.wgRouter = webacquire.NewWGPoolRouter(s.lookupWireGuardDNS)
	proxy, proxyErr := webacquire.StartWGPoolProxy(s.wgRouter)
	if proxyErr != nil {
		_ = sessionStore.Close()
		return nil, fmt.Errorf("initialize outbound WireGuard pool proxy: %w", proxyErr)
	}
	s.wgProxy = proxy
	// Start the loopback-only WGPool proxy with Core before any managed child
	// runtimes can launch. The router discovers romy-wgN links dynamically, so
	// it recovers automatically when the boot/restart reconcile brings them up.
	s.RuntimeManager.SetOutboundProxyEnv(s.OutboundProxyEnv)
	if err := s.ReloadMemoryEngine(); err != nil {
		if s.wgProxy != nil {
			_ = s.wgProxy.Close(context.Background())
		}
		_ = sessionStore.Close()
		return nil, fmt.Errorf("initialize 5-layer memory engine: %w", err)
	}
	if err := s.bootstrapIfEmpty(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Service) bootstrapIfEmpty() error {
	if len(s.Config.Snapshot().Backends) > 0 {
		return nil
	}
	// Import legacy configuration only. Romy does not scan or probe provider
	// endpoints to discover services it does not own.
	legacyPath := LegacyConfigPath()
	if raw, err := os.ReadFile(legacyPath); err == nil {
		var legacy map[string]any
		if json.Unmarshal(raw, &legacy) == nil {
			return s.importLegacy(legacyPath, legacy)
		}
	}
	return nil
}

func (s *Service) importLegacy(path string, legacy map[string]any) error {
	values := map[string]string{
		"cpu":  stringValue(legacy["cpu_model"]),
		"igpu": stringValue(legacy["igpu_model"]),
		"gpu":  stringValue(legacy["gpu_model"]),
	}
	ports := []struct{ tier, id, name, endpoint string }{
		{"gpu", "ollama-legacy-gpu", "Legacy Ollama GPU slot (:11434)", "http://127.0.0.1:11434"},
		{"igpu", "ollama-legacy-igpu", "Legacy Ollama iGPU slot (:11435)", "http://127.0.0.1:11435"},
		{"cpu", "ollama-legacy-cpu", "Legacy Ollama CPU slot (:11436)", "http://127.0.0.1:11436"},
	}
	return s.Config.Update(func(c *config.Config) error {
		for _, p := range ports {
			c.Backends = append(c.Backends, config.Backend{
				ID: p.id, Name: p.name, Provider: "ollama", BaseURL: p.endpoint, Enabled: true,
				ExecutionTarget: p.tier, TargetVerified: false, TargetSource: "legacy-port-label-unverified",
			})
		}
		assign := func(capID, tier string) {
			modelName := values[tier]
			if modelName == "" {
				return
			}
			backendID := "ollama-legacy-" + tier
			c.Assignments[capID] = config.Assignment{BackendID: backendID, Model: modelName, UpdatedAt: time.Now().UTC(), Source: "legacy-import-unverified"}
		}
		assign("research.extract", "igpu")
		assign("research.synthesize", "gpu")
		assign("text.proofread", "cpu")
		assign("image.intent.classify", "cpu")
		assign("studio.prompt.cpu", "cpu")
		assign("studio.prompt.igpu", "igpu")
		assign("studio.prompt.gpu", "gpu")
		c.Migrations = append(c.Migrations, "imported legacy model slots from "+path)
		return nil
	})
}

func stringValue(v any) string { s, _ := v.(string); return strings.TrimSpace(s) }

func (s *Service) Backends() []config.Backend { return s.Config.Snapshot().Backends }

// IsManagedBackend reports whether Romy explicitly owns this backend's
// provider lifecycle. Missing or external runtime registrations are not owned.
func (s *Service) IsManagedBackend(id string) bool {
	return hasManagedRuntime(s.Config.Snapshot(), id)
}

func requireManagedBackend(cfg config.Config, id string) error {
	if !hasManagedRuntime(cfg, id) {
		return fmt.Errorf("backend %q is external; Romy leaves its service and workflows under its owner's control", id)
	}
	return nil
}

func (s *Service) GetBackend(id string) (config.Backend, bool) {
	for _, b := range s.Config.Snapshot().Backends {
		if b.ID == id {
			return b, true
		}
	}
	return config.Backend{}, false
}

func (s *Service) RuntimeSnapshot() runtimes.Snapshot {
	if s.RuntimeManager == nil {
		return runtimes.Snapshot{}
	}
	snap := s.RuntimeManager.Snapshot()
	backendsByID := make(map[string]config.Backend)
	for _, b := range s.Backends() {
		backendsByID[b.ID] = b
	}
	for i := range snap.Providers {
		if b, ok := backendsByID[snap.Providers[i].BackendID]; ok {
			tags := s.ComputeBackendDisplayTags(b)
			snap.Providers[i].ExecutionTarget = b.ExecutionTarget
			snap.Providers[i].ComputeTag = tags.ComputeTag
			snap.Providers[i].PipelineTags = tags.PipelineTags
			snap.Providers[i].TagBadge = tags.TagBadge
			snap.Providers[i].DisplayLabel = tags.DisplayLabel
		}
	}
	return snap
}

func (s *Service) RuntimeSettings() config.RuntimeSettings { return s.RuntimeManager.Settings() }

func (s *Service) UpdateRuntimeSettings(settings config.RuntimeSettings) error {
	return s.RuntimeManager.UpdateSettings(settings)
}

func (s *Service) RegisterRuntime(runtime config.ProviderRuntime) error {
	if err := s.RuntimeManager.Register(runtime); err != nil {
		return err
	}
	if s.Ownership != nil {
		if strings.EqualFold(strings.TrimSpace(runtime.Management), "managed") {
			s.recordRuntimeOwnership(runtime.BackendID, ownership.OriginRuntimeRegistered, "runtime-register")
		} else {
			_ = s.Ownership.RemoveRuntimeRecord(runtime.BackendID)
		}
	}
	return nil
}

func (s *Service) StartRuntime(ctx context.Context, backendID string) (runtimes.ProviderStatus, error) {
	return s.RuntimeManager.Start(ctx, backendID)
}

func (s *Service) StopRuntime(ctx context.Context, backendID string) error {
	return s.RuntimeManager.Stop(ctx, backendID)
}

func (s *Service) RemoveRuntime(backendID string) error {
	if err := s.RuntimeManager.Remove(backendID); err != nil {
		return err
	}
	if s.Ownership != nil {
		_ = s.Ownership.RemoveRuntimeRecord(backendID)
	}
	return nil
}

func (s *Service) AutoStartRuntimes(ctx context.Context) []error {
	if s.RuntimeManager == nil {
		return nil
	}
	return s.RuntimeManager.AutoStart(ctx)
}

func (s *Service) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	// Stop every registered background operation before closing the stores and
	// memory engine it may still be using. New work is rejected once closing
	// begins, and the WaitGroup is fully registered before Close can wait.
	s.pullsMu.Lock()
	s.closing = true
	for _, cancel := range s.pullCancels {
		if cancel != nil {
			cancel()
		}
	}
	s.pullsMu.Unlock()

	workersDone := make(chan struct{})
	go func() {
		s.pullWG.Wait()
		close(workersDone)
	}()
	select {
	case <-workersDone:
	case <-ctx.Done():
		return fmt.Errorf("waiting for Romy background jobs to stop: %w", ctx.Err())
	}

	var firstErr error
	if s.RuntimeManager != nil {
		if err := s.RuntimeManager.Close(ctx); err != nil {
			firstErr = err
		}
	}
	if s.Sessions != nil {
		if err := s.Sessions.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if eng := s.memoryEngine(); eng != nil {
		if err := eng.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	s.closeSpeechManager()
	s.closeRestoreManager()
	if s.wgProxy != nil {
		if err := s.wgProxy.Close(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *Service) lookupWireGuardDNS(iface string) string {
	if s == nil || s.Credentials == nil || strings.TrimSpace(iface) == "" {
		return ""
	}
	for _, p := range s.Credentials.List() {
		if p.Kind == credentials.KindWireGuardIface && p.Endpoint == iface && p.TunnelDNS != "" {
			return p.TunnelDNS
		}
	}
	return ""
}

// OutboundHTTPClient returns an *http.Client routed strictly through Romy's
// split-tunnel WireGuard pool (fail-closed for external hosts; loopback/LAN
// stays direct). Pass timeout == 0 for unbounded model/weight downloads.
func (s *Service) OutboundHTTPClient(timeout time.Duration) *http.Client {
	if s != nil && s.wgRouter != nil {
		return s.wgRouter.HTTPClient(timeout)
	}
	return webacquire.NewWGPoolRouter(nil).HTTPClient(timeout)
}

// OutboundProxyURL returns the loopback HTTP/CONNECT proxy URL backed by Romy's
// split-tunnel WireGuard pool (e.g. "http://127.0.0.1:<port>").
func (s *Service) OutboundProxyURL() string {
	if s == nil || s.wgProxy == nil {
		return ""
	}
	return s.wgProxy.URL()
}

// OutboundProxyEnv returns HTTP_PROXY/HTTPS_PROXY/NO_PROXY environment variables
// routing child processes (managed Ollama pulls, git, pip, yt-dlp, ffmpeg,
// Python downloaders) through Romy's split-tunnel WireGuard pool.
func (s *Service) OutboundProxyEnv() map[string]string {
	if s == nil || s.wgProxy == nil {
		return nil
	}
	return s.wgProxy.EnvMap()
}

// OutboundProxyStatus reports live status of Romy Core's loopback WG pool proxy.
func (s *Service) OutboundProxyStatus(ctx context.Context) webacquire.WGPoolProxyStatus {
	if s == nil || s.wgProxy == nil {
		return webacquire.WGPoolProxyStatus{Active: false, Mode: "inactive"}
	}
	return s.wgProxy.Status(ctx)
}

func (s *Service) AddBackend(b config.Backend) error {
	b.ID = strings.TrimSpace(b.ID)
	b.BaseURL = strings.TrimRight(strings.TrimSpace(b.BaseURL), "/")
	b.Provider = strings.ToLower(strings.TrimSpace(b.Provider))
	if err := config.ValidateBackend(b); err != nil {
		return err
	}
	if !s.hasBackendAdapter(b.Provider) {
		return fmt.Errorf("backend type %q has no registered provider or connector adapter in this Romy installation", b.Provider)
	}
	return s.Config.Update(func(c *config.Config) error {
		for _, existing := range c.Backends {
			if existing.ID == b.ID {
				return fmt.Errorf("backend id %q already exists", b.ID)
			}
		}
		c.Backends = append(c.Backends, b)
		return nil
	})
}

func (s *Service) UpdateBackend(id string, patch config.Backend) error {
	if s.RuntimeManager != nil && s.RuntimeManager.IsRunning(id) {
		current, _ := s.GetBackend(id)
		if (patch.Provider != "" && strings.ToLower(strings.TrimSpace(patch.Provider)) != current.Provider) || (patch.BaseURL != "" && strings.TrimRight(strings.TrimSpace(patch.BaseURL), "/") != current.BaseURL) || patch.Enabled != current.Enabled {
			return fmt.Errorf("backend provider, URL or enabled state cannot be changed while its Romy-managed runtime is starting/running; stop it first")
		}
	}
	err := s.Config.Update(func(c *config.Config) error {
		for i, current := range c.Backends {
			if current.ID != id {
				continue
			}
			if patch.Name != "" {
				current.Name = patch.Name
			}
			if patch.Provider != "" {
				current.Provider = strings.ToLower(strings.TrimSpace(patch.Provider))
			}
			if patch.BaseURL != "" {
				current.BaseURL = strings.TrimRight(patch.BaseURL, "/")
			}
			if patch.ExecutionTarget != "" {
				current.ExecutionTarget = patch.ExecutionTarget
				current.TargetVerified = false
				current.TargetSource = "user-preference-not-runtime-verification"
			}
			current.Enabled = patch.Enabled
			if err := config.ValidateBackend(current); err != nil {
				return err
			}
			if !s.hasBackendAdapter(current.Provider) {
				return fmt.Errorf("backend type %q has no registered provider or connector adapter in this Romy installation", current.Provider)
			}
			c.Backends[i] = current
			return nil
		}
		return fmt.Errorf("backend %q not found", id)
	})
	if err == nil && s.ConnectorObservations != nil {
		s.ConnectorObservations.Clear(id)
	}
	if err == nil && s.Ownership != nil {
		_ = s.Ownership.RemoveRuntimeRecord(id)
	}
	return err
}

func (s *Service) RemoveBackend(id string) error {
	if s.RuntimeManager != nil && s.RuntimeManager.IsRunning(id) {
		return fmt.Errorf("backend has a running Romy-managed provider; stop it before removing this backend")
	}
	if s.Jobs.HasActiveBackendJobs(id) {
		return fmt.Errorf("backend has active jobs; let them finish or cancel them before removing this backend")
	}
	err := s.Config.Update(func(c *config.Config) error {
		for capID, a := range c.Assignments {
			if a.BackendID == id {
				return fmt.Errorf("backend is assigned to %s; reassign or clear that function first", capID)
			}
		}
		for i, b := range c.Backends {
			if b.ID == id {
				c.Backends = append(c.Backends[:i], c.Backends[i+1:]...)
				for ri, runtime := range c.Runtime.Providers {
					if runtime.BackendID == id {
						c.Runtime.Providers = append(c.Runtime.Providers[:ri], c.Runtime.Providers[ri+1:]...)
						break
					}
				}
				return nil
			}
		}
		return fmt.Errorf("backend %q not found", id)
	})
	if err == nil && s.ConnectorObservations != nil {
		s.ConnectorObservations.Clear(id)
	}
	if err == nil && s.Ownership != nil {
		_ = s.Ownership.RemoveRuntimeRecord(id)
	}
	return err
}

type BackendProbe struct {
	Backend              config.Backend                `json:"backend"`
	Reachable            bool                          `json:"reachable"`
	Version              string                        `json:"version,omitempty"`
	Installed            int                           `json:"installed_models"`
	Running              []providers.RunningModel      `json:"running_models,omitempty"`
	GPUVRAMBytes         int64                         `json:"reported_gpu_vram_bytes"`
	CheckedAt            time.Time                     `json:"checked_at"`
	Error                string                        `json:"error,omitempty"`
	StoragePolicy        string                        `json:"storage_policy"`
	ExecutionObservation hardware.ExecutionObservation `json:"execution_observation"`
	TargetAssessment     hardware.TargetAssessment     `json:"target_assessment"`
}

func (s *Service) ProbeBackend(ctx context.Context, id string) (BackendProbe, error) {
	b, ok := s.GetBackend(id)
	if !ok {
		return BackendProbe{}, fmt.Errorf("backend %q not found", id)
	}
	if err := requireManagedBackend(s.Config.Snapshot(), id); err != nil {
		return BackendProbe{}, err
	}
	preference := b.ExecutionTarget
	if preference == "" {
		preference = "unverified"
	}
	out := BackendProbe{
		Backend: b, CheckedAt: time.Now().UTC(), StoragePolicy: "managed by the selected provider instance",
		ExecutionObservation: hardware.ExecutionObservation{Status: "unavailable", Detail: "Backend execution was not inspected", EnvironmentInspection: "unavailable", RuntimeIdentity: hardware.RuntimeIdentity{Status: "unknown"}, Devices: []hardware.DeviceActivity{}, Telemetry: []string{}, Limitations: []string{}},
		TargetAssessment:     hardware.TargetAssessment{Preference: preference, Status: "unverified", Reason: "Backend execution was not inspected"},
	}
	if !b.Enabled {
		out.Error = "backend is disabled"
		return out, nil
	}
	adapter, ok := s.providerAdapter(b.Provider)
	if !ok {
		out.Error = fmt.Sprintf("provider %q has no installed adapter", b.Provider)
		return out, nil
	}
	version, err := adapter.Version(ctx, b)
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	out.Reachable = true
	out.Version = version
	models, err := adapter.ListModels(ctx, b)
	if err != nil {
		out.Error = "version endpoint responded, but model inventory failed: " + err.Error()
		return out, nil
	}
	out.Installed = len(models)
	running, runErr := adapter.RunningModels(ctx, b)
	if runErr == nil {
		out.Running = running
		for _, model := range running {
			out.GPUVRAMBytes += model.SizeVRAM
		}
	} else {
		out.Error = "backend is reachable; running-model telemetry unavailable: " + runErr.Error()
	}
	if strings.EqualFold(b.Provider, "ollama") {
		observer := s.ObserveExecution
		if observer == nil {
			observer = hardware.ObserveBackendExecution
		}
		out.ExecutionObservation = observer(ctx, b.BaseURL)
	} else {
		out.ExecutionObservation = hardware.ExecutionObservation{
			Status: "unavailable", Detail: "Process-to-device correlation is not implemented for this provider", EnvironmentInspection: "unavailable",
			RuntimeIdentity: hardware.RuntimeIdentity{Status: "unknown"},
			Devices:         []hardware.DeviceActivity{}, Telemetry: []string{},
			Limitations: []string{"Only local Ollama process-to-device correlation is implemented"},
		}
	}
	out.TargetAssessment = hardware.AssessExecutionTarget(b.ExecutionTarget, out.ExecutionObservation)
	if runErr != nil || len(running) == 0 {
		out.TargetAssessment.Status = "unverified"
		out.TargetAssessment.Verified = false
		out.TargetAssessment.Reason = "A running-model inventory is required to verify the execution target"
	}
	if b.ExecutionTarget != "" && b.ExecutionTarget != "unverified" {
		verified := out.TargetAssessment.Verified
		if updateErr := s.Config.Update(func(c *config.Config) error {
			for i := range c.Backends {
				if c.Backends[i].ID == b.ID {
					c.Backends[i].TargetVerified = verified
					if verified {
						c.Backends[i].TargetSource = "runtime-device-correlation"
					} else if out.TargetAssessment.Status == "mismatch" {
						c.Backends[i].TargetSource = "runtime-device-correlation-mismatch"
					} else {
						c.Backends[i].TargetSource = "runtime-device-correlation-inconclusive"
					}
					out.Backend = c.Backends[i]
					return nil
				}
			}
			return fmt.Errorf("backend %q disappeared during target verification", b.ID)
		}); updateErr != nil {
			out.TargetAssessment.Reason += "; verification result could not be saved: " + updateErr.Error()
		}
	}
	return out, nil
}

// hasBackendAdapter accepts both model lifecycle providers and general
// connector adapters. A connector-only backend may execute its declared
// operations but does not thereby gain model inventory or lifecycle methods.
func (s *Service) hasBackendAdapter(backendType string) bool {
	if _, ok := s.providerAdapter(backendType); ok {
		return true
	}
	return s.ConnectorExecution != nil && s.ConnectorExecution.HasAdapter(backendType)
}

func (s *Service) providerAdapter(provider string) (providers.Adapter, bool) {
	if s.Providers == nil {
		registry, err := providers.NewRegistry(providers.OllamaAdapter{})
		if err != nil {
			return nil, false
		}
		s.Providers = registry
	}
	return s.Providers.Get(provider)
}

func normalizeProviderModelID(adapter providers.Adapter, modelID string) string {
	if normalizer, ok := adapter.(providers.ModelIDNormalizer); ok {
		return normalizer.NormalizeModelID(modelID)
	}
	return modelID
}

func providerModelIDsEqual(adapter providers.Adapter, left, right string) bool {
	return strings.EqualFold(
		normalizeProviderModelID(adapter, left),
		normalizeProviderModelID(adapter, right),
	)
}

func (s *Service) ProviderInfos() []providers.Info {
	if s.Providers == nil {
		registry, _ := providers.NewRegistry(providers.OllamaAdapter{})
		s.Providers = registry
	}
	return s.Providers.List()
}

func (s *Service) ListModels(ctx context.Context, id string) ([]providers.ModelArtifact, error) {
	b, ok := s.GetBackend(id)
	if !ok {
		return nil, fmt.Errorf("backend %q not found", id)
	}
	if !b.Enabled {
		return nil, fmt.Errorf("backend %q is disabled", id)
	}
	// Even read-only provider/model inventory is an interaction with the
	// resource. Only Romy-owned runtimes may be queried.
	if err := requireManagedBackend(s.Config.Snapshot(), id); err != nil {
		return nil, err
	}
	adapter, ok := s.providerAdapter(b.Provider)
	if ok {
		models, err := adapter.ListModels(ctx, b)
		if err == nil {
			s.recordVerifiedCapability(b, "resource.models.list")
		}
		return models, err
	}
	return s.listConnectorModels(ctx, b)
}

// ModelCatalogue builds a live provider-neutral view. Exact artifact digests
// are deduplicated across execution endpoints; names alone are never treated
// as proof that artifacts from different providers are identical.
func (s *Service) ModelCatalogue(ctx context.Context) modelcatalog.Snapshot {
	cfg := s.Config.Snapshot()
	backends := make([]config.Backend, 0, len(cfg.Backends))
	for _, backend := range cfg.Backends {
		if hasManagedRuntime(cfg, backend.ID) {
			backends = append(backends, backend)
		}
	}
	inventories := make(map[string][]providers.ModelArtifact)
	failures := make(map[string]error)
	// The model catalogue contains only resources Romy owns. External
	// registrations remain visible as passive metadata in the connector inventory.
	for _, backend := range backends {
		if !backend.Enabled {
			failures[backend.ID] = errors.New("backend is disabled")
			continue
		}
		backendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		models, err := s.ListModels(backendCtx, backend.ID)
		cancel()
		if err != nil {
			// Intentionally stopped on-demand runtimes (auto_start: false) are
			// not inventory failures; skip emitting connection-refused noise.
			if s.IsManagedRuntimeStopped(backend.ID) {
				inventories[backend.ID] = nil
				continue
			}
			failures[backend.ID] = err
			continue
		}
		inventories[backend.ID] = models
	}
	return modelcatalog.Build(backends, inventories, failures)
}

func (s *Service) InstallModel(id, model string, approved bool) (jobs.Job, error) {
	return s.installModelWithAutoAssign(id, model, "", approved)
}

// InstallModelAndAssign downloads a model into the managed shared store and,
// once verified across all store consumers, automatically assigns it to
// capabilityID (e.g. "coach.advise") so the user does not have to wire it up.
func (s *Service) InstallModelAndAssign(id, model, capabilityID string, approved bool) (jobs.Job, error) {
	return s.installModelWithAutoAssign(id, model, strings.TrimSpace(capabilityID), approved)
}

func (s *Service) installModelWithAutoAssign(id, model, autoAssignCap string, approved bool) (jobs.Job, error) {
	if !approved {
		return jobs.Job{}, errors.New("explicit user approval is required before downloading a model")
	}
	// An install may proceed on explicit approval, but an automatic capability
	// assignment is a configuration change. Fail closed until an external Arena
	// scorecard matches the current hive snapshot.
	if strings.TrimSpace(autoAssignCap) != "" {
		reviewCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := s.RequireFreshArenaScorecard(reviewCtx); err != nil {
			return jobs.Job{}, err
		}
	}
	b, ok := s.GetBackend(id)
	if !ok {
		return jobs.Job{}, fmt.Errorf("backend %q not found", id)
	}
	if err := requireManagedBackend(s.Config.Snapshot(), id); err != nil {
		return jobs.Job{}, err
	}
	if !b.Enabled {
		return jobs.Job{}, fmt.Errorf("backend %q is disabled", id)
	}
	adapter, ok := s.providerAdapter(b.Provider)
	if !ok {
		return jobs.Job{}, fmt.Errorf("provider %q has no installed adapter", b.Provider)
	}
	if err := adapter.ValidateModelID(model); err != nil {
		return jobs.Job{}, err
	}
	binding, err := resolveModelStore(s.Config.Snapshot(), b)
	if err != nil {
		return jobs.Job{}, err
	}
	if binding.ReadOnly {
		return jobs.Job{}, fmt.Errorf("model store %q is read-only; model installation is disabled", binding.ID)
	}

	checkCtx, checkCancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer checkCancel()
	if err := s.verifyModelAbsentFromStore(checkCtx, adapter, b, binding, model); err != nil {
		return jobs.Job{}, err
	}

	consumerIDs := make([]string, 0, len(binding.Consumers))
	for _, consumer := range binding.Consumers {
		consumerIDs = append(consumerIDs, consumer.ID)
	}
	s.pullsMu.Lock()
	if s.closing {
		s.pullsMu.Unlock()
		return jobs.Job{}, errors.New("Romy Core is shutting down; model installation was not started")
	}
	job, err := s.Jobs.CreateModelPull(jobs.Job{
		Type: "model.install", Name: "Download " + model, BackendID: id, Model: model,
		StoreID: binding.ID, StorePath: binding.Path, StoreConsumers: consumerIDs,
		Message: fmt.Sprintf("Queued for coordinated installation in model store %s", binding.ID),
	})
	if err != nil {
		s.pullsMu.Unlock()
		return jobs.Job{}, err
	}
	pullCtx, pullCancel := context.WithTimeout(context.Background(), 24*time.Hour)
	if s.pullCancels == nil {
		s.pullCancels = make(map[string]context.CancelFunc)
	}
	s.pullWG.Add(1)
	s.pullCancels[job.ID] = pullCancel
	s.pullsMu.Unlock()
	go s.runModelPull(pullCtx, job.ID, b, model, adapter, binding, autoAssignCap, pullCancel)
	// Return the provider's canonical identifier while retaining the exact
	// submitted value in persisted job history and assignment records.
	job.Model = normalizeProviderModelID(adapter, model)
	return job, nil
}

func (s *Service) storeCoordinator() *storage.Coordinator {
	s.pullsMu.Lock()
	defer s.pullsMu.Unlock()
	if s.StoreCoordinator == nil {
		s.StoreCoordinator = storage.NewCoordinator()
	}
	return s.StoreCoordinator
}

func (s *Service) managedRuntimeState(backendID string) (string, bool) {
	if s.RuntimeManager == nil {
		return "", false
	}
	snap := s.RuntimeSnapshot()
	for _, st := range snap.Providers {
		if st.BackendID == backendID && st.Management == "managed" {
			return st.State, true
		}
	}
	return "", false
}

// IsManagedRuntimeStopped returns true when backendID is a Romy-managed runtime
// that is intentionally stopped (not running and not crashed/exited).
func (s *Service) IsManagedRuntimeStopped(backendID string) bool {
	state, managed := s.managedRuntimeState(backendID)
	return managed && state == "stopped"
}

func (s *Service) orderedStoreConsumers(target config.Backend, binding modelStoreBinding) []config.Backend {
	out := make([]config.Backend, 0, len(binding.Consumers))
	// Always put the target backend first so any connectivity failure reports it clearly.
	for _, c := range binding.Consumers {
		if c.ID == target.ID {
			out = append(out, c)
			break
		}
	}
	for _, c := range binding.Consumers {
		if c.ID != target.ID {
			out = append(out, c)
		}
	}
	return out
}

func (s *Service) verifyModelAbsentFromStore(ctx context.Context, adapter providers.Adapter, target config.Backend, binding modelStoreBinding, model string) error {
	for _, consumer := range s.orderedStoreConsumers(target, binding) {
		consumerCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		models, err := adapter.ListModels(consumerCtx, consumer)
		cancel()
		if err != nil {
			if state, managed := s.managedRuntimeState(consumer.ID); managed && (state == "stopped" || state == "exited") {
				if consumer.ID == target.ID {
					return fmt.Errorf("compute pipe %q is currently %s; start it in Advanced → Runtimes (or run Setup Wizard) before downloading models", target.ID, state)
				}
				// Offline sibling consumer of the same shared directory; it will
				// read the exact same model store once started.
				continue
			}
			return fmt.Errorf("cannot verify shared model store %q through backend %q: %w", binding.ID, consumer.ID, err)
		}
		for _, installed := range models {
			if providerModelIDsEqual(adapter, installed.Name, model) || providerModelIDsEqual(adapter, installed.Model, model) {
				return fmt.Errorf("model %q is already installed in shared store %q (visible through backend %q)", model, binding.ID, consumer.ID)
			}
		}
	}
	return nil
}

func (s *Service) runModelPull(ctx context.Context, jobID string, b config.Backend, model string, adapter providers.Adapter, binding modelStoreBinding, autoAssignCap string, cancel context.CancelFunc) {
	defer s.pullWG.Done()
	defer cancel()
	defer func() {
		s.pullsMu.Lock()
		delete(s.pullCancels, jobID)
		s.pullsMu.Unlock()
	}()

	_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
		j.Status = "queued"
		j.Message = fmt.Sprintf("Waiting for exclusive access to shared model store %s", binding.ID)
	})
	release, err := s.storeCoordinator().Acquire(ctx, binding.Key)
	if err != nil {
		_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
			if errors.Is(err, context.Canceled) {
				j.Status = "cancelled"
				j.Message = "Model download cancelled while waiting for the shared model store"
			} else {
				j.Status = "failed"
				j.Error = err.Error()
				j.Message = "Could not acquire the shared model store"
			}
			j.FinishedAt = time.Now().UTC()
		})
		return
	}
	defer release()

	// The store may have changed while this job waited. Recheck under the
	// exclusive lock before issuing a provider mutation.
	if err := s.verifyModelAbsentFromStore(ctx, adapter, b, binding, model); err != nil {
		_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
			j.Status = "failed"
			j.Error = err.Error()
			j.Message = "Model already exists or store inventory could not be verified; no pull was started"
			j.FinishedAt = time.Now().UTC()
		})
		return
	}

	_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
		j.Status = "running"
		j.Message = "Shared model store locked; provider download started"
		j.StartedAt = time.Now().UTC()
	})
	lastPersist := time.Time{}
	lastPersistPercent := -1
	progressTracker := newPullProgressTracker()
	err = adapter.Pull(ctx, b, model, func(ev providers.PullProgress) {
		now := time.Now()
		bytesCompleted, bytesTotal := progressTracker.Observe(ev)
		progress := 0.0
		percent := -1
		if bytesTotal > 0 {
			progress = float64(bytesCompleted) / float64(bytesTotal) * 100
			if progress > 100 {
				progress = 100
			}
			percent = int(progress)
		}
		if strings.EqualFold(ev.Status, "success") && bytesTotal > 0 {
			bytesCompleted = bytesTotal
			progress = 100
			percent = 100
		}
		shouldPersist := now.Sub(lastPersist) >= 500*time.Millisecond ||
			(percent >= 0 && percent > lastPersistPercent) || strings.EqualFold(ev.Status, "success")
		if !shouldPersist {
			return
		}
		_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
			if bytesTotal > 0 {
				j.Progress = progress
				j.BytesCompleted = bytesCompleted
				j.BytesTotal = bytesTotal
			}
			j.Message = ev.Status
		})
		lastPersist = now
		if percent >= 0 {
			lastPersistPercent = percent
		}
	})
	if err != nil {
		_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
			if errors.Is(err, context.Canceled) {
				j.Status = "cancelled"
				j.Error = ""
				j.Message = "Model download cancelled by user"
			} else {
				j.Status = "failed"
				j.Error = err.Error()
				j.Message = "Model download failed"
			}
			j.FinishedAt = time.Now().UTC()
		})
		return
	}

	// Every active endpoint consuming this physical store must see the
	// completed provider-managed artifact before Romy records success.
	for _, consumer := range s.orderedStoreConsumers(b, binding) {
		verifyCtx, verifyCancel := context.WithTimeout(ctx, 30*time.Second)
		models, verifyErr := adapter.ListModels(verifyCtx, consumer)
		verifyCancel()
		if verifyErr != nil && consumer.ID != b.ID {
			if state, managed := s.managedRuntimeState(consumer.ID); managed && (state == "stopped" || state == "exited") {
				continue
			}
		}
		if verifyErr == nil {
			found := false
			for _, installed := range models {
				if providerModelIDsEqual(adapter, installed.Name, model) || providerModelIDsEqual(adapter, installed.Model, model) {
					found = true
					break
				}
			}
			if !found {
				verifyErr = fmt.Errorf("model %q is not visible in backend %q inventory", model, consumer.ID)
			}
		}
		if verifyErr != nil {
			_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
				j.Status = "failed"
				j.Error = fmt.Sprintf("provider pull completed, but shared-store verification failed on %s: %v", consumer.ID, verifyErr)
				j.Message = "Download completed but shared-store consumer verification failed"
				j.FinishedAt = time.Now().UTC()
			})
			return
		}
	}
	assignedNote := ""
	if autoAssignCap != "" {
		if _, ok := capabilities.Get(autoAssignCap); ok {
			// Recheck at the point of mutation as well as before the pull starts.
			// Hardware, pipes, model inventory or existing assignments may have
			// changed while the download was running.
			reviewCtx, reviewCancel := context.WithTimeout(ctx, 75*time.Second)
			reviewErr := s.RequireFreshArenaScorecard(reviewCtx)
			reviewCancel()
			if reviewErr != nil {
				assignedNote = fmt.Sprintf("; automatic assignment withheld because Arena review is missing or stale: %v", reviewErr)
			} else {
				canonicalModel := normalizeProviderModelID(adapter, model)
				if err := s.Config.Update(func(c *config.Config) error {
					c.Assignments[autoAssignCap] = config.Assignment{
						BackendID: b.ID,
						Model:     canonicalModel,
						UpdatedAt: time.Now().UTC(),
						Source:    "coach-wizard",
					}
					return nil
				}); err == nil {
					assignedNote = fmt.Sprintf(" and auto-assigned to %s using the current reviewed hive scorecard", autoAssignCap)
				} else {
					assignedNote = fmt.Sprintf("; model installed, but automatic assignment failed: %v", err)
				}
			}
		}
	}
	_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
		j.Status = "succeeded"
		j.Progress = 100
		j.Message = fmt.Sprintf("Model installed once in store %s and verified through %d backend endpoint(s)%s", binding.ID, len(binding.Consumers), assignedNote)
		j.FinishedAt = time.Now().UTC()
	})
}

// CancelJob requests cancellation of a supported long-running job. The job is
// left in cancelling until the provider request has actually stopped.
func (s *Service) CancelJob(jobID string) error {
	job, ok := s.Jobs.Get(jobID)
	if !ok {
		return fmt.Errorf("job %q not found", jobID)
	}
	if job.Type != "model.install" && job.Type != "model.import" && job.Type != "catalog.install" && job.Type != "knowledge.crawl" && job.Type != "knowledge.vision" && job.Type != "agent.run" {
		return fmt.Errorf("cancellation is not yet supported for job type %q", job.Type)
	}
	if job.Status != "queued" && job.Status != "running" {
		return fmt.Errorf("job %q is not active (status: %s)", jobID, job.Status)
	}
	s.pullsMu.Lock()
	cancel := s.pullCancels[jobID]
	s.pullsMu.Unlock()
	if cancel == nil {
		return fmt.Errorf("job %q has no active cancellation handle", jobID)
	}
	if err := s.Jobs.Update(jobID, func(j *jobs.Job) {
		j.Status = "cancelling"
		j.Message = "Cancellation requested"
	}); err != nil {
		return err
	}
	cancel()
	return nil
}

func (s *Service) DeleteModel(id, model string, approved bool) error {
	return s.DeleteModelContext(context.Background(), id, model, approved)
}

func (s *Service) DeleteModelContext(ctx context.Context, id, model string, approved bool) error {
	if !approved {
		return errors.New("explicit user approval is required before deleting a model")
	}
	b, ok := s.GetBackend(id)
	if !ok {
		return fmt.Errorf("backend %q not found", id)
	}
	if err := requireManagedBackend(s.Config.Snapshot(), id); err != nil {
		return err
	}
	if !b.Enabled {
		return fmt.Errorf("backend %q is disabled", id)
	}
	adapter, ok := s.providerAdapter(b.Provider)
	if !ok {
		return fmt.Errorf("provider %q has no installed adapter", b.Provider)
	}
	if err := adapter.ValidateModelID(model); err != nil {
		return err
	}
	binding, err := resolveModelStore(s.Config.Snapshot(), b)
	if err != nil {
		return err
	}
	if binding.ReadOnly {
		return fmt.Errorf("model store %q is read-only; model deletion is disabled", binding.ID)
	}
	if s.Jobs.HasActiveStoreModelPull(binding.ID, model) || (binding.ID == "backend:"+id && s.Jobs.HasActiveModelPull(id, model)) {
		return fmt.Errorf("model %q has an active or queued download in store %q", model, binding.ID)
	}
	if capID, assignment, assigned := assignedConsumerModel(s.Config.Snapshot(), binding, model, adapter); assigned {
		return fmt.Errorf("model is assigned to %s through backend %s; reassign that function before deleting it", capID, assignment.BackendID)
	}

	release, err := s.storeCoordinator().Acquire(ctx, binding.Key)
	if err != nil {
		return fmt.Errorf("wait for model store %q: %w", binding.ID, err)
	}
	defer release()
	// Recheck after entering the critical section so a queued install cannot
	// race with a deletion request for the same artifact.
	if s.Jobs.HasActiveStoreModelPull(binding.ID, model) || (binding.ID == "backend:"+id && s.Jobs.HasActiveModelPull(id, model)) {
		return fmt.Errorf("model %q has an active or queued download in store %q", model, binding.ID)
	}
	// Assignment creation uses the same store lock. Recheck while holding it
	// so a concurrent assignment cannot race a deletion.
	if capID, assignment, assigned := assignedConsumerModel(s.Config.Snapshot(), binding, model, adapter); assigned {
		return fmt.Errorf("model is assigned to %s through backend %s; reassign that function before deleting it", capID, assignment.BackendID)
	}
	for _, consumer := range binding.Consumers {
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		running, runErr := adapter.RunningModels(checkCtx, consumer)
		cancel()
		if runErr != nil {
			return fmt.Errorf("cannot verify runtime residency before deleting %q through backend %s: %w", model, consumer.ID, runErr)
		}
		for _, loaded := range running {
			if providerModelIDsEqual(adapter, loaded.Name, model) || providerModelIDsEqual(adapter, loaded.Model, model) {
				return fmt.Errorf("model %q is currently loaded by backend %s; unload it before deleting the shared artifact", model, consumer.ID)
			}
		}
	}
	deleteCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := adapter.Delete(deleteCtx, b, model); err != nil {
		return err
	}
	for _, consumer := range binding.Consumers {
		verifyCtx, verifyCancel := context.WithTimeout(ctx, 20*time.Second)
		models, verifyErr := adapter.ListModels(verifyCtx, consumer)
		verifyCancel()
		if verifyErr != nil {
			return fmt.Errorf("model deletion was accepted, but inventory verification failed through backend %s: %w", consumer.ID, verifyErr)
		}
		for _, installed := range models {
			if providerModelIDsEqual(adapter, installed.Name, model) || providerModelIDsEqual(adapter, installed.Model, model) {
				return fmt.Errorf("model deletion was accepted, but %q remains visible through backend %s", model, consumer.ID)
			}
		}
	}
	return nil
}

func assignedConsumerModel(cfg config.Config, binding modelStoreBinding, model string, adapter providers.Adapter) (string, config.Assignment, bool) {
	consumerIDs := make(map[string]bool, len(binding.Consumers))
	for _, consumer := range binding.Consumers {
		consumerIDs[consumer.ID] = true
	}
	for capabilityID, assignment := range cfg.Assignments {
		if consumerIDs[assignment.BackendID] && providerModelIDsEqual(adapter, assignment.Model, model) {
			return capabilityID, assignment, true
		}
	}
	return "", config.Assignment{}, false
}

func (s *Service) Assign(capabilityID, backendID, model string) error {
	capability, ok := capabilities.Get(capabilityID)
	if !ok {
		return fmt.Errorf("unknown Romy function %q", capabilityID)
	}
	b, ok := s.GetBackend(backendID)
	if !ok {
		return fmt.Errorf("backend %q not found", backendID)
	}
	if err := requireManagedBackend(s.Config.Snapshot(), backendID); err != nil {
		return err
	}
	if !b.Enabled {
		return fmt.Errorf("backend %q is disabled", backendID)
	}
	adapter, ok := s.providerAdapter(b.Provider)
	if !ok {
		return fmt.Errorf("provider %q has no installed adapter", b.Provider)
	}
	providerInfo := adapter.Info()
	availableModalities := make(map[string]bool, len(providerInfo.Modalities))
	for _, modality := range providerInfo.Modalities {
		availableModalities[strings.ToLower(modality)] = true
	}
	for _, required := range capability.Modalities {
		if !availableModalities[strings.ToLower(required)] {
			return fmt.Errorf("provider %q does not advertise required %q modality for %s", b.Provider, required, capabilityID)
		}
	}
	if err := adapter.ValidateModelID(model); err != nil {
		return err
	}
	binding, err := resolveModelStore(s.Config.Snapshot(), b)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	release, err := s.storeCoordinator().Acquire(ctx, binding.Key)
	if err != nil {
		return fmt.Errorf("wait for model store %q before assigning model: %w", binding.ID, err)
	}
	defer release()
	models, err := adapter.ListModels(ctx, b)
	if err != nil {
		return fmt.Errorf("cannot verify installed models on %s: %w", b.Name, err)
	}
	found := false
	for _, m := range models {
		if providerModelIDsEqual(adapter, m.Name, model) || providerModelIDsEqual(adapter, m.Model, model) {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("model %q is not installed on backend %q", model, b.Name)
	}
	return s.Config.Update(func(c *config.Config) error {
		c.Assignments[capabilityID] = config.Assignment{BackendID: backendID, Model: model, UpdatedAt: time.Now().UTC(), Source: "user-configured"}
		return nil
	})
}

func (s *Service) ClearAssignment(capabilityID string) error {
	if _, ok := capabilities.Get(capabilityID); !ok {
		return fmt.Errorf("unknown Romy function %q", capabilityID)
	}
	return s.Config.Update(func(c *config.Config) error { delete(c.Assignments, capabilityID); return nil })
}

func (s *Service) Hardware(ctx context.Context) hardware.Report { return hardware.Discover(ctx) }
func (s *Service) Capabilities() []capabilities.Capability      { return capabilities.All() }

// SearchCatalog searches the official Ollama Library website. Ollama currently
// documents model pulls through the local API, not a stable public catalogue API;
// this HTML adapter is deliberately isolated and may need adjustment if the site changes.
type CatalogResult struct {
	Name                 string   `json:"name"`
	URL                  string   `json:"url"`
	Summary              string   `json:"summary,omitempty"`
	Source               string   `json:"source"`
	Supported            bool     `json:"supported"`
	TierColor            string   `json:"tier_color,omitempty"`     // green, orange, red
	Compatibility        string   `json:"compatibility,omitempty"`  // all pipes, some pipes, won't run here
	CompatiblePipesCount int      `json:"compatible_pipes_count,omitempty"`
	TotalPipesCount      int      `json:"total_pipes_count,omitempty"`
	CompatiblePipeLabels []string `json:"compatible_pipe_labels,omitempty"`
	BestPipeLabel        string   `json:"best_pipe_label,omitempty"`
	EstimatedBytes       uint64   `json:"estimated_bytes,omitempty"`
	ParamLabel           string   `json:"param_label,omitempty"`
	AlreadyInstalled     bool     `json:"already_installed,omitempty"`
	Reason               string   `json:"reason,omitempty"`
}

func ollamaCatalogURL(query string) string {
	query = strings.TrimSpace(query)
	if query == "" {
		return "https://ollama.com/library"
	}
	return "https://ollama.com/search?q=" + url.QueryEscape(query)
}

var catalogAnchorRE = regexp.MustCompile(`(?is)<a[^>]+href=["'](/library/[^"'?#]+)["'][^>]*>(.*?)</a>`)
var htmlTagRE = regexp.MustCompile(`(?s)<[^>]*>`)

func (s *Service) SearchCatalog(ctx context.Context, query string) ([]CatalogResult, error) {
	query = strings.TrimSpace(query)
	// An empty query browses the Ollama Library's default featured/popular
	// listing. A non-empty query uses the search page. This keeps the
	// catalogue useful before the user types while preserving explicit search.
	u := ollamaCatalogURL(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Romy/0.1 (Ollama Library catalog lookup)")
	resp, err := s.OutboundHTTPClient(12 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("search Ollama Library: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Ollama Library returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}

	// Grade every search result against this machine's real hardware BEFORE the
	// user ever clicks Download so oversized models are flagged upfront.
	hwReport := s.Hardware(ctx)
	profile := advisor.BuildHardwareProfile(hwReport)
	_, installedSet := s.collectLivePipes(ctx)
	adapters := s.availableAdapterMap()

	matches := catalogAnchorRE.FindAllSubmatch(body, -1)
	seen := map[string]bool{}
	out := make([]CatalogResult, 0, len(matches))
	for _, match := range matches {
		path := string(match[1])
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) != 2 || parts[0] != "library" {
			continue
		}
		name := parts[1]
		if seen[name] {
			continue
		}
		seen[name] = true
		summary := html.UnescapeString(strings.TrimSpace(htmlTagRE.ReplaceAllString(string(match[2]), " ")))
		summary = strings.Join(strings.Fields(summary), " ")
		if len(summary) > 360 {
			summary = summary[:360] + "…"
		}
		estBytes, paramLbl := advisor.EstimateOllamaModelWeight(name, summary)
		dyn := advisor.SynthesizeOllamaCatalogItem(name, estBytes)
		fit := advisor.EvaluateCatalogItem(dyn, profile, installedSet, adapters)
		compatLabel := "Won't run here"
		if fit.TierColor == "green" {
			if fit.TotalPipesCount > 1 {
				compatLabel = fmt.Sprintf("All %d pipes", fit.TotalPipesCount)
			} else {
				compatLabel = "Ready"
			}
		} else if fit.TierColor == "orange" {
			if fit.TotalPipesCount > 1 {
				compatLabel = fmt.Sprintf("%d of %d pipes", fit.CompatiblePipesCount, fit.TotalPipesCount)
			} else {
				compatLabel = "Tight fit"
			}
		}
		out = append(out, CatalogResult{
			Name:             name,
			URL:              "https://ollama.com" + path,
			Summary:          summary,
			Source:           "Ollama Library website",
			Supported:            fit.Selectable,
			TierColor:            fit.TierColor,
			Compatibility:        compatLabel,
			CompatiblePipesCount: fit.CompatiblePipesCount,
			TotalPipesCount:      fit.TotalPipesCount,
			CompatiblePipeLabels: append([]string(nil), fit.CompatiblePipeLabels...),
			BestPipeLabel:        fit.BestPipeLabel,
			EstimatedBytes:       estBytes,
			ParamLabel:           paramLbl,
			AlreadyInstalled:     fit.AlreadyInstalled,
			Reason:               fit.Reason,
		})
	}
	return out, nil
}

func LegacyConfigPath() string {
	if v := strings.TrimSpace(os.Getenv("ROMY_LEGACY_SETTINGS")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "romy-studio-chunks", "studio_settings.json")
}

func (s *Service) Storage() config.StorageSettings {
	return s.Config.Snapshot().Storage
}

func (s *Service) StorageDiagnostics() storage.Diagnostics {
	return storage.Inspect(s.Storage())
}

// UpdateStorage stores user-selected paths but intentionally does not create,
// move, copy, or delete user data. Directory provisioning is a separate,
// explicit setup action that can verify mounted volumes first.
func (s *Service) UpdateStorage(settings config.StorageSettings) error {
	normalized, err := config.NormalizeStorageSettings(settings)
	if err != nil {
		return err
	}
	return s.Config.Update(func(c *config.Config) error {
		c.Storage = normalized
		return nil
	})
}

func (s *Service) ModelStorage() config.ModelStorageSettings {
	return s.Config.Snapshot().ModelStorage
}

func (s *Service) ModelStorageDiagnostics() storage.ModelStorageDiagnostics {
	return storage.InspectModelStorage(s.ModelStorage())
}

// UpdateModelStorage persists selected paths only. It deliberately does not
// create directories, move files, alter provider services or change model stores.
func (s *Service) UpdateModelStorage(settings config.ModelStorageSettings) error {
	normalized, err := config.NormalizeModelStorageSettings(settings)
	if err != nil {
		return err
	}
	return s.Config.Update(func(c *config.Config) error {
		c.ModelStorage = normalized
		return nil
	})
}

// PrepareModelStorage creates the configured root and enabled writable store
// directories only after explicit approval. Existing files are left untouched.
func (s *Service) PrepareModelStorage(approved bool) ([]string, error) {
	created, err := storage.PrepareModelStorage(s.ModelStorage(), approved)
	if err != nil {
		return nil, err
	}
	s.recordPreparedStoreOwnership()
	return created, nil
}

// SetModelStorageRoot moves managed provider path references under the new root
// but does not move any files. User-configured external stores remain unchanged.
func (s *Service) SetModelStorageRoot(path string) error {
	settings := s.ModelStorage()
	settings.Root.Path = path
	for i := range settings.Stores {
		if settings.Stores[i].Managed {
			settings.Stores[i].Path = ""
		}
	}
	return s.UpdateModelStorage(settings)
}

func (s *Service) AddModelStore(store config.ProviderModelStore) error {
	settings := s.ModelStorage()
	settings.Stores = append(settings.Stores, store)
	return s.UpdateModelStorage(settings)
}

func (s *Service) RemoveModelStore(id string) error {
	settings := s.ModelStorage()
	for i, store := range settings.Stores {
		if store.ID == id {
			settings.Stores = append(settings.Stores[:i], settings.Stores[i+1:]...)
			return s.UpdateModelStorage(settings)
		}
	}
	return fmt.Errorf("model store %q not found", id)
}
