package ownership

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const CurrentLedgerVersion = 1

// ResourceKind identifies what kind of Romy-owned resource an ownership record attests.
type ResourceKind string

const (
	ResourceModelArtifact ResourceKind = "model_artifact"
	ResourceModelStore    ResourceKind = "model_store"
	ResourceRuntime       ResourceKind = "runtime"
)

// OriginKind records how Romy established ownership over a resource.
// Registration, a URL, or an external discovery observation is never sufficient
// on its own; ownership requires an explicit installation, verified import copy,
// prepared managed store, or verified managed runtime attestation.
type OriginKind string

const (
	OriginImported          OriginKind = "romy_imported"
	OriginInstalled         OriginKind = "romy_installed"
	OriginStorePrepared     OriginKind = "romy_store_prepared"
	OriginRuntimeRegistered OriginKind = "romy_runtime_registered"
	OriginRuntimeAttested   OriginKind = "romy_runtime_attested"
)

// SourceDisposition records what happened to the external original after an import.
// No external original is ever removed by default or during copy.
type SourceDisposition string

const (
	DispositionNone               SourceDisposition = "none"
	DispositionRetained           SourceDisposition = "retained"
	DispositionRemovedAfterVerify SourceDisposition = "removed_after_verify"
)

// VerificationStatus represents the result of mechanically checking an ownership claim.
type VerificationStatus string

const (
	StatusVerified         VerificationStatus = "verified"
	StatusLegacyUnattested VerificationStatus = "legacy_unattested"
	StatusUnowned          VerificationStatus = "unowned"
	StatusFailed           VerificationStatus = "failed"
)

// Record is a durable ownership attestation for a Romy-owned resource.
type Record struct {
	ID                 string            `json:"id"`
	ResourceKind       ResourceKind      `json:"resource_kind"`
	Provider           string            `json:"provider"`
	BackendID          string            `json:"backend_id,omitempty"`
	Label              string            `json:"label,omitempty"`
	TargetPath         string            `json:"target_path"`
	Format             string            `json:"format,omitempty"`
	OriginKind         OriginKind        `json:"origin_kind"`
	SourcePath         string            `json:"source_path,omitempty"`
	SourceDisposition  SourceDisposition `json:"source_disposition"`
	SHA256             string            `json:"sha256,omitempty"`
	SizeBytes          int64             `json:"size_bytes,omitempty"`
	Device             uint64            `json:"device,omitempty"`
	Inode              uint64            `json:"inode,omitempty"`
	EstablishedBy      string            `json:"established_by"`
	EstablishedAt      time.Time         `json:"established_at"`
	VerifiedAt         time.Time         `json:"verified_at,omitempty"`
	VerificationMethod string            `json:"verification_method,omitempty"`
	Detail             string            `json:"detail,omitempty"`
}

// ImportStatus tracks the lifecycle of an explicit Manage-only local import.
type ImportStatus string

const (
	ImportQueued                ImportStatus = "queued"
	ImportCopying               ImportStatus = "copying"
	ImportVerifying             ImportStatus = "verifying"
	ImportVerifiedRetained      ImportStatus = "verified_retained"
	ImportVerifiedSourceRemoved ImportStatus = "verified_source_removed"
	ImportFailed                ImportStatus = "failed"
	ImportCancelled             ImportStatus = "cancelled"
)

// ImportRecord tracks one explicit user-approved local model artifact import
// into Romy's managed storage, plus any separately confirmed post-verification
// removal of the original file.
type ImportRecord struct {
	ID                string       `json:"id"`
	JobID             string       `json:"job_id,omitempty"`
	Provider          string       `json:"provider"`
	Format            string       `json:"format"`
	Filename          string       `json:"filename"`
	SourcePath        string       `json:"source_path"`
	SourceSHA256      string       `json:"source_sha256,omitempty"`
	SourceSizeBytes   int64        `json:"source_size_bytes"`
	SourceDevice      uint64       `json:"source_device,omitempty"`
	SourceInode       uint64       `json:"source_inode,omitempty"`
	DestinationPath   string       `json:"destination_path"`
	DestinationStore  string       `json:"destination_store_id,omitempty"`
	DestinationSHA256 string       `json:"destination_sha256,omitempty"`
	DestinationDevice uint64       `json:"destination_device,omitempty"`
	DestinationInode  uint64       `json:"destination_inode,omitempty"`
	OwnershipRecordID string       `json:"ownership_record_id,omitempty"`
	Status            ImportStatus `json:"status"`
	Message           string       `json:"message,omitempty"`
	Error             string       `json:"error,omitempty"`
	CreatedAt         time.Time    `json:"created_at"`
	UpdatedAt         time.Time    `json:"updated_at"`
	VerifiedAt        time.Time    `json:"verified_at,omitempty"`
	RemovedSourceAt   time.Time    `json:"removed_source_at,omitempty"`
}

