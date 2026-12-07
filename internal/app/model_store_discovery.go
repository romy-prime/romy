package app

import (
	"context"
	"fmt"
	"net/http"
	"romy/internal/connectors"
	"sort"
	"strings"
	"time"

	"romy/internal/runtimes"
	"romy/internal/storage"
)

type BackendStoreDiscovery struct {
	BackendID           string                         `json:"backend_id"`
	Provider            string                         `json:"provider"`
	BaseURL             string                         `json:"base_url"`
	Management          string                         `json:"management"`
	RuntimeState        string                         `json:"runtime_state"`
	PID                 int                            `json:"pid,omitempty"`
	Path                string                         `json:"path,omitempty"`
	PathSource          string                         `json:"path_source"`
	ConfiguredStore     string                         `json:"configured_store,omitempty"`
	Identity            *storage.PhysicalStoreIdentity `json:"identity,omitempty"`
	Consumers           []string                       `json:"consumers,omitempty"`
	Shared              bool                           `json:"shared"`
	ProcessInspection   string                         `json:"process_inspection,omitempty"`
	ProviderLockStatus  string                         `json:"provider_lock_status,omitempty"`
	ProviderLockVersion string                         `json:"provider_lock_version,omitempty"`
	Warning             string                         `json:"warning,omitempty"`
}

type ModelStoreGroup struct {
	Provider  string                        `json:"provider"`
	StoreID   string                        `json:"store_id,omitempty"`
	Path      string                        `json:"path"`
	Identity  storage.PhysicalStoreIdentity `json:"identity"`
	Consumers []string                      `json:"consumers"`
	Shared    bool                          `json:"shared"`
}

type ModelStoreDiscovery struct {
	Backends []BackendStoreDiscovery `json:"backends"`
	Stores   []ModelStoreGroup       `json:"stores"`
	Warnings []string                `json:"warnings,omitempty"`
}

