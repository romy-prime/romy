// Command romyctl is the command-line client for the Romy Core HTTP API.
// It intentionally contains no model-management business logic: the same API
// is used by the future browser interface and other clients.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

const defaultAPI = "http://127.0.0.1:8092"

// apiClient is deliberately small and provider-neutral. Provider-specific
// semantics remain behind Romy Core's API adapters.
type apiClient struct {
	baseURL string
	http    *http.Client
}

func newAPIClient(base string) (*apiClient, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = defaultAPI
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid API URL %q; expected http://host:port", base)
	}
	return &apiClient{baseURL: base, http: &http.Client{Timeout: 35 * time.Second}}, nil
}

func (c *apiClient) request(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("Romy Core at %s: %w", c.baseURL, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return fmt.Errorf("read API response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &apiErr)
		if apiErr.Error == "" {
			apiErr.Error = strings.TrimSpace(string(data))
		}
		if apiErr.Error == "" {
			apiErr.Error = resp.Status
		}
		return fmt.Errorf("API returned %s: %s", resp.Status, apiErr.Error)
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode API response: %w", err)
	}
	return nil
}

func (c *apiClient) get(path string, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	return c.request(ctx, http.MethodGet, path, nil, out)
}

func (c *apiClient) post(path string, body, out any) error {
	return c.postWithTimeout(path, body, out, 35*time.Second)
}

func (c *apiClient) postWithTimeout(path string, body, out any, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 35 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client := *c
	httpClient := *c.http
	httpClient.Timeout = timeout
	client.http = &httpClient
	return client.request(ctx, http.MethodPost, path, body, out)
}

func (c *apiClient) put(path string, body, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	return c.request(ctx, http.MethodPut, path, body, out)
}

func (c *apiClient) delete(path string, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	return c.request(ctx, http.MethodDelete, path, nil, out)
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "romyctl:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	apiURL := strings.TrimSpace(os.Getenv("ROMY_API_BASE_URL"))
	jsonOutput := false
	// Global options are accepted before the command to keep parsing simple and
	// predictable without a third-party CLI framework.
	for len(args) > 0 {
		switch {
		case args[0] == "--api":
			if len(args) < 2 {
				return errors.New("--api requires a URL")
			}
			apiURL, args = args[1], args[2:]
		case strings.HasPrefix(args[0], "--api="):
			apiURL, args = strings.TrimPrefix(args[0], "--api="), args[1:]
		case args[0] == "--json":
			jsonOutput, args = true, args[1:]
		default:
			goto parsed
		}
	}
parsed:
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printUsage()
		return nil
	}
	client, err := newAPIClient(apiURL)
	if err != nil {
		return err
	}
	return dispatch(client, args, jsonOutput)
}

func dispatch(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) == 0 {
		return errors.New("missing command")
	}
	switch args[0] {
	case "health":
		var out map[string]any
		if err := c.get("/api/v1/health", &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	case "providers":
		return providersCommand(c, args[1:], jsonOutput)
	case "model-storage":
		return modelStorageCommand(c, args[1:], jsonOutput)
	case "backends":
		return backendsCommand(c, args[1:], jsonOutput)
	case "runtime":
		return runtimeCommand(c, args[1:], jsonOutput)
	case "capabilities":
		return capabilitiesCommand(c, args[1:], jsonOutput)
	case "connectors":
		return connectorsCommand(c, args[1:], jsonOutput)
	case "models":
		return modelsCommand(c, args[1:], jsonOutput)
	case "router":
		return routerCommand(c, args[1:], jsonOutput)
	case "assignments":
		return assignmentsCommand(c, args[1:], jsonOutput)
	case "jobs":
		return jobsCommand(c, args[1:], jsonOutput)
	case "ownership":
		return ownershipCommand(c, args[1:], jsonOutput)
	case "import":
		return importCommand(c, args[1:], jsonOutput)
	case "catalog":
		return catalogCommand(c, args[1:], jsonOutput)
	default:
		return fmt.Errorf("unknown command %q; run 'romyctl help'", args[0])
	}
}

func routerCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) == 0 || args[0] != "plan" {
		return errors.New("usage: romyctl router plan --task <description>")
	}
	fs := flag.NewFlagSet("router plan", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	task := fs.String("task", "", "natural-language task to route")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || strings.TrimSpace(*task) == "" {
		return errors.New("usage: romyctl router plan --task <description>")
	}
	var response struct {
		OK               bool `json:"ok"`
		ExecutionStarted bool `json:"execution_started"`
		Plan             struct {
			Intent              string   `json:"intent"`
			Summary             string   `json:"summary"`
			Feasible            bool     `json:"feasible"`
			ReadyToExecute      bool     `json:"ready_to_execute"`
			Confidence          float64  `json:"confidence"`
			DispatcherBackendID string   `json:"dispatcher_backend_id"`
			DispatcherModel     string   `json:"dispatcher_model"`
			Clarification       string   `json:"clarification"`
			MissingIntegrations []string `json:"missing_integrations"`
			ValidationErrors    []string `json:"validation_errors"`
			Warnings            []string `json:"warnings"`
			Steps               []struct {
				CapabilityID string `json:"capability_id"`
				BackendID    string `json:"backend_id"`
				Model        string `json:"model"`
				Purpose      string `json:"purpose"`
				Rationale    string `json:"rationale"`
			} `json:"steps"`
		} `json:"plan"`
	}
	if err := c.postWithTimeout("/api/v1/router/plan", map[string]any{"task": *task}, &response, 110*time.Second); err != nil {
		return err
	}
	if jsonOutput {
		return printValue(response, true)
	}
	fmt.Printf("Intent: %s\n", response.Plan.Intent)
	fmt.Printf("Summary: %s\n", response.Plan.Summary)
	fmt.Printf("Dispatcher: %s / %s\n", response.Plan.DispatcherBackendID, response.Plan.DispatcherModel)
	fmt.Printf("Confidence: %.0f%%\n", response.Plan.Confidence*100)
	fmt.Printf("Feasible: %t | Ready to execute: %t | Execution started: %t\n", response.Plan.Feasible, response.Plan.ReadyToExecute, response.ExecutionStarted)
	for i, step := range response.Plan.Steps {
		fmt.Printf("%d. %s -> %s / %s\n", i+1, step.CapabilityID, step.BackendID, step.Model)
		if step.Purpose != "" {
			fmt.Printf("   Purpose: %s\n", step.Purpose)
		}
		if step.Rationale != "" {
			fmt.Printf("   Rationale: %s\n", step.Rationale)
		}
	}
	for _, missing := range response.Plan.MissingIntegrations {
		fmt.Printf("Missing integration: %s\n", missing)
	}
	if response.Plan.Clarification != "" {
		fmt.Printf("Clarification: %s\n", response.Plan.Clarification)
	}
	for _, validationErr := range response.Plan.ValidationErrors {
		fmt.Printf("Validation: %s\n", validationErr)
	}
	for _, warning := range response.Plan.Warnings {
		fmt.Printf("Warning: %s\n", warning)
	}
	return nil
}

func backendsCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) == 0 || args[0] == "list" {
		var response struct {
			Backends []struct {
				ID              string `json:"id"`
				Name            string `json:"name"`
				Provider        string `json:"provider"`
				BaseURL         string `json:"base_url"`
				Enabled         bool   `json:"enabled"`
				ExecutionTarget string `json:"execution_target"`
				TargetVerified  bool   `json:"target_verified"`
				TagBadge        string `json:"tag_badge,omitempty"`
				DisplayLabel    string `json:"display_label,omitempty"`
			} `json:"backends"`
		}
		if err := c.get("/api/v1/backends", &response); err != nil {
			return err
		}
		if jsonOutput {
			return printValue(response.Backends, true)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tDISPLAY\tPROVIDER\tADDRESS\tENABLED\tEXECUTION TARGET")
		for _, b := range response.Backends {
			enabled := "no"
			if b.Enabled {
				enabled = "yes"
			}
			target := b.ExecutionTarget
			if target == "" {
				target = "unverified"
			}
			if !b.TargetVerified {
				target += " (unverified)"
			}
			label := b.DisplayLabel
			if label == "" {
				label = b.Name
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", b.ID, label, b.Provider, b.BaseURL, enabled, target)
		}
		return w.Flush()
	}
	if args[0] == "probe" {
		if len(args) != 2 {
			return errors.New("usage: romyctl backends probe <backend-id>")
		}
		var out map[string]any
		if err := c.get("/api/v1/backends/"+url.PathEscape(args[1])+"/probe", &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	}
	if args[0] == "update" {
		if len(args) < 2 {
			return errors.New("usage: romyctl backends update <backend-id> [--name <name>] [--url <http://host:port>] [--provider <provider>] [--target auto|cpu|cuda|rocm|vulkan|igpu|gpu|unverified]")
		}
		backendID := args[1]
		fs := flag.NewFlagSet("backends update", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		name := fs.String("name", "", "replacement display name")
		provider := fs.String("provider", "", "replacement registered provider adapter")
		endpoint := fs.String("url", "", "replacement provider base URL")
		target := fs.String("target", "", "execution preference: auto, cpu, cuda, rocm, vulkan, igpu, gpu, unverified")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || (*name == "" && *provider == "" && *endpoint == "" && *target == "") {
			return errors.New("usage: romyctl backends update <backend-id> [--name <name>] [--url <http://host:port>] [--provider <provider>] [--target auto|cpu|cuda|rocm|vulkan|igpu|gpu|unverified]")
		}
		var response struct {
			Backends []struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Provider string `json:"provider"`
				BaseURL  string `json:"base_url"`
				Enabled  bool   `json:"enabled"`
			} `json:"backends"`
		}
		if err := c.get("/api/v1/backends", &response); err != nil {
			return err
		}
		var current *struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Provider string `json:"provider"`
			BaseURL  string `json:"base_url"`
			Enabled  bool   `json:"enabled"`
		}
		for i := range response.Backends {
			if response.Backends[i].ID == backendID {
				current = &response.Backends[i]
				break
			}
		}
		if current == nil {
			return fmt.Errorf("backend %q not found", backendID)
		}
		body := map[string]any{
			"name": current.Name, "provider": current.Provider,
			"base_url": current.BaseURL, "enabled": current.Enabled,
		}
		if *name != "" {
			body["name"] = *name
		}
		if *provider != "" {
			body["provider"] = *provider
		}
		if *endpoint != "" {
			body["base_url"] = *endpoint
		}
		if *target != "" {
			body["execution_target"] = *target
		}
		var out map[string]any
		if err := c.put("/api/v1/backends/"+url.PathEscape(backendID), body, &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	}
	if args[0] == "add" {
		fs := flag.NewFlagSet("backends add", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		id := fs.String("id", "", "unique backend identifier")
		name := fs.String("name", "", "display name")
		provider := fs.String("provider", "ollama", "registered provider adapter")
		endpoint := fs.String("url", "", "provider base URL")
		target := fs.String("target", "unverified", "execution preference: auto, cpu, igpu, gpu, unverified")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || *id == "" || *name == "" || *endpoint == "" {
			return errors.New("usage: romyctl backends add --id <id> --name <name> --url <http://host:port> [--provider <registered-provider>] [--target unverified]")
		}
		body := map[string]any{"id": *id, "name": *name, "provider": *provider, "base_url": *endpoint, "enabled": true, "execution_target": *target, "target_verified": false, "target_source": "user-configured-preference"}
		var out map[string]any
		if err := c.post("/api/v1/backends", body, &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	}
	return fmt.Errorf("unknown backends command %q", args[0])
}

type stringListFlag []string

func (s *stringListFlag) String() string         { return strings.Join(*s, ",") }
func (s *stringListFlag) Set(value string) error { *s = append(*s, value); return nil }

func runtimeCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) == 0 || args[0] == "status" || args[0] == "list" {
		var response struct {
			Runtime struct {
				Mode     string `json:"mode"`
				Identity struct {
					Username string `json:"username"`
					UID      string `json:"uid"`
					Mode     string `json:"mode"`
				} `json:"identity"`
				Providers []struct {
					BackendID  string `json:"backend_id"`
					Provider   string `json:"provider"`
					Name       string `json:"name"`
					BaseURL    string `json:"base_url"`
					Management string `json:"management"`
					State      string `json:"state"`
					PID        int    `json:"pid"`
					LogPath    string `json:"log_path"`
					AutoStart  bool   `json:"auto_start"`
					Detail     string `json:"detail"`
				} `json:"providers"`
			} `json:"runtime"`
		}
		if err := c.get("/api/v1/runtime", &response); err != nil {
			return err
		}
		if jsonOutput {
			return printValue(response.Runtime, true)
		}
		fmt.Printf("Runtime mode: %s\nIdentity: %s (UID %s)\n", response.Runtime.Mode, response.Runtime.Identity.Username, response.Runtime.Identity.UID)
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "BACKEND\tPROVIDER\tMANAGEMENT\tSTATE\tPID\tAUTO-START\tLOG")
		for _, p := range response.Runtime.Providers {
			auto := "no"
			if p.AutoStart {
				auto = "yes"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", p.BackendID, p.Provider, p.Management, p.State, p.PID, auto, p.LogPath)
			if p.Detail != "" {
				fmt.Fprintf(w, "  %s\t\t\t\t\t\t\n", p.Detail)
			}
		}
		return w.Flush()
	}
	switch args[0] {
	case "mode":
		if len(args) != 2 || (args[1] != "single-user" && args[1] != "system") {
			return errors.New("usage: romyctl runtime mode single-user|system")
		}
		var current struct {
			Settings struct {
				Mode      string           `json:"mode"`
				Providers []map[string]any `json:"providers"`
			} `json:"settings"`
		}
		if err := c.get("/api/v1/runtime/settings", &current); err != nil {
			return err
		}
		body := map[string]any{"mode": args[1], "providers": current.Settings.Providers}
		var out map[string]any
		if err := c.put("/api/v1/runtime/settings", body, &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	case "register":
		fs := flag.NewFlagSet("runtime register", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		backend := fs.String("backend", "", "configured backend ID")
		management := fs.String("management", "", "managed or external")
		executable := fs.String("executable", "", "provider executable path (defaults to ollama or llama-server)")
		models := fs.String("models", "", "explicit Ollama model-store path (OLLAMA_MODELS)")
		modelFile := fs.String("model", "", "GGUF model file path for llama.cpp (-m)")
		modelsDir := fs.String("models-dir", "", "GGUF models directory for llama.cpp (--models-dir)")
		ctxSize := fs.Int("ctx-size", 0, "context length for llama.cpp (--ctx-size)")
		gpuLayers := fs.String("gpu-layers", "", "GPU offload layers for llama.cpp (-ngl, e.g. 99 or 0)")
		logPath := fs.String("log", "", "provider log path")
		autoStart := fs.Bool("auto-start", false, "start this managed provider when Romy Core starts")
		var envFlags stringListFlag
		var argFlags stringListFlag
		fs.Var(&envFlags, "env", "provider environment KEY=VALUE (repeatable)")
		fs.Var(&argFlags, "arg", "provider command argument (repeatable)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || *backend == "" || (*management != "managed" && *management != "external") {
			return errors.New("usage: romyctl runtime register --backend <id> --management managed|external [--executable <path>] [--models <path>] [--model <file.gguf>] [--models-dir <dir>] [--ctx-size <n>] [--gpu-layers <n>] [--arg <arg>] [--log <path>] [--auto-start] [--env KEY=VALUE]")
		}
		env := map[string]string{}
		for _, pair := range envFlags {
			key, value, ok := strings.Cut(pair, "=")
			if !ok || key == "" {
				return fmt.Errorf("invalid --env %q; expected KEY=VALUE", pair)
			}
			env[key] = value
		}
		if *models != "" {
			env["OLLAMA_MODELS"] = *models
		}
		providerType := ""
		if *management == "managed" {
			var backendsResp struct {
				Backends []struct {
					ID       string `json:"id"`
					Provider string `json:"provider"`
				} `json:"backends"`
			}
			if err := c.get("/api/v1/backends", &backendsResp); err == nil {
				for _, b := range backendsResp.Backends {
					if b.ID == *backend {
						providerType = strings.ToLower(strings.TrimSpace(b.Provider))
						break
					}
				}
			}
		}
		body := map[string]any{"backend_id": *backend, "management": *management, "environment": env, "auto_start": *autoStart}
		if *management == "managed" {
			execPath := strings.TrimSpace(*executable)
			if execPath == "" {
				if providerType == "llama.cpp" {
					execPath = "llama-server"
				} else {
					execPath = "ollama"
				}
			}
			body["executable"] = execPath

			launchArgs := append([]string(nil), argFlags...)
			if strings.TrimSpace(*modelFile) != "" {
				launchArgs = append(launchArgs, "-m", strings.TrimSpace(*modelFile))
			}
			if strings.TrimSpace(*modelsDir) != "" {
				launchArgs = append(launchArgs, "--models-dir", strings.TrimSpace(*modelsDir))
			}
			if *ctxSize > 0 {
				launchArgs = append(launchArgs, "--ctx-size", strconv.Itoa(*ctxSize))
			}
			if strings.TrimSpace(*gpuLayers) != "" {
				launchArgs = append(launchArgs, "-ngl", strings.TrimSpace(*gpuLayers))
			}
			if len(launchArgs) > 0 {
				body["args"] = launchArgs
			} else if providerType != "llama.cpp" {
				body["args"] = []string{"serve"}
			}
		}
		if *logPath != "" {
			body["log_path"] = *logPath
		}
		var out map[string]any
		if err := c.post("/api/v1/runtime/providers", body, &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	case "start", "stop", "remove":
		if len(args) != 2 {
			return fmt.Errorf("usage: romyctl runtime %s <backend-id>", args[0])
		}
		path := "/api/v1/runtime/providers/" + url.PathEscape(args[1])
		var out map[string]any
		switch args[0] {
		case "start":
			if err := c.postWithTimeout(path+"/start", map[string]any{}, &out, 75*time.Second); err != nil {
				return err
			}
		case "stop":
			if err := c.post(path+"/stop", map[string]any{}, &out); err != nil {
				return err
			}
		case "remove":
			if err := c.delete(path, &out); err != nil {
				return err
			}
		}
		return printValue(out, jsonOutput)
	default:
		return fmt.Errorf("unknown runtime command %q", args[0])
	}
}

func capabilitiesCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) > 1 || (len(args) == 1 && args[0] != "list") {
		return errors.New("usage: romyctl capabilities list")
	}
	var response struct {
		Capabilities []struct {
			ID                   string   `json:"id"`
			Name                 string   `json:"name"`
			Description          string   `json:"description"`
			Modalities           []string `json:"modalities"`
			RecommendedProviders []string `json:"recommended_providers"`
		} `json:"capabilities"`
	}
	if err := c.get("/api/v1/capabilities", &response); err != nil {
		return err
	}
	if jsonOutput {
		return printValue(response.Capabilities, true)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "CAPABILITY\tNAME\tMODALITIES\tSUGGESTED PROVIDERS")
	for _, cap := range response.Capabilities {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", cap.ID, cap.Name, strings.Join(cap.Modalities, ","), strings.Join(cap.RecommendedProviders, ","))
	}
	return w.Flush()
}

func modelsCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) == 0 || args[0] == "list" {
		backend := ""
		if len(args) > 1 {
			fs := flag.NewFlagSet("models list", flag.ContinueOnError)
			fs.SetOutput(io.Discard)
			fs.StringVar(&backend, "backend", "", "backend id")
			if err := fs.Parse(args[1:]); err != nil {
				return err
			}
			if fs.NArg() != 0 {
				return errors.New("unexpected arguments to models list")
			}
		}
		if backend != "" {
			return listModelsForBackend(c, backend, jsonOutput)
		}
		return listAllModels(c, jsonOutput)
	}
	switch args[0] {
	case "catalog":
		if len(args) != 1 {
			return errors.New("usage: romyctl models catalog")
		}
		return modelCatalogueCommand(c, jsonOutput)
	case "gguf":
		if len(args) != 1 {
			return errors.New("usage: romyctl models gguf")
		}
		return managedGGUFCommand(c, jsonOutput)
	case "install", "pull":
		fs := flag.NewFlagSet("models install", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		backend := fs.String("backend", "", "backend id")
		model := fs.String("model", "", "provider model identifier")
		approved := fs.Bool("yes", false, "confirm model download")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || *backend == "" || *model == "" {
			return errors.New("usage: romyctl models install --backend <id> --model <name> --yes")
		}
		if !*approved {
			return errors.New("model installation downloads data; inspect the target first, then repeat with --yes to approve")
		}
		var out map[string]any
		if err := c.post("/api/v1/backends/"+url.PathEscape(*backend)+"/models/install", map[string]any{"model": *model, "approved": true}, &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	case "delete", "remove":
		fs := flag.NewFlagSet("models delete", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		backend := fs.String("backend", "", "backend id")
		model := fs.String("model", "", "provider model identifier")
		approved := fs.Bool("yes", false, "confirm deletion")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || *backend == "" || *model == "" {
			return errors.New("usage: romyctl models delete --backend <id> --model <name> --yes")
		}
		if !*approved {
			return errors.New("model deletion is destructive; repeat with --yes only after verifying the target")
		}
		var out map[string]any
		if err := c.post("/api/v1/backends/"+url.PathEscape(*backend)+"/models/delete", map[string]any{"model": *model, "approved": true}, &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	default:
		return fmt.Errorf("unknown models command %q", args[0])
	}
}

type modelRecord struct {
	Name    string `json:"name"`
	Model   string `json:"model"`
	Size    int64  `json:"size"`
	Digest  string `json:"digest"`
	Details struct {
		Format        string `json:"format"`
		Family        string `json:"family"`
		ParameterSize string `json:"parameter_size"`
		Quantization  string `json:"quantization_level"`
	} `json:"details"`
}

func listModelsForBackend(c *apiClient, backend string, jsonOutput bool) error {
	var response struct {
		BackendID     string        `json:"backend_id"`
		Models        []modelRecord `json:"models"`
		StoragePolicy string        `json:"storage_policy"`
	}
	if err := c.get("/api/v1/backends/"+url.PathEscape(backend)+"/models", &response); err != nil {
		return err
	}
	if jsonOutput {
		return printValue(response, true)
	}
	fmt.Printf("Backend: %s\n", response.BackendID)
	return printModelRows(response.Models)
}

func listAllModels(c *apiClient, jsonOutput bool) error {
	var response struct {
		Backends []struct {
			Backend struct {
				ID       string `json:"id"`
				Provider string `json:"provider"`
				Name     string `json:"name"`
			} `json:"backend"`
			Models []modelRecord `json:"models"`
			Error  string        `json:"error"`
		} `json:"backends"`
	}
	if err := c.get("/api/v1/models", &response); err != nil {
		return err
	}
	if jsonOutput {
		return printValue(response, true)
	}
	for _, backend := range response.Backends {
		if backend.Error != "" {
			fmt.Fprintf(os.Stdout, "%s (%s): %s\n", backend.Backend.ID, backend.Backend.Provider, backend.Error)
			continue
		}
		fmt.Fprintf(os.Stdout, "\n%s — %s\n", backend.Backend.Name, backend.Backend.ID)
		if err := printModelRows(backend.Models); err != nil {
			return err
		}
	}
	return nil
}

func printModelRows(models []modelRecord) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "MODEL\tSIZE\tFORMAT\tPARAMETERS\tQUANTIZATION\tDIGEST")
	for _, m := range models {
		name := m.Name
		if name == "" {
			name = m.Model
		}
		size := formatBytes(m.Size)
		digest := m.Digest
		if len(digest) > 12 {
			digest = digest[:12]
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", name, size, m.Details.Format, m.Details.ParameterSize, m.Details.Quantization, digest)
	}
	return w.Flush()
}

func formatBytes(n int64) string {
	if n <= 0 {
		return "unknown"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func managedGGUFCommand(c *apiClient, jsonOutput bool) error {
	var response struct {
		OK   bool `json:"ok"`
		GGUF struct {
			SearchedDirectories []string `json:"searched_directories"`
			SuggestedDirectory  string   `json:"suggested_directory"`
			Models              []struct {
				Path        string `json:"path"`
				Filename    string `json:"filename"`
				SizeBytes   int64  `json:"size_bytes"`
				ValidHeader bool   `json:"valid_header"`
				Launchable  bool   `json:"launchable"`
				Error       string `json:"error"`
				Metadata    *struct {
					Name          string `json:"name"`
					Architecture  string `json:"architecture"`
					Quantization  string `json:"quantization"`
					ContextLength uint64 `json:"context_length"`
				} `json:"metadata"`
			} `json:"models"`
			Warnings []string `json:"warnings"`
		} `json:"gguf"`
	}
	if err := c.get("/api/v1/settings/model-storage/gguf", &response); err != nil {
		return err
	}
	if jsonOutput {
		return printValue(response.GGUF, true)
	}
	if response.GGUF.SuggestedDirectory != "" {
		fmt.Printf("Suggested llama.cpp store: %s\n", response.GGUF.SuggestedDirectory)
	}
	if len(response.GGUF.Models) == 0 {
		fmt.Println("No GGUF files found in Romy's managed llama.cpp model storage.")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "FILE\tARCH\tQUANT\tCONTEXT\tSIZE\tLAUNCHABLE\tPATH")
	for _, m := range response.GGUF.Models {
		arch, quant, ctxStr := "-", "-", "-"
		if m.Metadata != nil {
			if m.Metadata.Architecture != "" {
				arch = m.Metadata.Architecture
			}
			if m.Metadata.Quantization != "" {
				quant = m.Metadata.Quantization
			}
			if m.Metadata.ContextLength > 0 {
				ctxStr = strconv.FormatUint(m.Metadata.ContextLength, 10)
			}
		}
		launchable := "yes"
		if !m.Launchable {
			launchable = "no"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			m.Filename, arch, quant, ctxStr, formatBytes(m.SizeBytes), launchable, m.Path)
	}
	return w.Flush()
}

func assignmentsCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) == 0 || args[0] == "list" {
		var response struct {
			Assignments map[string]struct {
				BackendID string    `json:"backend_id"`
				Model     string    `json:"model"`
				UpdatedAt time.Time `json:"updated_at"`
				Source    string    `json:"source"`
			} `json:"assignments"`
		}
		if err := c.get("/api/v1/models/assignments", &response); err != nil {
			return err
		}
		if jsonOutput {
			return printValue(response.Assignments, true)
		}
		keys := make([]string, 0, len(response.Assignments))
		for key := range response.Assignments {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "CAPABILITY\tBACKEND\tMODEL\tSOURCE")
		for _, key := range keys {
			a := response.Assignments[key]
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", key, a.BackendID, a.Model, a.Source)
		}
		return w.Flush()
	}
	switch args[0] {
	case "set":
		fs := flag.NewFlagSet("assignments set", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		capability := fs.String("capability", "", "Romy capability ID")
		backend := fs.String("backend", "", "backend ID")
		model := fs.String("model", "", "installed model")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || *capability == "" || *backend == "" || *model == "" {
			return errors.New("usage: romyctl assignments set --capability <id> --backend <id> --model <name>")
		}
		var out map[string]any
		if err := c.put("/api/v1/models/assignments/"+url.PathEscape(*capability), map[string]any{"backend_id": *backend, "model": *model}, &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	case "clear":
		if len(args) != 2 {
			return errors.New("usage: romyctl assignments clear <capability-id>")
		}
		var out map[string]any
		if err := c.delete("/api/v1/models/assignments/"+url.PathEscape(args[1]), &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	default:
		return fmt.Errorf("unknown assignments command %q", args[0])
	}
}

func jobsCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) == 0 || args[0] == "list" {
		fs := flag.NewFlagSet("jobs list", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		status := fs.String("status", "", "filter by job status")
		limit := fs.Int("limit", 50, "maximum number of jobs")
		if len(args) > 0 {
			if err := fs.Parse(args[1:]); err != nil {
				return err
			}
		}
		if *limit < 1 || *limit > 500 {
			return errors.New("job limit must be between 1 and 500")
		}
		path := "/api/v1/jobs?limit=" + strconv.Itoa(*limit)
		if *status != "" {
			path += "&status=" + url.QueryEscape(*status)
		}
		var response struct {
			Jobs []struct {
				ID        string    `json:"id"`
				Type      string    `json:"type"`
				Name      string    `json:"name"`
				BackendID string    `json:"backend_id"`
				Model     string    `json:"model"`
				Status    string    `json:"status"`
				Progress  float64   `json:"progress"`
				Message   string    `json:"message"`
				Error     string    `json:"error"`
				CreatedAt time.Time `json:"created_at"`
			} `json:"jobs"`
		}
		if err := c.get(path, &response); err != nil {
			return err
		}
		if jsonOutput {
			return printValue(response.Jobs, true)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tTYPE\tSTATUS\tPROGRESS\tBACKEND\tMODEL\tNAME")
		for _, j := range response.Jobs {
			fmt.Fprintf(w, "%s\t%s\t%s\t%.1f%%\t%s\t%s\t%s\n", shortID(j.ID), j.Type, j.Status, j.Progress, j.BackendID, j.Model, j.Name)
		}
		return w.Flush()
	}
	switch args[0] {
	case "show":
		if len(args) != 2 {
			return errors.New("usage: romyctl jobs show <job-id>")
		}
		var out map[string]any
		if err := c.get("/api/v1/jobs/"+url.PathEscape(args[1]), &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	case "cancel":
		if len(args) != 2 {
			return errors.New("usage: romyctl jobs cancel <job-id>")
		}
		var out map[string]any
		if err := c.post("/api/v1/jobs/"+url.PathEscape(args[1])+"/cancel", map[string]any{}, &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	default:
		return fmt.Errorf("unknown jobs command %q", args[0])
	}
}

func catalogCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) < 3 || args[0] != "ollama" || args[1] != "search" {
		return errors.New("usage: romyctl catalog ollama search <query>")
	}
	query := strings.Join(args[2:], " ")
	var out map[string]any
	if err := c.get("/api/v1/catalog/ollama/search?q="+url.QueryEscape(query), &out); err != nil {
		return err
	}
	return printValue(out, jsonOutput)
}

func printValue(v any, pretty bool) error {
	enc := json.NewEncoder(os.Stdout)
	if pretty {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func printUsage() {
	fmt.Print(`Romy command-line manager

Usage:
  romyctl [--api URL] [--json] <command>

Global options:
  --api URL       Romy Core URL (default: $ROMY_API_BASE_URL or http://127.0.0.1:8092)
  --json          Print raw JSON instead of human-readable tables

Commands:
  health
  providers list
  backends list
  backends probe <backend-id>
  runtime status
  runtime mode single-user|system
  runtime register --backend <id> --management managed|external [--executable <path>] [--models <path>] [--model <file.gguf>] [--models-dir <dir>] [--ctx-size <n>] [--gpu-layers <n>] [--arg <arg>] [--auto-start]
  runtime start <backend-id>
  runtime stop <backend-id>
  runtime remove <backend-id>
  backends update <backend-id> [--target auto|cpu|cuda|rocm|vulkan|igpu|gpu|unverified]
  backends add --id <id> --name <name> --url <url> [--provider <registered-provider>] [--target unverified]
  capabilities list
  connectors types
  connectors list
  connectors show <connector-id>
  connectors capabilities <connector-id>
  connectors health <connector-id>
  connectors generate --backend <id> --model <name> --prompt <text> [--temperature n] [--top-p n] [--max-tokens n] [--stop sequence]
  connectors chat --backend <id> --model <name> --message role:content [--message role:content] [--temperature n] [--top-p n] [--max-tokens n] [--stop sequence]
  models list [--backend <backend-id>]
  models catalog
  models gguf
  router plan --task <description>
  model-storage show
  model-storage diagnostics
  model-storage discover
  model-storage set-root --path <directory>
  model-storage add-store --id <id> --provider <provider> [--path <directory>]
  model-storage remove-store <store-id>
  model-storage prepare --yes
  models install --backend <id> --model <name> --yes
  models delete  --backend <id> --model <name> --yes
  assignments list
  assignments set --capability <id> --backend <id> --model <name>
  assignments clear <capability-id>
  jobs list [--status <status>] [--limit <1..500>]
  jobs show <job-id>
  jobs cancel <job-id>
  ownership list
  ownership verify
  ownership attest <backend-id>
  import list
  import preview --source <file> [--provider llama.cpp|comfyui] [--subdir <rel>] [--name <file>]
  import model --source <file> [--provider llama.cpp|comfyui] [--subdir <rel>] [--name <file>] --yes
  import remove-source --id <import-id> --confirm-source <path> --yes
  import decline --candidate <id> [--kind <kind>] [--label <label>] [--reason <text>]
  import restore <candidate-id>
  catalog ollama search <query>

Safety:
  Model installation and deletion require explicit --yes approval.
  Router plans are recommendations only; they do not execute a job.
  The CLI talks to Romy Core; it does not manipulate provider model files.
`)
}