// DeclinedCandidate records a user's explicit choice to decline an offered
// passive discovery or import candidate in Manage.
type DeclinedCandidate struct {
	CandidateID string    `json:"candidate_id"`
	Kind        string    `json:"kind,omitempty"`
	Label       string    `json:"label,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	DeclinedAt  time.Time `json:"declined_at"`
}

type ledgerData struct {
	Version  int                          `json:"version"`
	Records  map[string]Record            `json:"records"`
	Imports  map[string]ImportRecord      `json:"imports"`
	Declined map[string]DeclinedCandidate `json:"declined"`
}

// Ledger persists Romy's ownership attestations, Manage import history, and
// declined discovery offers atomically in Core's state directory.
type Ledger struct {
	mu   sync.RWMutex
	path string
	data ledgerData
}

// NewLedger loads or initializes the ownership ledger at path.
// When path is empty, the ledger operates in memory (useful in tests).
func NewLedger(path string) (*Ledger, error) {
	l := &Ledger{
		path: strings.TrimSpace(path),
		data: ledgerData{
			Version:  CurrentLedgerVersion,
			Records:  map[string]Record{},
			Imports:  map[string]ImportRecord{},
			Declined: map[string]DeclinedCandidate{},
		},
	}
	if l.path == "" {
		return l, nil
	}
	raw, err := os.ReadFile(l.path)
	if err == nil {
		if err := json.Unmarshal(raw, &l.data); err != nil {
			return nil, fmt.Errorf("decode ownership ledger %s: %w", l.path, err)
		}
		if l.data.Version > CurrentLedgerVersion {
			return nil, fmt.Errorf("ownership ledger version %d is newer than supported (%d)", l.data.Version, CurrentLedgerVersion)
		}
		if l.data.Version == 0 {
			l.data.Version = CurrentLedgerVersion
		}
		if l.data.Records == nil {
			l.data.Records = map[string]Record{}
		}
		if l.data.Imports == nil {
			l.data.Imports = map[string]ImportRecord{}
		}
		if l.data.Declined == nil {
			l.data.Declined = map[string]DeclinedCandidate{}
		}
		interrupted := false
		for id, imp := range l.data.Imports {
			if imp.Status == ImportQueued || imp.Status == ImportCopying || imp.Status == ImportVerifying {
				imp.Status = ImportFailed
				imp.Error = "Romy restarted before this import completed verification; original file was left untouched"
				imp.Message = "Interrupted by Core restart"
				imp.UpdatedAt = time.Now().UTC()
				l.data.Imports[id] = imp
				interrupted = true
			}
		}
		if interrupted {
			if err := l.persistLocked(); err != nil {
				return nil, err
			}
		}
		return l, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read ownership ledger %s: %w", l.path, err)
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return nil, fmt.Errorf("create ownership ledger directory: %w", err)
	}
	return l, nil
}

func newRecordID(prefix string) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "-" + hex.EncodeToString(b), nil
}

// PutRecord inserts or replaces an ownership record.
func (l *Ledger) PutRecord(rec Record) (Record, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if strings.TrimSpace(rec.ID) == "" {
		id, err := newRecordID("own")
		if err != nil {
			return Record{}, err
		}
		rec.ID = id
	}
	if rec.EstablishedAt.IsZero() {
		rec.EstablishedAt = time.Now().UTC()
	}
	if rec.SourceDisposition == "" {
		rec.SourceDisposition = DispositionNone
	}
	prev, hadPrev := l.data.Records[rec.ID]
	l.data.Records[rec.ID] = rec
	if err := l.persistLocked(); err != nil {
		if hadPrev {
			l.data.Records[rec.ID] = prev
		} else {
			delete(l.data.Records, rec.ID)
		}
		return Record{}, err
	}
	return rec, nil
}

// UpsertRuntimeRecord records or refreshes the ownership attestation for a
// specific Romy-managed runtime backend.
func (l *Ledger) UpsertRuntimeRecord(rec Record) (Record, error) {
	rec.ResourceKind = ResourceRuntime
	rec.BackendID = strings.TrimSpace(rec.BackendID)
	if rec.BackendID == "" {
		return Record{}, errors.New("runtime ownership record requires backend_id")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for id, existing := range l.data.Records {
		if existing.ResourceKind == ResourceRuntime && existing.BackendID == rec.BackendID {
			rec.ID = id
			if rec.EstablishedAt.IsZero() {
				rec.EstablishedAt = existing.EstablishedAt
			}
			break
		}
	}
	if rec.ID == "" {
		rec.ID = "runtime:" + rec.BackendID
	}
	if rec.EstablishedAt.IsZero() {
		rec.EstablishedAt = time.Now().UTC()
	}
	if rec.SourceDisposition == "" {
		rec.SourceDisposition = DispositionNone
	}
	prev, hadPrev := l.data.Records[rec.ID]
	l.data.Records[rec.ID] = rec
	if err := l.persistLocked(); err != nil {
		if hadPrev {
			l.data.Records[rec.ID] = prev
		} else {
			delete(l.data.Records, rec.ID)
		}
		return Record{}, err
	}
	return rec, nil
}

// UpsertStoreRecord records or refreshes the ownership attestation for a
// Romy-prepared managed model store directory.
func (l *Ledger) UpsertStoreRecord(rec Record) (Record, error) {
	rec.ResourceKind = ResourceModelStore
	rec.TargetPath = strings.TrimSpace(rec.TargetPath)
	if rec.TargetPath == "" {
		return Record{}, errors.New("store ownership record requires target_path")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for id, existing := range l.data.Records {
		if existing.ResourceKind == ResourceModelStore && existing.TargetPath == rec.TargetPath {
			rec.ID = id
			if rec.EstablishedAt.IsZero() {
				rec.EstablishedAt = existing.EstablishedAt
			}
			break
		}
	}
	if rec.ID == "" {
		id, err := newRecordID("store")
		if err != nil {
			return Record{}, err
		}
		rec.ID = id
	}
	if rec.EstablishedAt.IsZero() {
		rec.EstablishedAt = time.Now().UTC()
	}
	if rec.SourceDisposition == "" {
		rec.SourceDisposition = DispositionNone
	}
	prev, hadPrev := l.data.Records[rec.ID]
	l.data.Records[rec.ID] = rec
	if err := l.persistLocked(); err != nil {
		if hadPrev {
			l.data.Records[rec.ID] = prev
		} else {
			delete(l.data.Records, rec.ID)
		}
		return Record{}, err
	}
	return rec, nil
}

// RemoveRuntimeRecord deletes the runtime attestation when a backend/runtime is removed.
func (l *Ledger) RemoveRuntimeRecord(backendID string) error {
	backendID = strings.TrimSpace(backendID)
	if backendID == "" {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	removed := map[string]Record{}
	for id, rec := range l.data.Records {
		if rec.ResourceKind == ResourceRuntime && rec.BackendID == backendID {
			removed[id] = rec
			delete(l.data.Records, id)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	if err := l.persistLocked(); err != nil {
		for id, rec := range removed {
			l.data.Records[id] = rec
		}
		return err
	}
	return nil
}

// GetRecord returns one ownership record by ID.
func (l *Ledger) GetRecord(id string) (Record, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	rec, ok := l.data.Records[id]
	return rec, ok
}

// FindRuntimeRecord returns the ownership record for a managed runtime backend.
func (l *Ledger) FindRuntimeRecord(backendID string) (Record, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, rec := range l.data.Records {
		if rec.ResourceKind == ResourceRuntime && rec.BackendID == backendID {
			return rec, true
		}
	}
	return Record{}, false
}

// FindArtifactByPath returns the ownership record matching a canonical target path.
func (l *Ledger) FindArtifactByPath(canonicalPath string) (Record, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, rec := range l.data.Records {
		if rec.ResourceKind == ResourceModelArtifact && rec.TargetPath == canonicalPath {
			return rec, true
		}
	}
	return Record{}, false
}

// ListRecords returns all ownership records sorted newest-first.
func (l *Ledger) ListRecords() []Record {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]Record, 0, len(l.data.Records))
	for _, rec := range l.data.Records {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].EstablishedAt.Equal(out[j].EstablishedAt) {
			return out[i].EstablishedAt.After(out[j].EstablishedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// UpdateRecord mutates an existing ownership record atomically.
func (l *Ledger) UpdateRecord(id string, fn func(*Record)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec, ok := l.data.Records[id]
	if !ok {
		return fmt.Errorf("ownership record %q not found", id)
	}
	prev := rec
	fn(&rec)
	l.data.Records[id] = rec
	if err := l.persistLocked(); err != nil {
		l.data.Records[id] = prev
		return err
	}
	return nil
}

// CreateImport inserts a new Manage-only import record.
func (l *Ledger) CreateImport(imp ImportRecord) (ImportRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if strings.TrimSpace(imp.ID) == "" {
		id, err := newRecordID("imp")
		if err != nil {
			return ImportRecord{}, err
		}
		imp.ID = id
	}
	now := time.Now().UTC()
	if imp.CreatedAt.IsZero() {
		imp.CreatedAt = now
	}
	imp.UpdatedAt = now
	if imp.Status == "" {
		imp.Status = ImportQueued
	}
	l.data.Imports[imp.ID] = imp
	if err := l.persistLocked(); err != nil {
		delete(l.data.Imports, imp.ID)
		return ImportRecord{}, err
	}
	return imp, nil
}

// UpdateImport mutates an existing import record atomically.
func (l *Ledger) UpdateImport(id string, fn func(*ImportRecord)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	imp, ok := l.data.Imports[id]
	if !ok {
		return fmt.Errorf("import record %q not found", id)
	}
	prev := imp
	fn(&imp)
	imp.UpdatedAt = time.Now().UTC()
	l.data.Imports[id] = imp
	if err := l.persistLocked(); err != nil {
		l.data.Imports[id] = prev
		return err
	}
	return nil
}

// GetImport returns one import record by ID.
func (l *Ledger) GetImport(id string) (ImportRecord, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	imp, ok := l.data.Imports[id]
	return imp, ok
}

// ListImports returns all import records sorted newest-first.
func (l *Ledger) ListImports() []ImportRecord {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]ImportRecord, 0, len(l.data.Imports))
	for _, imp := range l.data.Imports {
		out = append(out, imp)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// HasActiveImportForDestination prevents concurrent imports targeting the same destination file.
func (l *Ledger) HasActiveImportForDestination(destPath string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, imp := range l.data.Imports {
		if imp.DestinationPath == destPath &&
			(imp.Status == ImportQueued || imp.Status == ImportCopying || imp.Status == ImportVerifying) {
			return true
		}
	}
	return false
}

// DeclineCandidate records a user's explicit decline for a discovered resource candidate.
func (l *Ledger) DeclineCandidate(c DeclinedCandidate) (DeclinedCandidate, error) {
	c.CandidateID = strings.TrimSpace(c.CandidateID)
	if c.CandidateID == "" {
		return DeclinedCandidate{}, errors.New("candidate_id is required")
	}
	if c.DeclinedAt.IsZero() {
		c.DeclinedAt = time.Now().UTC()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	prev, hadPrev := l.data.Declined[c.CandidateID]
	l.data.Declined[c.CandidateID] = c
	if err := l.persistLocked(); err != nil {
		if hadPrev {
			l.data.Declined[c.CandidateID] = prev
		} else {
			delete(l.data.Declined, c.CandidateID)
		}
		return DeclinedCandidate{}, err
	}
	return c, nil
}

// RestoreCandidate removes a prior decline so the candidate is offered normally again.
func (l *Ledger) RestoreCandidate(candidateID string) error {
	candidateID = strings.TrimSpace(candidateID)
	if candidateID == "" {
		return errors.New("candidate_id is required")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	prev, exists := l.data.Declined[candidateID]
	if !exists {
		return fmt.Errorf("declined candidate %q not found", candidateID)
	}
	delete(l.data.Declined, candidateID)
	if err := l.persistLocked(); err != nil {
		l.data.Declined[candidateID] = prev
		return err
	}
	return nil
}

// IsDeclined reports whether a candidate ID was explicitly declined.
func (l *Ledger) IsDeclined(candidateID string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	_, ok := l.data.Declined[strings.TrimSpace(candidateID)]
	return ok
}

// ListDeclined returns all declined candidates sorted newest-first.
func (l *Ledger) ListDeclined() []DeclinedCandidate {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]DeclinedCandidate, 0, len(l.data.Declined))
	for _, c := range l.data.Declined {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].DeclinedAt.Equal(out[j].DeclinedAt) {
			return out[i].DeclinedAt.After(out[j].DeclinedAt)
		}
		return out[i].CandidateID < out[j].CandidateID
	})
	return out
}

func (l *Ledger) persistLocked() error {
	if l.path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(l.data, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return err
	}
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, l.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
