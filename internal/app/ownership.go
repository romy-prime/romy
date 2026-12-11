package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"romy/internal/config"
	"romy/internal/ownership"
	"romy/internal/storage"
)

// OwnershipSummary is the read-only snapshot of Romy's ownership ledger,
// per-runtime verification state, Manage import history, and declined offers.
type OwnershipSummary struct {
	ManagedRoots []string                           `json:"managed_roots"`
	Runtimes     []ownership.RuntimeOwnershipStatus `json:"runtimes"`
	Records      []ownership.Record                 `json:"records"`
	Imports      []ownership.ImportRecord           `json:"imports"`
	Declined     []ownership.DeclinedCandidate      `json:"declined"`
	Policy       map[string]bool                    `json:"policy"`
}

// OwnershipVerifyReport is returned by POST /api/v1/ownership/verify after
// mechanically checking ledger records and managed runtimes against disk.
type OwnershipVerifyReport struct {
	CheckedAt    time.Time                          `json:"checked_at"`
	ManagedRoots []string                           `json:"managed_roots"`
	Results      []ownership.VerificationResult     `json:"results"`
	Runtimes     []ownership.RuntimeOwnershipStatus `json:"runtimes"`
	Verified     int                                `json:"verified"`
	Failed       int                                `json:"failed"`
	Unattested   int                                `json:"legacy_unattested"`
}

func ownershipPolicyMap() map[string]bool {
	return map[string]bool{
		"romy_operates_only_owned_resources":              true,
		"discovery_never_grants_permission":               true,
		"import_is_manage_only":                           true,
		"original_never_removed_by_default":               true,
		"removal_requires_separate_verified_confirmation": true,
	}
}

// ManagedStorageRoots returns the canonical directory roots considered Romy-owned
// model storage (ModelStorage.Root plus any enabled managed provider stores).
func (s *Service) ManagedStorageRoots() []string {
	cfg := s.Config.Snapshot()
	seen := map[string]bool{}
	roots := make([]string, 0, 1+len(cfg.ModelStorage.Stores))
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		canonical, err := storage.CanonicalPath(raw)
		if err != nil {
			return
		}
		if seen[canonical] {
			return
		}
		seen[canonical] = true
		roots = append(roots, canonical)
	}
	add(cfg.ModelStorage.Root.Path)
	for _, store := range cfg.ModelStorage.Stores {
		if store.Enabled && store.Managed {
			add(store.Path)
		}
	}
	sort.Strings(roots)
	return roots
}

// RuntimeOwnershipStatus evaluates the current verifiable ownership proof for
// one configured backend without probing external endpoints.
func (s *Service) RuntimeOwnershipStatus(backendID string) (ownership.RuntimeOwnershipStatus, bool) {
	cfg := s.Config.Snapshot()
	var backend config.Backend
	found := false
	for _, b := range cfg.Backends {
		if b.ID == backendID {
			backend = b
			found = true
			break
		}
	}
	if !found {
		return ownership.RuntimeOwnershipStatus{}, false
	}
	return s.evaluateRuntimeOwnership(cfg, backend, s.ManagedStorageRoots()), true
}

// AllRuntimeOwnershipStatuses evaluates ownership proof for every configured backend.
func (s *Service) AllRuntimeOwnershipStatuses() []ownership.RuntimeOwnershipStatus {
	cfg := s.Config.Snapshot()
	roots := s.ManagedStorageRoots()
	out := make([]ownership.RuntimeOwnershipStatus, 0, len(cfg.Backends))
	for _, b := range cfg.Backends {
		out = append(out, s.evaluateRuntimeOwnership(cfg, b, roots))
	}
	return out
}

