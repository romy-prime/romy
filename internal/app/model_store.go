package app

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"romy/internal/config"
	"romy/internal/runtimes"
	"romy/internal/storage"
)

type modelStoreBinding struct {
	ID        string
	Path      string
	Key       string
	ReadOnly  bool
	Consumers []config.Backend
	Shared    bool
	Source    string
	Identity  storage.PhysicalStoreIdentity
}

// resolveModelStore resolves stores only for provider runtimes explicitly
// managed by Romy. External registrations remain isolated endpoint records.
func resolveModelStore(cfg config.Config, backend config.Backend) (modelStoreBinding, error) {
	provider := strings.ToLower(strings.TrimSpace(backend.Provider))
	if provider == "" {
		return modelStoreBinding{}, fmt.Errorf("backend %q has no provider identity", backend.ID)
	}
	if !hasManagedRuntime(cfg, backend.ID) {
		return modelStoreBinding{
			ID:        "backend:" + backend.ID,
			Key:       provider + "\x00backend:" + backend.ID,
			Consumers: []config.Backend{backend},
			Source:    "external-backend-not-inspected",
		}, nil
	}
	path, source, err := backendStorePath(cfg, backend)
	if err != nil {
		return modelStoreBinding{}, err
	}
	var selected *config.ProviderModelStore
	if path != "" {
		for i := range cfg.ModelStorage.Stores {
			store := &cfg.ModelStorage.Stores[i]
			if !store.Enabled || !strings.EqualFold(store.Provider, provider) {
				continue
			}
			storePath, pathErr := canonicalModelStorePath(store.Path)
			if pathErr == nil && storePath == path {
				selected = store
				break
			}
		}
	} else {
		matches := enabledProviderStores(cfg, provider)
		switch len(matches) {
		case 0:
			// Store identity remains endpoint-local until positively discovered.
		case 1:
			// A configured provider store is only a fallback for an endpoint
			// whose runtime lifecycle is explicitly owned by Romy.
			selected = matches[0]
			path, err = canonicalModelStorePath(selected.Path)
			if err != nil {
				return modelStoreBinding{}, err
			}
			source = "configured-provider-store"
		default:
			return modelStoreBinding{}, fmt.Errorf("backend %q has %d enabled %s stores and no effective model path; configure a backend storage_path or runtime OLLAMA_MODELS", backend.ID, len(matches), provider)
		}
	}

	binding := modelStoreBinding{Path: path, Source: source}
	if selected != nil {
		binding.ID = selected.ID
		binding.ReadOnly = selected.ReadOnly
	} else if path != "" {
		binding.ID = provider + "-custom"
	} else {
		binding.ID = "backend:" + backend.ID
	}
	if path == "" {
		binding.Key = provider + "\x00backend:" + backend.ID
	} else {
		identity, identifyErr := storage.IdentifyPhysicalStore(provider, path)
		if identifyErr != nil {
			return modelStoreBinding{}, identifyErr
		}
		binding.Identity = identity
		binding.Path = identity.CanonicalPath
		binding.Key = identity.Key
	}

	for _, candidate := range cfg.Backends {
		if !candidate.Enabled || !hasManagedRuntime(cfg, candidate.ID) || !strings.EqualFold(candidate.Provider, provider) {
			continue
		}
		candidateBinding, bindErr := resolveModelStoreSingle(cfg, candidate)
		if bindErr == nil && candidateBinding.Key == binding.Key {
			binding.Consumers = append(binding.Consumers, candidate)
		}
	}
	if len(binding.Consumers) == 0 {
		binding.Consumers = []config.Backend{backend}
	}
	sort.Slice(binding.Consumers, func(i, j int) bool { return binding.Consumers[i].ID < binding.Consumers[j].ID })
	binding.Shared = len(binding.Consumers) > 1
	return binding, nil
}

func resolveModelStoreSingle(cfg config.Config, backend config.Backend) (modelStoreBinding, error) {
	provider := strings.ToLower(strings.TrimSpace(backend.Provider))
	if !hasManagedRuntime(cfg, backend.ID) {
		return modelStoreBinding{
			ID:     "backend:" + backend.ID,
			Key:    provider + "\x00backend:" + backend.ID,
			Source: "external-backend-not-inspected",
		}, nil
	}
	path, source, err := backendStorePath(cfg, backend)
	if err != nil {
		return modelStoreBinding{}, err
	}
	if path == "" {
		matches := enabledProviderStores(cfg, provider)
		if len(matches) == 1 {
			path, err = canonicalModelStorePath(matches[0].Path)
			if err != nil {
				return modelStoreBinding{}, err
			}
		} else if len(matches) > 1 {
			return modelStoreBinding{}, fmt.Errorf("ambiguous provider stores")
		}
	}
	if path == "" {
		return modelStoreBinding{ID: "backend:" + backend.ID, Key: provider + "\x00backend:" + backend.ID, Source: source}, nil
	}
	identity, err := storage.IdentifyPhysicalStore(provider, path)
	if err != nil {
		return modelStoreBinding{}, err
	}
	id := provider + "-custom"
	for _, store := range cfg.ModelStorage.Stores {
		if store.Enabled && strings.EqualFold(store.Provider, provider) {
			storePath, pathErr := canonicalModelStorePath(store.Path)
			if pathErr == nil && storePath == identity.CanonicalPath {
				id = store.ID
				break
			}
		}
	}
	return modelStoreBinding{ID: id, Path: identity.CanonicalPath, Key: identity.Key, Source: source, Identity: identity}, nil
}

func hasManagedRuntime(cfg config.Config, backendID string) bool {
	for _, runtime := range cfg.Runtime.Providers {
		if runtime.BackendID == backendID && strings.EqualFold(runtime.Management, "managed") {
			return true
		}
	}
	return false
}

