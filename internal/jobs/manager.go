package jobs

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Job struct {
	ID             string    `json:"id"`
	Type           string    `json:"type"`
	Name           string    `json:"name"`
	BackendID      string    `json:"backend_id,omitempty"`
	Model          string    `json:"model,omitempty"`
	StoreID        string    `json:"store_id,omitempty"`
	StorePath      string    `json:"store_path,omitempty"`
	StoreConsumers []string  `json:"store_consumers,omitempty"`
	Status         string    `json:"status"` // queued, running, cancelling, succeeded, failed, cancelled
	Message        string    `json:"message,omitempty"`
	Progress       float64   `json:"progress"`
	BytesCompleted int64     `json:"bytes_completed,omitempty"`
	BytesTotal     int64     `json:"bytes_total,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	StartedAt      time.Time `json:"started_at,omitempty"`
	FinishedAt     time.Time `json:"finished_at,omitempty"`
	Error          string    `json:"error,omitempty"`
	Input          json.RawMessage `json:"input,omitempty"`
	Result         json.RawMessage `json:"result,omitempty"`
}

type Manager struct {
	mu   sync.RWMutex
	path string
	jobs map[string]Job
}

func NewManager(path string) (*Manager, error) {
	m := &Manager{path: path, jobs: map[string]Job{}}
	if path == "" {
		return m, nil
	}
	b, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(b, &m.jobs); err != nil {
			return nil, fmt.Errorf("read job history: %w", err)
		}
		for id, j := range m.jobs {
			if isActive(j.Status) {
				j.Status = "failed"
				j.Error = "Romy restarted before this job reached a recorded completion state"
				j.Message = "Interrupted by application restart; inspect the backend before retrying"
				j.UpdatedAt = time.Now().UTC()
				j.FinishedAt = j.UpdatedAt
				m.jobs[id] = j
			}
		}
		if err := m.persistLocked(); err != nil {
			return nil, err
		}
		return m, nil
	}
	if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read job history: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return m, nil
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (m *Manager) Create(j Job) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.createLocked(j)
}

// CreateModelPull atomically prevents two callers from starting the same model
// download against the same backend at the same time. The check and creation
// happen under one lock so concurrent API requests cannot race each other.
func (m *Manager) CreateModelPull(j Job) (Job, error) {
	if j.Type != "model.install" || strings.TrimSpace(j.BackendID) == "" || strings.TrimSpace(j.Model) == "" {
		return Job{}, fmt.Errorf("model pull job requires type model.install, backend id and model")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.jobs {
		if existing.Type != "model.install" || !isActive(existing.Status) {
			continue
		}
		if !sameModelIdentifier(existing.Model, j.Model) {
			continue
		}
		// When the store is known, backend identity is not sufficient: two
		// endpoints may write to the same physical provider store.
		if j.StoreID != "" && existing.StoreID != "" && existing.StoreID == j.StoreID {
			return Job{}, fmt.Errorf("a download for model %q is already active in shared store %q", j.Model, j.StoreID)
		}
		// Preserve the original backend-scoped behavior for legacy jobs that
		// predate store identity or for endpoints whose storage is unknown.
		if (j.StoreID == "" || existing.StoreID == "") && existing.BackendID == j.BackendID {
			return Job{}, fmt.Errorf("a download for model %q is already active on backend %q", j.Model, j.BackendID)
		}
	}
	return m.createLocked(j)
}

func (m *Manager) createLocked(j Job) (Job, error) {
	id, err := newID()
	if err != nil {
		return Job{}, err
	}
	now := time.Now().UTC()
	j.ID = id
	j.Status = "queued"
	j.CreatedAt = now
	j.UpdatedAt = now
	m.jobs[id] = j
	if err := m.persistLocked(); err != nil {
		delete(m.jobs, id)
		return Job{}, err
	}
	return j, nil
}

func (m *Manager) Update(id string, fn func(*Job)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return fmt.Errorf("job %s not found", id)
	}
	fn(&j)
	j.UpdatedAt = time.Now().UTC()
	m.jobs[id] = j
	return m.persistLocked()
}

func (m *Manager) Get(id string) (Job, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	j, ok := m.jobs[id]
	j.StoreConsumers = append([]string(nil), j.StoreConsumers...)
	return j, ok
}

func (m *Manager) List(status string, limit int) []Job {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		j.StoreConsumers = append([]string(nil), j.StoreConsumers...)
		if status == "" || j.Status == status {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func sameModelIdentifier(left, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if strings.EqualFold(left, right) {
		return true
	}
	// Ollama treats an omitted tag as :latest. Job history can contain either
	// spelling, so duplicate protection must use the same provider identity.
	return strings.EqualFold(
		normalizeDefaultModelTag(left),
		normalizeDefaultModelTag(right),
	)
}

func normalizeDefaultModelTag(model string) string {
	if model == "" {
		return model
	}
	lastSlash := strings.LastIndex(model, "/")
	if strings.LastIndex(model, ":") <= lastSlash {
		return model + ":latest"
	}
	return model
}

func (m *Manager) HasActiveModelPull(backendID, model string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, j := range m.jobs {
		if j.Type == "model.install" && j.BackendID == backendID && sameModelIdentifier(j.Model, model) && isActive(j.Status) {
			return true
		}
	}
	return false
}

// HasActiveStoreModelPull checks every active install job associated with a
// physical provider store, independent of the endpoint used for the pull.
func (m *Manager) HasActiveStoreModelPull(storeID, model string) bool {
	if strings.TrimSpace(storeID) == "" {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, j := range m.jobs {
		if j.Type == "model.install" && j.StoreID == storeID && sameModelIdentifier(j.Model, model) && isActive(j.Status) {
			return true
		}
	}
	return false
}

func (m *Manager) HasActiveBackendJobs(backendID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, j := range m.jobs {
		if j.BackendID == backendID && isActive(j.Status) {
			return true
		}
	}
	return false
}

func isActive(status string) bool {
	return status == "queued" || status == "running" || status == "cancelling"
}

func (m *Manager) persistLocked() error {
	if m.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(m.jobs, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