// DiscoverModelStores reports external registrations without querying them and
// resolves store identity only for provider runtimes managed by Romy.
func (s *Service) DiscoverModelStores(ctx context.Context) ModelStoreDiscovery {
	cfg := s.Config.Snapshot()
	runtimeSnapshot := s.RuntimeSnapshot()
	statuses := make(map[string]runtimes.ProviderStatus, len(runtimeSnapshot.Providers))
	for _, status := range runtimeSnapshot.Providers {
		statuses[status.BackendID] = status
	}
	result := ModelStoreDiscovery{
		Backends: make([]BackendStoreDiscovery, 0),
		Stores:   make([]ModelStoreGroup, 0),
		Warnings: make([]string, 0),
	}
	groups := make(map[string]*ModelStoreGroup)

	for _, backend := range cfg.Backends {
		if !backend.Enabled || strings.TrimSpace(backend.Provider) == "" {
			continue
		}
		info := BackendStoreDiscovery{
			BackendID: backend.ID, Provider: backend.Provider, BaseURL: backend.BaseURL,
			Management: "external", RuntimeState: "external", Consumers: []string{},
			PathSource: "not-inspected",
		}
		if status, ok := statuses[backend.ID]; ok {
			info.Management, info.RuntimeState, info.PID = status.Management, status.State, status.PID
		}

		// External service registrations are acknowledged only. Romy does not
		// query the service, inspect its process, resolve its store or count it
		// as a consumer of Romy's managed model stores.
		if !hasManagedRuntime(cfg, backend.ID) {
			info.Management = "external"
			info.RuntimeState = "external"
			result.Backends = append(result.Backends, info)
			continue
		}
		info.Management = "managed"
		if info.RuntimeState == "external" {
			info.RuntimeState = "unknown"
		}

		path, source, pathErr := backendStorePath(cfg, backend)
		if strings.EqualFold(backend.Provider, "ollama") {
			process, processErr := storage.DiscoverTCPListenerProcess("/proc", backend.BaseURL)
			if processErr != nil {
				info.ProcessInspection = processErr.Error()
				if path != "" {
					info.Warning = appendWarning(info.Warning, "effective managed model path could not be independently confirmed from the listener process")
				}
			} else {
				info.PID = process.PID
				livePath, liveSource, liveErr := ollamaListenerStorePath(process.Environment)
				if liveErr != nil {
					info.ProcessInspection = liveErr.Error()
					info.Warning = appendWarning(info.Warning, "managed listener was found but its effective Ollama model directory could not be established")
				} else {
					info.ProcessInspection = "managed listener process environment inspected"
					expectedPath, expectedSource, expectedErr := configuredModelStorePath(cfg, backend)
					if expectedErr == nil && expectedPath != "" {
						expectedIdentity, expectedIdentityErr := storage.IdentifyPhysicalStore(backend.Provider, expectedPath)
						liveIdentity, liveIdentifyErr := storage.IdentifyPhysicalStore(backend.Provider, livePath)
						if expectedIdentityErr == nil && liveIdentifyErr == nil && expectedIdentity.Key != liveIdentity.Key {
							info.Warning = appendWarning(info.Warning, "live managed listener model directory differs from configured "+expectedSource+" path; live process path is authoritative")
						}
					}
					path, source, pathErr = livePath, liveSource, nil
				}
			}
			if info.RuntimeState == "running" {
				lockStatus, lockVersion, lockErr := inspectOllamaProviderLock(ctx, backend.BaseURL)
				info.ProviderLockStatus, info.ProviderLockVersion = lockStatus, lockVersion
				if lockErr != nil {
					info.Warning = appendWarning(info.Warning, "provider-level shared-store lock could not be verified: "+lockErr.Error())
				} else if lockStatus != "verified" {
					info.Warning = appendWarning(info.Warning, "provider-level shared-store lock patch is not detected; direct Ollama API mutations can bypass Romy's Core coordinator")
				}
			} else {
				info.ProviderLockStatus = "not-checked-managed-runtime-not-running"
			}
		}

		if path == "" && pathErr == nil {
			matches := enabledProviderStores(cfg, backend.Provider)
			switch len(matches) {
			case 0:
				info.Warning = appendWarning(info.Warning, "no managed model-store path is configured for this provider")
			case 1:
				path, pathErr = canonicalModelStorePath(matches[0].Path)
				if pathErr == nil {
					source = "configured-managed-provider-store"
					info.ConfiguredStore = matches[0].ID
				}
			default:
				info.Warning = appendWarning(info.Warning, fmt.Sprintf("%d enabled %s stores are configured; managed runtime mapping is ambiguous", len(matches), backend.Provider))
			}
		}
		if pathErr != nil {
			info.Warning = appendWarning(info.Warning, pathErr.Error())
		}
		if path != "" && pathErr == nil {
			identity, identifyErr := storage.IdentifyPhysicalStore(backend.Provider, path)
			if identifyErr != nil {
				info.Warning = appendWarning(info.Warning, identifyErr.Error())
			} else {
				info.Path = identity.CanonicalPath
				info.PathSource = source
				info.Identity = &identity
				if identity.Source != "filesystem-object" {
					info.Warning = appendWarning(info.Warning, "store identity is path-based because the directory does not yet exist or filesystem identity is unavailable")
				}
				key := identity.Key
				group := groups[key]
				if group == nil {
					group = &ModelStoreGroup{Provider: strings.ToLower(backend.Provider), Path: identity.CanonicalPath, Identity: identity, Consumers: []string{}}
					for _, store := range cfg.ModelStorage.Stores {
						if store.Enabled && strings.EqualFold(store.Provider, backend.Provider) {
							storePath, storeErr := canonicalModelStorePath(store.Path)
							if storeErr == nil && storePath == identity.CanonicalPath {
								group.StoreID = store.ID
								break
							}
						}
					}
					groups[key] = group
				}
				group.Consumers = append(group.Consumers, backend.ID)
			}
		}
		result.Backends = append(result.Backends, info)
	}

	for _, group := range groups {
		sort.Strings(group.Consumers)
		group.Shared = len(group.Consumers) > 1
		for i := range result.Backends {
			if result.Backends[i].Identity != nil && result.Backends[i].Identity.Key == group.Identity.Key {
				result.Backends[i].Consumers = append([]string{}, group.Consumers...)
				result.Backends[i].Shared = group.Shared
			}
		}
		result.Stores = append(result.Stores, *group)
	}
	sort.Slice(result.Backends, func(i, j int) bool { return result.Backends[i].BackendID < result.Backends[j].BackendID })
	sort.Slice(result.Stores, func(i, j int) bool { return result.Stores[i].Path < result.Stores[j].Path })
	for _, backend := range result.Backends {
		if backend.Warning != "" {
			result.Warnings = append(result.Warnings, backend.BackendID+": "+backend.Warning)
		}
	}
	return result
}

func inspectOllamaProviderLock(parent context.Context, rawBaseURL string) (status, version string, err error) {
	operation, err := connectors.BuiltinEndpointRegistry().Resolve(
		"ollama", "connector.version",
	)
	if err != nil || len(operation.Bindings) != 1 {
		return "unavailable", "", fmt.Errorf("Ollama version endpoint binding is unavailable")
	}
	binding := operation.Bindings[0]
	if binding.Protocol != "http-json" || binding.Method != http.MethodGet {
		return "unavailable", "", fmt.Errorf("unsupported Ollama version endpoint binding")
	}
	target, err := connectors.ResolveBindingURL(rawBaseURL, binding)
	if err != nil {
		return "unavailable", "", err
	}
	ctx, cancel := context.WithTimeout(parent, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, binding.Method, target, nil)
	if err != nil {
		return "unavailable", "", err
	}

	client := &http.Client{Timeout: 1500 * time.Millisecond}
	response, err := client.Do(req)
	if err != nil {
		return "unreachable", "", err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "unavailable", "", fmt.Errorf("Ollama version endpoint returned %s", response.Status)
	}
	if value := strings.TrimSpace(response.Header.Get("X-Romy-Model-Store-Lock")); value != "" {
		switch value {
		case "flock-v1", "flock-directory-v1":
			return "verified", value, nil
		}
		return "unknown-version", value, nil
	}
	return "not-detected", "", nil
}

func appendWarning(existing, next string) string {
	if strings.TrimSpace(next) == "" {
		return existing
	}
	if existing == "" {
		return next
	}
	return existing + "; " + next
}
