package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

func New(baseURL string) *Client {
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), HTTPClient: &http.Client{Timeout: 12 * time.Second}}
}

func (c *Client) endpoint(path string) string { return c.BaseURL + path }

func (c *Client) doJSON(ctx context.Context, method, path string, body any, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint(path), r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("connect to Ollama at %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return fmt.Errorf("Ollama returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode Ollama response: %w", err)
	}
	return nil
}

type Version struct {
	Version string `json:"version"`
}

func (c *Client) Version(ctx context.Context) (Version, error) {
	var out Version
	err := c.doJSON(ctx, http.MethodGet, "/api/version", nil, &out)
	return out, err
}

type ModelDetails struct {
	ParentModel   string   `json:"parent_model,omitempty"`
	Format        string   `json:"format,omitempty"`
	Family        string   `json:"family,omitempty"`
	Families      []string `json:"families,omitempty"`
	ParameterSize string   `json:"parameter_size,omitempty"`
	Quantization  string   `json:"quantization_level,omitempty"`
}

type Model struct {
	Name       string       `json:"name"`
	Model      string       `json:"model,omitempty"`
	ModifiedAt string       `json:"modified_at,omitempty"`
	Size       int64        `json:"size"`
	Digest     string       `json:"digest,omitempty"`
	Details    ModelDetails `json:"details,omitempty"`
}

type modelList struct {
	Models []Model `json:"models"`
}

func (c *Client) ListModels(ctx context.Context) ([]Model, error) {
	var out modelList
	if err := c.doJSON(ctx, http.MethodGet, "/api/tags", nil, &out); err != nil {
		return nil, err
	}
	return out.Models, nil
}

type RunningModel struct {
	Name      string `json:"name"`
	Model     string `json:"model,omitempty"`
	Size      int64  `json:"size"`
	SizeVRAM  int64  `json:"size_vram"`
	ExpiresAt string `json:"expires_at,omitempty"`
}
type runningList struct {
	Models []RunningModel `json:"models"`
}

func (c *Client) RunningModels(ctx context.Context) ([]RunningModel, error) {
	var out runningList
	if err := c.doJSON(ctx, http.MethodGet, "/api/ps", nil, &out); err != nil {
		return nil, err
	}
	return out.Models, nil
}

type ShowResponse struct {
	Modelfile    string         `json:"modelfile,omitempty"`
	Parameters   string         `json:"parameters,omitempty"`
	Template     string         `json:"template,omitempty"`
	Details      ModelDetails   `json:"details,omitempty"`
	ModelInfo    map[string]any `json:"model_info,omitempty"`
	Capabilities []string       `json:"capabilities,omitempty"`
}

// GenerateJSON asks a local Ollama model for one non-streaming JSON response.
// It is intended for short, constrained internal tasks such as Romy's route
// planner, not long-form user generation.
func (c *Client) GenerateJSON(ctx context.Context, model, prompt string) (string, error) {
	body := map[string]any{
		"model":      model,
		"prompt":     prompt,
		"stream":     false,
		"keep_alive": "2m",
		"options":    map[string]any{"temperature": 0, "top_p": 0.1, "num_predict": 512},
	}
	request := *c
	client := *c.HTTPClient
	client.Timeout = 0 // the caller's context bounds inference time
	request.HTTPClient = &client
	generate := func(format any) (string, error) {
		body["format"] = format
		var out struct {
			Response string `json:"response"`
		}
		if err := request.doJSON(ctx, http.MethodPost, "/api/generate", body, &out); err != nil {
			return "", err
		}
		return out.Response, nil
	}
	response, err := generate(routingProposalSchema())
	if err != nil && isStructuredFormatRejection(err) {
		// Older Ollama builds may accept JSON mode but not the schema object in
		// `format`. Retain compatibility with JSON mode; PlanTask still retries
		// malformed output and validates every identifier before returning it.
		response, err = generate("json")
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(response) == "" {
		return "", errors.New("Ollama router model returned an empty response")
	}
	return response, nil
}

func isStructuredFormatRejection(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "http 400") &&
		(strings.Contains(message, "format") || strings.Contains(message, "schema"))
}