func enabledProviderStores(cfg config.Config, provider string) []*config.ProviderModelStore {
	matches := make([]*config.ProviderModelStore, 0, 1)
	for i := range cfg.ModelStorage.Stores {
		store := &cfg.ModelStorage.Stores[i]
		if store.Enabled && strings.EqualFold(store.Provider, provider) {
			matches = append(matches, store)
		}
	}
	return matches
}

// backendStorePath resolves a path only from configuration owned by a
// Romy-managed runtime. External registrations are never inspected or mapped.
func backendStorePath(cfg config.Config, backend config.Backend) (string, string, error) {
	provider := strings.ToLower(strings.TrimSpace(backend.Provider))
	if !hasManagedRuntime(cfg, backend.ID) {
		return "", "external-backend-not-inspected", nil
	}
	if provider == "ollama" {
		if process, err := storage.DiscoverTCPListenerProcess("/proc", backend.BaseURL); err == nil {
			path, source, pathErr := ollamaListenerStorePath(process.Environment)
			if pathErr != nil {
				return "", source, pathErr
			}
			return path, source, nil
		}
	}
	for _, runtime := range cfg.Runtime.Providers {
		if runtime.BackendID != backend.ID || !strings.EqualFold(runtime.Management, "managed") {
			continue
		}
		if provider == "ollama" {
			if path, source, err := ollamaRuntimeStorePath(runtime.Environment); err == nil {
				return path, source, nil
			} else if len(runtime.Environment) > 0 {
				return "", "managed-runtime-environment", err
			}
		}
		if provider == "llama.cpp" {
			if path, source, err := llamaCPPRuntimeStorePath(runtime); err == nil && path != "" {
				return path, source, nil
			} else if err != nil {
				return "", "managed-runtime-args", err
			}
		}
	}
	if raw := strings.TrimSpace(backend.StoragePath); raw != "" {
		path, err := canonicalModelStorePath(raw)
		return path, "backend-storage-path", err
	}
	return "", "unresolved", nil
}

func ollamaListenerStorePath(environment map[string]string) (string, string, error) {
	if raw := strings.TrimSpace(environment["OLLAMA_MODELS"]); raw != "" {
		path, err := canonicalModelStorePath(raw)
		return path, "managed-listener-process-environment", err
	}
	if home := strings.TrimSpace(environment["HOME"]); home != "" {
		path, err := canonicalModelStorePath(filepath.Join(home, ".ollama", "models"))
		return path, "managed-listener-process-home-default", err
	}
	return "", "managed-listener-process-environment", fmt.Errorf("Ollama listener process environment has neither OLLAMA_MODELS nor HOME")
}

func ollamaRuntimeStorePath(environment map[string]string) (string, string, error) {
	if raw := strings.TrimSpace(environment["OLLAMA_MODELS"]); raw != "" {
		path, err := canonicalModelStorePath(raw)
		return path, "managed-runtime-environment", err
	}
	if home := strings.TrimSpace(environment["HOME"]); home != "" {
		path, err := canonicalModelStorePath(filepath.Join(home, ".ollama", "models"))
		return path, "managed-runtime-home-default", err
	}
	return "", "unresolved", fmt.Errorf("Ollama process environment has neither OLLAMA_MODELS nor HOME")
}

func configuredModelStorePath(cfg config.Config, backend config.Backend) (string, string, error) {
	provider := strings.ToLower(strings.TrimSpace(backend.Provider))
	if !hasManagedRuntime(cfg, backend.ID) {
		return "", "", nil
	}
	if provider == "ollama" {
		for _, runtime := range cfg.Runtime.Providers {
			if runtime.BackendID == backend.ID && strings.EqualFold(runtime.Management, "managed") {
				if raw := strings.TrimSpace(runtime.Environment["OLLAMA_MODELS"]); raw != "" {
					path, err := canonicalModelStorePath(raw)
					return path, "managed runtime", err
				}
				if home := strings.TrimSpace(runtime.Environment["HOME"]); home != "" {
					path, err := canonicalModelStorePath(filepath.Join(home, ".ollama", "models"))
					return path, "managed runtime HOME default", err
				}
			}
		}
	}
	if provider == "llama.cpp" {
		for _, runtime := range cfg.Runtime.Providers {
			if runtime.BackendID == backend.ID && strings.EqualFold(runtime.Management, "managed") {
				if path, source, err := llamaCPPRuntimeStorePath(runtime); err == nil && path != "" {
					return path, source, nil
				} else if err != nil {
					return "", source, err
				}
			}
		}
	}
	if raw := strings.TrimSpace(backend.StoragePath); raw != "" {
		path, err := canonicalModelStorePath(raw)
		return path, "backend storage_path", err
	}
	matches := enabledProviderStores(cfg, provider)
	if len(matches) == 1 {
		path, err := canonicalModelStorePath(matches[0].Path)
		return path, "configured provider-store", err
	}
	return "", "", nil
}

func llamaCPPRuntimeStorePath(runtime config.ProviderRuntime) (string, string, error) {
	modelFile, modelsDir := runtimes.ExtractLlamaCPPModelLocation(runtime.Args, runtime.Environment)
	if modelsDir != "" {
		path, err := canonicalModelStorePath(modelsDir)
		return path, "managed-llama-models-dir", err
	}
	if modelFile != "" {
		resolved, err := config.ExpandUserPath(modelFile)
		if err != nil {
			return "", "managed-llama-model-file", err
		}
		path, err := canonicalModelStorePath(filepath.Dir(resolved))
		return path, "managed-llama-model-dir", err
	}
	return "", "", nil
}

func canonicalModelStorePath(raw string) (string, error) {
	return storage.CanonicalPath(raw)
}