func (s *Service) evaluateRuntimeOwnership(cfg config.Config, backend config.Backend, managedRoots []string) ownership.RuntimeOwnershipStatus {
	status := ownership.RuntimeOwnershipStatus{
		BackendID:  backend.ID,
		Provider:   backend.Provider,
		Name:       backend.Name,
		Management: "external",
		Status:     ownership.StatusUnowned,
		Detail:     "External registration (observation-only); Romy does not own, probe, or operate this resource",
	}

	var runtimeCfg *config.ProviderRuntime
	for i := range cfg.Runtime.Providers {
		if cfg.Runtime.Providers[i].BackendID == backend.ID && strings.EqualFold(cfg.Runtime.Providers[i].Management, "managed") {
			runtimeCfg = &cfg.Runtime.Providers[i]
			break
		}
	}
	if runtimeCfg == nil {
		return status
	}

	status.Management = "managed"
	status.Executable = runtimeCfg.Executable
	storePath, _, _ := configuredModelStorePath(cfg, backend)
	status.StorePath = storePath
	if storePath != "" {
		within, _, _ := ownership.IsWithinManagedRoot(storePath, managedRoots)
		status.StoreWithinManaged = within
	}

	var rec ownership.Record
	hasRecord := false
	if s.Ownership != nil {
		rec, hasRecord = s.Ownership.FindRuntimeRecord(backend.ID)
	}
	if !hasRecord {
		status.Status = ownership.StatusLegacyUnattested
		status.Detail = "Managed runtime predates the ownership ledger; use Manage to attest and verify executable and model-store ownership"
		return status
	}

	status.RecordID = rec.ID
	status.OriginKind = rec.OriginKind
	status.VerifiedAt = rec.VerifiedAt

	resolvedExec, execErr := ownership.ResolveExecutable(runtimeCfg.Executable)
	if execErr != nil {
		status.Status = ownership.StatusFailed
		status.Detail = fmt.Sprintf("Managed runtime executable %q failed verification: %v", runtimeCfg.Executable, execErr)
		return status
	}
	if storePath != "" && !status.StoreWithinManaged {
		status.Status = ownership.StatusFailed
		status.Detail = fmt.Sprintf("Configured model store %q is outside Romy's managed model storage roots", storePath)
		return status
	}
	status.Status = ownership.StatusVerified
	if storePath != "" {
		status.Detail = fmt.Sprintf("Verified Romy-managed runtime (%s) using managed store %s", resolvedExec, storePath)
	} else {
		status.Detail = fmt.Sprintf("Verified Romy-managed runtime (%s)", resolvedExec)
	}
	return status
}

// OwnershipSnapshot returns the current ledger state and per-runtime ownership
// verification without re-hashing large artifact files on disk.
func (s *Service) OwnershipSnapshot() OwnershipSummary {
	summary := OwnershipSummary{
		ManagedRoots: s.ManagedStorageRoots(),
		Runtimes:     s.AllRuntimeOwnershipStatuses(),
		Records:      []ownership.Record{},
		Imports:      []ownership.ImportRecord{},
		Declined:     []ownership.DeclinedCandidate{},
		Policy:       ownershipPolicyMap(),
	}
	if s.Ownership != nil {
		summary.Records = s.Ownership.ListRecords()
		summary.Imports = s.Ownership.ListImports()
		summary.Declined = s.Ownership.ListDeclined()
	}
	return summary
}

// VerifyOwnership mechanically verifies every record in the ownership ledger
// (including managed-root containment, SHA-256 digests, and GGUF/Safetensors
// headers for model artifacts) and refreshes per-runtime ownership status.
func (s *Service) VerifyOwnership(ctx context.Context) OwnershipVerifyReport {
	now := time.Now().UTC()
	roots := s.ManagedStorageRoots()
	report := OwnershipVerifyReport{
		CheckedAt:    now,
		ManagedRoots: roots,
		Results:      []ownership.VerificationResult{},
		Runtimes:     s.AllRuntimeOwnershipStatuses(),
	}
	if s.Ownership != nil {
		for _, rec := range s.Ownership.ListRecords() {
			res := ownership.VerifyRecord(ctx, rec, roots)
			report.Results = append(report.Results, res)
			if res.Status == ownership.StatusVerified {
				report.Verified++
				_ = s.Ownership.UpdateRecord(rec.ID, func(r *ownership.Record) {
					r.VerifiedAt = res.CheckedAt
					r.VerificationMethod = res.VerificationMethod
					r.Detail = res.Detail
				})
			} else {
				report.Failed++
			}
		}
	}
	for _, rt := range report.Runtimes {
		if rt.Status == ownership.StatusLegacyUnattested {
			report.Unattested++
		}
	}
	return report
}