// routingProposalSchema uses Ollama's JSON-schema constrained output rather
// than the looser format="json" mode. The compact, closed schema reduces the
// chance that very small local models return truncated or incomplete route
// objects. Core still validates every identifier against live inventory.
func routingProposalSchema() map[string]any {
	step := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"capability_id": map[string]any{"type": "string"},
			"backend_id":    map[string]any{"type": "string"},
			"model":         map[string]any{"type": "string"},
			"purpose":       map[string]any{"type": "string"},
			"rationale":     map[string]any{"type": "string"},
		},
		"required":             []string{"capability_id", "backend_id", "model", "purpose", "rationale"},
		"additionalProperties": false,
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"intent":               map[string]any{"type": "string"},
			"summary":              map[string]any{"type": "string"},
			"steps":                map[string]any{"type": "array", "items": step},
			"missing_integrations": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"clarification":        map[string]any{"type": "string"},
			"confidence":           map[string]any{"type": "number", "minimum": 0, "maximum": 1},
		},
		"required":             []string{"intent", "summary", "steps", "missing_integrations", "clarification", "confidence"},
		"additionalProperties": false,
	}
}

func (c *Client) ShowModel(ctx context.Context, name string) (ShowResponse, error) {
	var out ShowResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/show", map[string]any{"model": name}, &out)
	return out, err
}

type PullEvent struct {
	Status    string `json:"status"`
	Digest    string `json:"digest,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Completed int64  `json:"completed,omitempty"`
	Error     string `json:"error,omitempty"`
}

// Pull streams Ollama's newline-delimited JSON status events. Ollama owns the
// storage location; this client never copies model blobs itself.
func (c *Client) Pull(ctx context.Context, model string, onProgress func(PullEvent)) error {
	body, _ := json.Marshal(map[string]any{"model": model, "stream": true})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint("/api/pull"), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := *c.HTTPClient
	client.Timeout = 0 // the request context controls the long-running pull
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("start model pull from %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return fmt.Errorf("Ollama pull returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	s := bufio.NewScanner(resp.Body)
	s.Buffer(make([]byte, 64*1024), 4*1024*1024)
	seenSuccess := false
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" {
			continue
		}
		var ev PullEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			return fmt.Errorf("decode Ollama pull event: %w", err)
		}
		if ev.Error != "" {
			return errors.New(ev.Error)
		}
		if strings.EqualFold(ev.Status, "success") {
			seenSuccess = true
		}
		if onProgress != nil {
			onProgress(ev)
		}
	}
	if err := s.Err(); err != nil {
		return fmt.Errorf("read Ollama pull stream: %w", err)
	}
	if !seenSuccess {
		return errors.New("Ollama closed the pull stream before reporting success")
	}
	return nil
}

func (c *Client) DeleteModel(ctx context.Context, name string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/delete", map[string]any{"model": name}, nil)
}

func ValidateModelName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("model name is required")
	}
	if len(name) > 200 {
		return errors.New("model name is too long")
	}
	if strings.ContainsAny(name, " \t\r\n\\") {
		return errors.New("model name must not contain whitespace or backslashes")
	}
	if _, err := url.ParseRequestURI("/" + name); err != nil {
		return fmt.Errorf("invalid model name: %w", err)
	}
	// Model identifiers may include an organization path (for example
	// namespace/model:tag), but path traversal components are never valid.
	for _, segment := range strings.Split(name, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return errors.New("model name contains an invalid path segment")
		}
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._:-/", r)) {
			return fmt.Errorf("model name contains unsupported character %q", r)
		}
	}
	return nil
}


// NormalizeModelName returns Ollama's canonical model identifier. Ollama treats
// an omitted tag as the default "latest" tag; making that implicit tag explicit
// keeps pull requests, inventories, assignments and deletion checks consistent.
func NormalizeModelName(name string) string {
	name = strings.TrimSpace(name)
	lastSlash := strings.LastIndex(name, "/")
	if strings.LastIndex(name, ":") <= lastSlash {
		return name + ":latest"
	}
	return name
}
