package connectors

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DiscoveredEndpoint describes a local loopback service detected by read-only
// discovery. Discovery never registers, starts, stops, or claims ownership of
// any service.
type DiscoveredEndpoint struct {
	TypeID            string            `json:"type_id"`
	SuggestedID       string            `json:"suggested_id"`
	SuggestedName     string            `json:"suggested_name"`
	BaseURL           string            `json:"base_url"`
	Port              int               `json:"port,omitempty"`
	ProtectionLevel   string            `json:"protection_level"`
	Connectivity      ConnectivityState `json:"connectivity"`
	Readiness         ReadinessState    `json:"readiness,omitempty"`
	Version           string            `json:"version,omitempty"`
	ProviderLock      string            `json:"provider_lock,omitempty"`
	AdapterInstalled  bool              `json:"adapter_installed"`
	AlreadyRegistered bool              `json:"already_registered"`
	RegisteredID      string            `json:"registered_id,omitempty"`
	Ownership         string            `json:"ownership,omitempty"`
	ModelCount        int               `json:"model_count"`
	SampleModels      []string          `json:"sample_models,omitempty"`
	Evidence          string            `json:"evidence"`
	Detail            string            `json:"detail,omitempty"`
}

// DiscoverOptions controls read-only local service discovery.
type DiscoverOptions struct {
	// CandidateURLs overrides port scanning when set (useful in tests).
	CandidateURLs []string
	// ExcludePorts skips ports such as Romy Core's own listener.
	ExcludePorts []int
	// HTTPClient overrides the default short-timeout HTTP client.
	HTTPClient *http.Client
	// HasAdapter reports whether an executable adapter is installed for a type ID.
	HasAdapter func(typeID string) bool
}

var defaultWellKnownPorts = []int{
	11434, 11435, 11436, 11437, 11438, 11439, 11440,
	8080, 8081, 8082, 8083, 8084,
	8188,
}

// DiscoverLocal performs a read-only loopback scan to detect running local AI
// services (Ollama, llama.cpp, and catalogued ComfyUI). It never modifies
// configuration or process state.
func DiscoverLocal(ctx context.Context, opts DiscoverOptions) []DiscoveredEndpoint {
	if ctx == nil {
		ctx = context.Background()
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 650 * time.Millisecond}
	}
	hasAdapter := opts.HasAdapter
	if hasAdapter == nil {
		hasAdapter = func(typeID string) bool {
			return typeID == "ollama" || typeID == "llama.cpp"
		}
	}

	candidates := buildDiscoveryCandidates(opts)
	if len(candidates) == 0 {
		return []DiscoveredEndpoint{}
	}

	const maxConcurrency = 8
	sem := make(chan struct{}, maxConcurrency)
	var mu sync.Mutex
	var wg sync.WaitGroup
	discovered := make([]DiscoveredEndpoint, 0)

	for _, rawURL := range candidates {
		if ctx.Err() != nil {
			break
		}
		if err := ValidateLocalBaseURL(rawURL); err != nil {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(baseURL string) {
			defer wg.Done()
			defer func() { <-sem }()
			if item, ok := probeLocalCandidate(ctx, client, baseURL, hasAdapter); ok {
				mu.Lock()
				discovered = append(discovered, item)
				mu.Unlock()
			}
		}(rawURL)
	}
	wg.Wait()

	sort.Slice(discovered, func(i, j int) bool {
		if discovered[i].TypeID != discovered[j].TypeID {
			return discovered[i].TypeID < discovered[j].TypeID
		}
		if discovered[i].Port != discovered[j].Port {
			return discovered[i].Port < discovered[j].Port
		}
		return discovered[i].BaseURL < discovered[j].BaseURL
	})
	return discovered
}