// AttestManagedRuntime verifies an already-registered Romy-managed runtime
// (for example, pre-existing ZN2 managed Ollama slots) and establishes its
// verifiable ownership record in the ledger. External backends are rejected.
func (s *Service) AttestManagedRuntime(backendID string) (ownership.RuntimeOwnershipStatus, error) {
	backendID = strings.TrimSpace(backendID)
	if backendID == "" {
		return ownership.RuntimeOwnershipStatus{}, errors.New("backend_id is required")
	}
	cfg := s.Config.Snapshot()
	var backend config.Backend
	found := false
	for _, b := range cfg.Backends {
		if b.ID == backendID {
			backend = b
			found = true
			break
		}
	}
	if !found {
		return ownership.RuntimeOwnershipStatus{}, fmt.Errorf("backend %q not found", backendID)
	}
	if err := requireManagedBackend(cfg, backendID); err != nil {
		return ownership.RuntimeOwnershipStatus{}, err
	}
	var runtimeCfg *config.ProviderRuntime
	for i := range cfg.Runtime.Providers {
		if cfg.Runtime.Providers[i].BackendID == backendID && strings.EqualFold(cfg.Runtime.Providers[i].Management, "managed") {
			runtimeCfg = &cfg.Runtime.Providers[i]
			break
		}
	}
	if runtimeCfg == nil {
		return ownership.RuntimeOwnershipStatus{}, fmt.Errorf("backend %q has no managed runtime registration", backendID)
	}
	resolvedExec, err := ownership.ResolveExecutable(runtimeCfg.Executable)
	if err != nil {
		return ownership.RuntimeOwnershipStatus{}, fmt.Errorf("cannot attest runtime %q: executable %q is not available: %w", backendID, runtimeCfg.Executable, err)
	}
	roots := s.ManagedStorageRoots()
	storePath, _, _ := configuredModelStorePath(cfg, backend)
	if storePath != "" {
		within, _, _ := ownership.IsWithinManagedRoot(storePath, roots)
		if !within {
			return ownership.RuntimeOwnershipStatus{}, fmt.Errorf("cannot attest runtime %q: configured model store %q is outside Romy's managed model storage root (%s)", backendID, storePath, cfg.ModelStorage.Root.Path)
		}
	}
	if s.Ownership != nil {
		now := time.Now().UTC()
		detail := fmt.Sprintf("Attested managed runtime executable %s", resolvedExec)
		if storePath != "" {
			detail += fmt.Sprintf(" with managed store %s", storePath)
		}
		if _, err := s.Ownership.UpsertRuntimeRecord(ownership.Record{
			ResourceKind:       ownership.ResourceRuntime,
			Provider:           backend.Provider,
			BackendID:          backend.ID,
			Label:              backend.Name,
			TargetPath:         runtimeCfg.Executable,
			Format:             "runtime",
			OriginKind:         ownership.OriginRuntimeAttested,
			SourceDisposition:  ownership.DispositionNone,
			EstablishedBy:      "manage-attest",
			EstablishedAt:      now,
			VerifiedAt:         now,
			VerificationMethod: "runtime-executable+managed-store-check",
			Detail:             detail,
		}); err != nil {
			return ownership.RuntimeOwnershipStatus{}, err
		}
	}
	status, _ := s.RuntimeOwnershipStatus(backendID)
	return status, nil
}

func (s *Service) recordRuntimeOwnership(backendID string, origin ownership.OriginKind, establishedBy string) {
	if s.Ownership == nil {
		return
	}
	cfg := s.Config.Snapshot()
	var backend config.Backend
	var runtimeCfg config.ProviderRuntime
	foundBackend := false
	foundRuntime := false
	for _, b := range cfg.Backends {
		if b.ID == backendID {
			backend = b
			foundBackend = true
			break
		}
	}
	for _, rt := range cfg.Runtime.Providers {
		if rt.BackendID == backendID && strings.EqualFold(rt.Management, "managed") {
			runtimeCfg = rt
			foundRuntime = true
			break
		}
	}
	if !foundBackend || !foundRuntime {
		return
	}
	now := time.Now().UTC()
	var verifiedAt time.Time
	detail := fmt.Sprintf("Registered Romy-managed %s runtime (%s)", backend.Provider, runtimeCfg.Executable)
	if resolvedExec, err := ownership.ResolveExecutable(runtimeCfg.Executable); err == nil {
		verifiedAt = now
		detail = fmt.Sprintf("Registered and verified executable %s", resolvedExec)
	}
	_, _ = s.Ownership.UpsertRuntimeRecord(ownership.Record{
		ResourceKind:       ownership.ResourceRuntime,
		Provider:           backend.Provider,
		BackendID:          backend.ID,
		Label:              backend.Name,
		TargetPath:         runtimeCfg.Executable,
		Format:             "runtime",
		OriginKind:         origin,
		SourceDisposition:  ownership.DispositionNone,
		EstablishedBy:      establishedBy,
		EstablishedAt:      now,
		VerifiedAt:         verifiedAt,
		VerificationMethod: "runtime-executable+managed-store-check",
		Detail:             detail,
	})
}

func (s *Service) recordPreparedStoreOwnership() {
	if s.Ownership == nil {
		return
	}
	settings := s.ModelStorage()
	now := time.Now().UTC()
	if canonicalRoot, err := storage.CanonicalPath(settings.Root.Path); err == nil {
		if info, statErr := os.Stat(canonicalRoot); statErr == nil && info.IsDir() {
			dev, ino, _ := storage.FileIdentity(info)
			_, _ = s.Ownership.UpsertStoreRecord(ownership.Record{
				ResourceKind:       ownership.ResourceModelStore,
				Provider:           "romy",
				Label:              settings.Root.Label,
				TargetPath:         canonicalRoot,
				Format:             "directory",
				OriginKind:         ownership.OriginStorePrepared,
				SourceDisposition:  ownership.DispositionNone,
				Device:             dev,
				Inode:              ino,
				EstablishedBy:      "store-prepare",
				EstablishedAt:      now,
				VerifiedAt:         now,
				VerificationMethod: "managed-root+directory-check",
				Detail:             "Prepared Romy managed model storage root",
			})
		}
	}
	for _, store := range settings.Stores {
		if !store.Enabled || !store.Managed || store.ReadOnly {
			continue
		}
		canonicalPath, err := storage.CanonicalPath(store.Path)
		if err != nil {
			continue
		}
		info, statErr := os.Stat(canonicalPath)
		if statErr != nil || !info.IsDir() {
			continue
		}
		dev, ino, _ := storage.FileIdentity(info)
		_, _ = s.Ownership.UpsertStoreRecord(ownership.Record{
			ResourceKind:       ownership.ResourceModelStore,
			Provider:           store.Provider,
			Label:              store.Label,
			TargetPath:         canonicalPath,
			Format:             "directory",
			OriginKind:         ownership.OriginStorePrepared,
			SourceDisposition:  ownership.DispositionNone,
			Device:             dev,
			Inode:              ino,
			EstablishedBy:      "store-prepare",
			EstablishedAt:      now,
			VerifiedAt:         now,
			VerificationMethod: "managed-root+directory-check",
			Detail:             fmt.Sprintf("Prepared Romy managed %s store", store.Provider),
		})
	}
}