func buildDiscoveryCandidates(opts DiscoverOptions) []string {
	if len(opts.CandidateURLs) > 0 {
		out := make([]string, 0, len(opts.CandidateURLs))
		seen := make(map[string]struct{}, len(opts.CandidateURLs))
		for _, raw := range opts.CandidateURLs {
			u := strings.TrimRight(strings.TrimSpace(raw), "/")
			if u == "" {
				continue
			}
			if _, ok := seen[u]; ok {
				continue
			}
			seen[u] = struct{}{}
			out = append(out, u)
		}
		return out
	}

	excluded := make(map[int]struct{}, len(opts.ExcludePorts))
	for _, p := range opts.ExcludePorts {
		excluded[p] = struct{}{}
	}

	portSet := make(map[int]struct{})
	for _, p := range localListeningPorts() {
		if _, skip := excluded[p]; !skip {
			portSet[p] = struct{}{}
		}
	}
	for _, p := range defaultWellKnownPorts {
		if _, skip := excluded[p]; !skip {
			portSet[p] = struct{}{}
		}
	}

	ports := make([]int, 0, len(portSet))
	for p := range portSet {
		ports = append(ports, p)
	}
	sort.Ints(ports)

	out := make([]string, 0, len(ports))
	for _, p := range ports {
		out = append(out, fmt.Sprintf("http://127.0.0.1:%d", p))
	}
	return out
}

func probeLocalCandidate(
	ctx context.Context,
	client *http.Client,
	baseURL string,
	hasAdapter func(string) bool,
) (DiscoveredEndpoint, bool) {
	port := extractPort(baseURL)

	// 1. Check Ollama: GET /api/version -> {"version": "..."}
	if status, body, headers, err := probeGET(ctx, client, baseURL+"/api/version"); err == nil && status >= 200 && status < 300 {
		var ver struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(body, &ver) == nil && strings.TrimSpace(ver.Version) != "" {
			version := strings.TrimSpace(ver.Version)
			models := probeOllamaModelNames(ctx, client, baseURL)
			item := DiscoveredEndpoint{
				TypeID:           "ollama",
				SuggestedID:      suggestEndpointID("ollama", port),
				SuggestedName:    suggestEndpointName("Ollama", port),
				BaseURL:          baseURL,
				Port:             port,
				ProtectionLevel:  "level-3",
				Connectivity:     ConnectivityReachable,
				Readiness:        ReadinessNotReported,
				Version:          version,
				ProviderLock:     strings.TrimSpace(headers.Get("X-Romy-Model-Store-Lock")),
				AdapterInstalled: hasAdapter("ollama"),
				ModelCount:       len(models),
				SampleModels:     sampleStrings(models, 6),
				Evidence:         "GET /api/version",
			}
			if item.ProviderLock != "" {
				item.Detail = "provider lock " + item.ProviderLock
			}
			return item, true
		}
	} else if err != nil {
		// Connection refused or timeout on the very first probe: port is not an HTTP listener.
		return DiscoveredEndpoint{}, false
	}

	// 2. Check llama.cpp server: GET /health -> {"status":"ok"} or 503 Loading model
	if status, body, _, err := probeGET(ctx, client, baseURL+"/health"); err == nil {
		if status >= 200 && status < 300 {
			var health struct {
				Status string `json:"status"`
			}
			if json.Unmarshal(body, &health) == nil {
				st := strings.ToLower(strings.TrimSpace(health.Status))
				if st == "ok" || st == "loading" || st == "loading model" {
					readiness := ReadinessReady
					if st != "ok" {
						readiness = ReadinessLoading
					}
					models := probeOpenAIModelNames(ctx, client, baseURL)
					return DiscoveredEndpoint{
						TypeID:           "llama.cpp",
						SuggestedID:      suggestEndpointID("llama-cpp", port),
						SuggestedName:    suggestEndpointName("llama.cpp", port),
						BaseURL:          baseURL,
						Port:             port,
						ProtectionLevel:  "level-3",
						Connectivity:     ConnectivityReachable,
						Readiness:        readiness,
						AdapterInstalled: hasAdapter("llama.cpp"),
						ModelCount:       len(models),
						SampleModels:     sampleStrings(models, 6),
						Evidence:         "GET /health",
						Detail:           "status=" + health.Status,
					}, true
				}
			}
		} else if status == http.StatusServiceUnavailable {
			var errEnv struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(body, &errEnv) == nil && strings.Contains(strings.ToLower(errEnv.Error.Message), "loading") {
				return DiscoveredEndpoint{
					TypeID:           "llama.cpp",
					SuggestedID:      suggestEndpointID("llama-cpp", port),
					SuggestedName:    suggestEndpointName("llama.cpp", port),
					BaseURL:          baseURL,
					Port:             port,
					ProtectionLevel:  "level-3",
					Connectivity:     ConnectivityReachable,
					Readiness:        ReadinessLoading,
					AdapterInstalled: hasAdapter("llama.cpp"),
					Evidence:         "GET /health",
					Detail:           "HTTP 503: " + strings.TrimSpace(errEnv.Error.Message),
				}, true
			}
		}
	}

	// 3. Check ComfyUI (catalogued Level 4 until adapter is implemented): GET /system_stats
	if status, body, _, err := probeGET(ctx, client, baseURL+"/system_stats"); err == nil && status >= 200 && status < 300 {
		var stats struct {
			System  map[string]any `json:"system"`
			Devices []any          `json:"devices"`
		}
		if json.Unmarshal(body, &stats) == nil && stats.System != nil && stats.Devices != nil {
			version, _ := stats.System["comfyui_version"].(string)
			installed := hasAdapter("comfyui")
			level := "level-4"
			detail := "Detected local ComfyUI server (catalogued; connector adapter not yet installed)"
			if installed {
				level = "level-3"
				detail = "Detected local ComfyUI server"
			}
			return DiscoveredEndpoint{
				TypeID:           "comfyui",
				SuggestedID:      suggestEndpointID("comfyui", port),
				SuggestedName:    suggestEndpointName("ComfyUI", port),
				BaseURL:          baseURL,
				Port:             port,
				ProtectionLevel:  level,
				Connectivity:     ConnectivityReachable,
				Readiness:        ReadinessReady,
				Version:          strings.TrimSpace(version),
				AdapterInstalled: installed,
				Evidence:         "GET /system_stats",
				Detail:           detail,
			}, true
		}
	}

	return DiscoveredEndpoint{}, false
}

func probeGET(ctx context.Context, client *http.Client, targetURL string) (int, []byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return resp.StatusCode, nil, resp.Header, err
	}
	return resp.StatusCode, body, resp.Header, nil
}

func probeOllamaModelNames(ctx context.Context, client *http.Client, baseURL string) []string {
	status, body, _, err := probeGET(ctx, client, baseURL+"/api/tags")
	if err != nil || status < 200 || status >= 300 {
		return nil
	}
	var payload struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return nil
	}
	names := make([]string, 0, len(payload.Models))
	for _, m := range payload.Models {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = strings.TrimSpace(m.Model)
		}
		if name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func probeOpenAIModelNames(ctx context.Context, client *http.Client, baseURL string) []string {
	status, body, _, err := probeGET(ctx, client, baseURL+"/v1/models")
	if err != nil || status < 200 || status >= 300 {
		return nil
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return nil
	}
	names := make([]string, 0, len(payload.Data))
	for _, m := range payload.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			names = append(names, id)
		}
	}
	sort.Strings(names)
	return names
}

func extractPort(rawURL string) int {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return 0
	}
	p, err := strconv.Atoi(parsed.Port())
	if err != nil {
		return 0
	}
	return p
}

func suggestEndpointID(prefix string, port int) string {
	if port > 0 {
		return fmt.Sprintf("%s-%d", prefix, port)
	}
	return prefix
}

func suggestEndpointName(label string, port int) string {
	if port > 0 {
		return fmt.Sprintf("%s (:%d)", label, port)
	}
	return label
}

func sampleStrings(in []string, limit int) []string {
	if len(in) <= limit {
		return in
	}
	return in[:limit]
}
