package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"romy/internal/config"
	"romy/internal/jobs"
	"romy/internal/ownership"
	"romy/internal/storage"
)

// ModelImportPreviewRequest inspects a user-selected local model file in Manage
// without modifying either the source file or Romy's managed store.
type ModelImportPreviewRequest struct {
	Provider        string `json:"provider,omitempty"`
	SourcePath      string `json:"source_path"`
	TargetSubdir    string `json:"target_subdir,omitempty"`
	DestinationName string `json:"destination_name,omitempty"`
}

// ModelImportPreview presents a non-mutating Manage-only import offer so the
// user can decline, import and leave the original in place, or (after verified
// copy completion) separately remove the original.
type ModelImportPreview struct {
	CandidateID               string                       `json:"candidate_id"`
	Provider                  string                       `json:"provider"`
	SourcePath                string                       `json:"source_path"`
	SourceFilename            string                       `json:"source_filename"`
	SourceSizeBytes           int64                        `json:"source_size_bytes"`
	Format                    string                       `json:"format"`
	Inspection                ownership.ArtifactInspection `json:"inspection"`
	DestinationPath           string                       `json:"destination_path"`
	DestinationStoreID        string                       `json:"destination_store_id"`
	DestinationExists         bool                         `json:"destination_exists"`
	AlreadyInsideManagedStore bool                         `json:"already_inside_managed_store"`
	SafeToImport              bool                         `json:"safe_to_import"`
	Warnings                  []string                     `json:"warnings,omitempty"`
	AvailableChoices          []string                     `json:"available_choices"`
	PolicyNote                string                       `json:"policy_note"`
}

// ModelImportRequest starts an explicitly approved copy of a local model file
// into Romy's managed storage. It never removes or mutates the source file.
type ModelImportRequest struct {
	Provider        string `json:"provider,omitempty"`
	SourcePath      string `json:"source_path"`
	TargetSubdir    string `json:"target_subdir,omitempty"`
	DestinationName string `json:"destination_name,omitempty"`
	Approved        bool   `json:"approved"`
}

// RemoveImportedSourceRequest explicitly authorizes removing the original
// external file ONLY after Romy has verified the imported copy is complete and
// usable inside Romy's managed storage.
type RemoveImportedSourceRequest struct {
	Approved          bool   `json:"approved"`
	ConfirmSourcePath string `json:"confirm_source_path"`
}

// DeclineCandidateRequest records an explicit user decline for a passive
// discovery or import candidate in Manage.
type DeclineCandidateRequest struct {
	CandidateID string `json:"candidate_id"`
	Kind        string `json:"kind,omitempty"`
	Label       string `json:"label,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// ModelImportStartResult returns the queued Manage import record and Core job.
type ModelImportStartResult struct {
	Import ownership.ImportRecord `json:"import"`
	Job    jobs.Job               `json:"job"`
}

// PreviewModelImport performs read-only validation of a local model artifact
// and computes its target destination inside Romy's managed model storage.
func (s *Service) PreviewModelImport(req ModelImportPreviewRequest) (ModelImportPreview, error) {
	if s == nil {
		return ModelImportPreview{}, errors.New("Romy Core service is not initialized")
	}
	rawSource := strings.TrimSpace(req.SourcePath)
	if rawSource == "" {
		return ModelImportPreview{}, errors.New("source_path is required")
	}
	expandedSource, err := config.ExpandUserPath(rawSource)
	if err != nil {
		return ModelImportPreview{}, fmt.Errorf("invalid source_path: %w", err)
	}
	insp, err := ownership.InspectModelArtifact(expandedSource)
	if err != nil {
		return ModelImportPreview{}, err
	}
	canonicalSource, err := storage.CanonicalPath(expandedSource)
	if err != nil {
		return ModelImportPreview{}, fmt.Errorf("resolve source_path: %w", err)
	}

	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "" {
		provider = defaultImportProviderForFormat(insp.Format)
	}
	if !isAllowedImportProvider(provider) {
		return ModelImportPreview{}, fmt.Errorf("unsupported import provider %q; supported: llama.cpp, comfyui", provider)
	}

	destStoreDir, storeID, err := s.resolveManagedImportDir(provider)
	if err != nil {
		return ModelImportPreview{}, err
	}
	subdir := strings.TrimSpace(req.TargetSubdir)
	if subdir == "" && provider == "comfyui" && insp.SuggestedSubdir != "" {
		subdir = insp.SuggestedSubdir
	}
	cleanSubdir, err := sanitizeRelativeSubdir(subdir)
	if err != nil {
		return ModelImportPreview{}, err
	}
	destName := strings.TrimSpace(req.DestinationName)
	if destName == "" {
		destName = filepath.Base(canonicalSource)
	}
	cleanName, err := sanitizeDestinationFilename(destName, filepath.Ext(canonicalSource))
	if err != nil {
		return ModelImportPreview{}, err
	}

	destDir := destStoreDir
	if cleanSubdir != "" {
		destDir = filepath.Join(destStoreDir, cleanSubdir)
	}
	destPath := filepath.Clean(filepath.Join(destDir, cleanName))

	// Ensure destination stays strictly inside Romy's managed storage root.
	managedRoots := s.ManagedStorageRoots()
	withinManaged, _, err := ownership.IsWithinManagedRoot(destPath, managedRoots)
	if err != nil || !withinManaged {
		return ModelImportPreview{}, fmt.Errorf("computed destination %q escapes Romy's managed model storage root", destPath)
	}

	srcWithinManaged, _, _ := ownership.IsWithinManagedRoot(canonicalSource, managedRoots)
	_, dstStatErr := os.Lstat(destPath)
	destExists := dstStatErr == nil

	warnings := make([]string, 0)
	safe := true
	if srcWithinManaged && canonicalSource == destPath {
		safe = false
		warnings = append(warnings, "Source file is already at this managed destination path")
	} else if srcWithinManaged {
		warnings = append(warnings, "Source file already resides under Romy's configured model storage root")
	}
	if destExists {
		safe = false
		warnings = append(warnings, fmt.Sprintf("Destination file %q already exists; Romy will not silently overwrite an existing model", destPath))
	}

	return ModelImportPreview{
		CandidateID:               "file:" + canonicalSource,
		Provider:                  provider,
		SourcePath:                canonicalSource,
		SourceFilename:            filepath.Base(canonicalSource),
		SourceSizeBytes:           insp.SizeBytes,
		Format:                    insp.Format,
		Inspection:                insp,
		DestinationPath:           destPath,
		DestinationStoreID:        storeID,
		DestinationExists:         destExists,
		AlreadyInsideManagedStore: srcWithinManaged,
		SafeToImport:              safe,
		Warnings:                  warnings,
		AvailableChoices: []string{
			"decline",
			"import_and_retain",
			"import_and_remove_after_verify",
		},
		PolicyNote: "Import copies into Romy's managed store, verifies SHA-256 and file format, and leaves the original file untouched. Removing the original is a separate explicit action available only after verification succeeds.",
	}, nil
}

// StartModelImport launches an explicitly approved background copy+verification
// job into Romy's managed model store. It never mutates or deletes the source.
func (s *Service) StartModelImport(req ModelImportRequest) (ModelImportStartResult, error) {
	if s == nil {
		return ModelImportStartResult{}, errors.New("Romy Core service is not initialized")
	}
	if !req.Approved {
		return ModelImportStartResult{}, errors.New("explicit user approval (approved: true) is required before importing a local model")
	}
	preview, err := s.PreviewModelImport(ModelImportPreviewRequest{
		Provider:        req.Provider,
		SourcePath:      req.SourcePath,
		TargetSubdir:    req.TargetSubdir,
		DestinationName: req.DestinationName,
	})
	if err != nil {
		return ModelImportStartResult{}, err
	}
	if !preview.SafeToImport {
		reason := "import preview is not safe to execute"
		if len(preview.Warnings) > 0 {
			reason = strings.Join(preview.Warnings, "; ")
		}
		return ModelImportStartResult{}, errors.New(reason)
	}
	if s.Ownership != nil && s.Ownership.HasActiveImportForDestination(preview.DestinationPath) {
		return ModelImportStartResult{}, fmt.Errorf("an import into %q is already in progress", preview.DestinationPath)
	}

	srcInfo, err := os.Lstat(preview.SourcePath)
	if err != nil {
		return ModelImportStartResult{}, fmt.Errorf("inspect source file: %w", err)
	}
	srcDev, srcIno, _ := storage.FileIdentity(srcInfo)

	job, err := s.Jobs.Create(jobs.Job{
		Type:       "model.import",
		Name:       "Import " + preview.SourceFilename + " (" + preview.Provider + ")",
		Model:      preview.SourceFilename,
		StoreID:    preview.DestinationStoreID,
		StorePath:  filepath.Dir(preview.DestinationPath),
		BytesTotal: preview.SourceSizeBytes,
		Message:    "Queued for verified copy into Romy managed model store (original will be left untouched)",
	})
	if err != nil {
		return ModelImportStartResult{}, err
	}

	impRecord := ownership.ImportRecord{
		JobID:            job.ID,
		Provider:         preview.Provider,
		Format:           preview.Format,
		Filename:         filepath.Base(preview.DestinationPath),
		SourcePath:       preview.SourcePath,
		SourceSizeBytes:  preview.SourceSizeBytes,
		SourceDevice:     srcDev,
		SourceInode:      srcIno,
		DestinationPath:  preview.DestinationPath,
		DestinationStore: preview.DestinationStoreID,
		Status:           ownership.ImportQueued,
		Message:          "Queued for verified copy into Romy managed storage",
	}
	if s.Ownership != nil {
		impRecord, err = s.Ownership.CreateImport(impRecord)
		if err != nil {
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Status = "failed"
				j.Error = err.Error()
				j.FinishedAt = time.Now().UTC()
			})
			return ModelImportStartResult{}, err
		}
	}

	importCtx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	s.pullsMu.Lock()
	if s.pullCancels == nil {
		s.pullCancels = make(map[string]context.CancelFunc)
	}
	s.pullCancels[job.ID] = cancel
	s.pullsMu.Unlock()

	go s.runModelImport(importCtx, job.ID, impRecord, cancel)

	return ModelImportStartResult{Import: impRecord, Job: job}, nil
}

func (s *Service) runModelImport(ctx context.Context, jobID string, imp ownership.ImportRecord, cancel context.CancelFunc) {
	defer cancel()
	defer func() {
		s.pullsMu.Lock()
		delete(s.pullCancels, jobID)
		s.pullsMu.Unlock()
	}()

	fail := func(msg string, err error) {
		isCancelled := errors.Is(err, context.Canceled)
		_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
			if isCancelled {
				j.Status = "cancelled"
				j.Error = ""
				j.Message = "Model import cancelled by user; original file was left untouched"
			} else {
				j.Status = "failed"
				j.Error = err.Error()
				j.Message = msg
			}
			j.FinishedAt = time.Now().UTC()
		})
		if s.Ownership != nil {
			_ = s.Ownership.UpdateImport(imp.ID, func(r *ownership.ImportRecord) {
				if isCancelled {
					r.Status = ownership.ImportCancelled
					r.Error = ""
					r.Message = "Cancelled by user; original file untouched"
				} else {
					r.Status = ownership.ImportFailed
					r.Error = err.Error()
					r.Message = msg
				}
			})
		}
	}

	now := time.Now().UTC()
	_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
		j.Status = "running"
		j.StartedAt = now
		j.Message = "Copying into Romy managed store"
	})
	if s.Ownership != nil {
		_ = s.Ownership.UpdateImport(imp.ID, func(r *ownership.ImportRecord) {
			r.Status = ownership.ImportCopying
			r.Message = "Copying source file into Romy managed store"
		})
	}

	destDir := filepath.Dir(imp.DestinationPath)
	if err := os.MkdirAll(destDir, 0o750); err != nil {
		fail("Could not create Romy managed destination directory", err)
		return
	}

	// Copy to temporary file inside destination directory while computing source SHA-256.
	srcFile, err := os.Open(imp.SourcePath)
	if err != nil {
		fail("Could not open source file for reading", err)
		return
	}
	tmpFile, err := os.CreateTemp(destDir, ".romy-import-*.tmp")
	if err != nil {
		srcFile.Close()
		fail("Could not create temporary file in Romy managed store", err)
		return
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	buf := make([]byte, 512*1024)
	var copied int64
	lastPersist := time.Time{}
	lastPercent := -1

	for {
		select {
		case <-ctx.Done():
			_ = tmpFile.Close()
			_ = srcFile.Close()
			fail("Model import cancelled", ctx.Err())
			return
		default:
		}
		n, readErr := srcFile.Read(buf)
		if n > 0 {
			if _, writeErr := tmpFile.Write(buf[:n]); writeErr != nil {
				_ = tmpFile.Close()
				_ = srcFile.Close()
				fail("Failed writing to Romy managed store", writeErr)
				return
			}
			_, _ = hasher.Write(buf[:n])
			copied += int64(n)
			nowTick := time.Now()
			pct := 0
			if imp.SourceSizeBytes > 0 {
				// Reserve 0..85% for copy and 85..100% for independent verification.
				pct = int(float64(copied) / float64(imp.SourceSizeBytes) * 85.0)
				if pct > 85 {
					pct = 85
				}
			}
			if nowTick.Sub(lastPersist) >= 400*time.Millisecond || pct > lastPercent {
				_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
					j.BytesCompleted = copied
					j.Progress = float64(pct)
					j.Message = "Copying into Romy managed store"
				})
				lastPersist = nowTick
				lastPercent = pct
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = tmpFile.Close()
			_ = srcFile.Close()
			fail("Failed reading source file", readErr)
			return
		}
	}
	_ = srcFile.Close()
	if err := tmpFile.Chmod(0o640); err != nil {
		_ = tmpFile.Close()
		fail("Failed setting permissions on imported copy", err)
		return
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		fail("Failed syncing imported copy to disk", err)
		return
	}
	if err := tmpFile.Close(); err != nil {
		fail("Failed closing imported copy", err)
		return
	}

	sourceSHA := hex.EncodeToString(hasher.Sum(nil))
	if copied != imp.SourceSizeBytes {
		fail("Source file size changed during copy", fmt.Errorf("expected %d bytes, copied %d bytes", imp.SourceSizeBytes, copied))
		return
	}

	// Atomically install into final destination without overwriting any existing file.
	if err := placeFileNoOverwrite(tmpPath, imp.DestinationPath); err != nil {
		fail("Destination file already exists or could not be finalized", err)
		return
	}
	cleanupTmp = false
	syncDirectoryBestEffort(destDir)

	// Independent post-copy verification phase.
	_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
		j.BytesCompleted = copied
		j.Progress = 90
		j.Message = "Verifying imported copy (SHA-256 and format integrity)"
	})
	if s.Ownership != nil {
		_ = s.Ownership.UpdateImport(imp.ID, func(r *ownership.ImportRecord) {
			r.Status = ownership.ImportVerifying
			r.SourceSHA256 = sourceSHA
			r.Message = "Verifying imported copy in Romy managed storage"
		})
	}

	removeFailedDest := func() {
		_ = os.Remove(imp.DestinationPath)
	}

	within, _, err := ownership.IsWithinManagedRoot(imp.DestinationPath, s.ManagedStorageRoots())
	if err != nil || !within {
		removeFailedDest()
		fail("Post-copy managed-root verification failed", errors.New("destination path is outside Romy's managed model storage root"))
		return
	}
	dstInfo, err := os.Lstat(imp.DestinationPath)
	if err != nil || !dstInfo.Mode().IsRegular() {
		removeFailedDest()
		fail("Post-copy file verification failed", fmt.Errorf("destination copy is missing or not a regular file: %v", err))
		return
	}
	dstDev, dstIno, dstHasID := storage.FileIdentity(dstInfo)
	if dstHasID && imp.SourceDevice == dstDev && imp.SourceInode == dstIno {
		removeFailedDest()
		fail("Post-copy isolation check failed", errors.New("destination resolves to the same filesystem inode as source"))
		return
	}
	dstSHA, dstSize, err := ownership.HashFileSHA256(ctx, imp.DestinationPath)
	if err != nil {
		removeFailedDest()
		fail("Post-copy SHA-256 verification failed", err)
		return
	}
	if dstSize != copied || !strings.EqualFold(dstSHA, sourceSHA) {
		removeFailedDest()
		fail("Post-copy SHA-256 verification mismatch", fmt.Errorf("expected %s (%d bytes), got %s (%d bytes)", sourceSHA, copied, dstSHA, dstSize))
		return
	}
	insp, err := ownership.InspectModelArtifact(imp.DestinationPath)
	if err != nil || !insp.Valid {
		removeFailedDest()
		fail("Post-copy format usability verification failed", fmt.Errorf("imported copy failed %s validation: %v", imp.Format, err))
		return
	}

	verifiedAt := time.Now().UTC()
	var ownRecID string
	if s.Ownership != nil {
		rec, putErr := s.Ownership.PutRecord(ownership.Record{
			ResourceKind:       ownership.ResourceModelArtifact,
			Provider:           imp.Provider,
			Label:              imp.Filename,
			TargetPath:         imp.DestinationPath,
			Format:             insp.Format,
			OriginKind:         ownership.OriginImported,
			SourcePath:         imp.SourcePath,
			SourceDisposition:  ownership.DispositionRetained,
			SHA256:             dstSHA,
			SizeBytes:          dstSize,
			Device:             dstDev,
			Inode:              dstIno,
			EstablishedBy:      "manage-import",
			EstablishedAt:      verifiedAt,
			VerifiedAt:         verifiedAt,
			VerificationMethod: "sha256+" + insp.Format + "-header+managed-root",
			Detail:             fmt.Sprintf("Imported and verified (%s); original retained untouched at %s", insp.Detail, imp.SourcePath),
		})
		if putErr != nil {
			fail("Import verified on disk, but failed to persist ownership ledger", putErr)
			return
		}
		ownRecID = rec.ID
		_ = s.Ownership.UpdateImport(imp.ID, func(r *ownership.ImportRecord) {
			r.Status = ownership.ImportVerifiedRetained
			r.SourceSHA256 = sourceSHA
			r.DestinationSHA256 = dstSHA
			r.DestinationDevice = dstDev
			r.DestinationInode = dstIno
			r.OwnershipRecordID = ownRecID
			r.VerifiedAt = verifiedAt
			r.Message = "Imported copy verified (SHA-256 + format). Original file left in place."
		})
	}

	_ = s.Jobs.Update(jobID, func(j *jobs.Job) {
		j.Status = "succeeded"
		j.Progress = 100
		j.BytesCompleted = dstSize
		j.Message = fmt.Sprintf("Verified Romy-owned copy at %s (SHA-256 %s…); original left untouched", imp.DestinationPath, dstSHA[:12])
		j.FinishedAt = verifiedAt
	})
}

// RemoveImportedSource removes the original external file ONLY after an
// explicit separate user confirmation and a fresh mechanical re-verification
// proving the Romy-owned copy is intact and usable inside Romy's managed store.
func (s *Service) RemoveImportedSource(ctx context.Context, importID string, req RemoveImportedSourceRequest) (ownership.ImportRecord, error) {
	if s == nil || s.Ownership == nil {
		return ownership.ImportRecord{}, errors.New("Romy ownership ledger is not initialized")
	}
	if !req.Approved {
		return ownership.ImportRecord{}, errors.New("explicit user approval (approved: true) is required before removing an original file")
	}
	imp, ok := s.Ownership.GetImport(strings.TrimSpace(importID))
	if !ok {
		return ownership.ImportRecord{}, fmt.Errorf("import record %q not found", importID)
	}
	if imp.Status == ownership.ImportVerifiedSourceRemoved {
		return imp, errors.New("original source file for this import was already removed")
	}
	if imp.Status != ownership.ImportVerifiedRetained {
		return ownership.ImportRecord{}, fmt.Errorf("cannot remove original source: import status is %q (must be verified_retained)", imp.Status)
	}
	confirmPath, err := config.ExpandUserPath(req.ConfirmSourcePath)
	if err != nil {
		return ownership.ImportRecord{}, fmt.Errorf("confirm_source_path must match the exact original source path: %w", err)
	}
	canonicalConfirm, err := storage.CanonicalPath(confirmPath)
	if err != nil {
		return ownership.ImportRecord{}, fmt.Errorf("resolve confirm_source_path: %w", err)
	}
	if canonicalConfirm != imp.SourcePath {
		return ownership.ImportRecord{}, fmt.Errorf("confirm_source_path %q does not match recorded import source %q", canonicalConfirm, imp.SourcePath)
	}

	// Re-verify the Romy-owned destination copy before touching the original.
	ownRec, ok := s.Ownership.GetRecord(imp.OwnershipRecordID)
	if !ok {
		return ownership.ImportRecord{}, fmt.Errorf("ownership record %q for imported copy is missing; refusing to remove original", imp.OwnershipRecordID)
	}
	verifyRes := ownership.VerifyRecord(ctx, ownRec, s.ManagedStorageRoots())
	if verifyRes.Status != ownership.StatusVerified {
		return ownership.ImportRecord{}, fmt.Errorf("Romy-owned copy failed pre-removal verification (%s); original file was NOT removed", verifyRes.Detail)
	}
	if !strings.EqualFold(verifyRes.ActualSHA256, imp.DestinationSHA256) {
		return ownership.ImportRecord{}, errors.New("Romy-owned copy SHA-256 no longer matches recorded import digest; original file was NOT removed")
	}

	// Verify the original source file is still a distinct regular file matching what was imported.
	srcInfo, err := os.Lstat(imp.SourcePath)
	if err != nil {
		return ownership.ImportRecord{}, fmt.Errorf("original source file cannot be verified before removal: %w", err)
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 || !srcInfo.Mode().IsRegular() {
		return ownership.ImportRecord{}, errors.New("original source path is no longer a regular file; refusing removal")
	}
	dstInfo, err := os.Lstat(imp.DestinationPath)
	if err != nil {
		return ownership.ImportRecord{}, fmt.Errorf("cannot stat Romy-owned copy: %w", err)
	}
	srcDev, srcIno, srcHasID := storage.FileIdentity(srcInfo)
	dstDev, dstIno, dstHasID := storage.FileIdentity(dstInfo)
	if srcHasID && dstHasID && srcDev == dstDev && srcIno == dstIno {
		return ownership.ImportRecord{}, errors.New("source and Romy-owned destination share the same filesystem inode; refusing removal")
	}
	currentSrcSHA, currentSrcSize, err := ownership.HashFileSHA256(ctx, imp.SourcePath)
	if err != nil {
		return ownership.ImportRecord{}, fmt.Errorf("failed to verify original file before removal: %w", err)
	}
	if currentSrcSize != imp.SourceSizeBytes || !strings.EqualFold(currentSrcSHA, imp.SourceSHA256) {
		return ownership.ImportRecord{}, errors.New("original source file changed after import; refusing to remove modified external file")
	}

	if err := os.Remove(imp.SourcePath); err != nil {
		return ownership.ImportRecord{}, fmt.Errorf("remove verified original file: %w", err)
	}

	removedAt := time.Now().UTC()
	_ = s.Ownership.UpdateRecord(ownRec.ID, func(r *ownership.Record) {
		r.SourceDisposition = ownership.DispositionRemovedAfterVerify
		r.VerifiedAt = verifyRes.CheckedAt
		r.Detail = fmt.Sprintf("Verified Romy-owned copy; original %s removed after separate confirmation at %s", imp.SourcePath, removedAt.Format(time.RFC3339))
	})
	_ = s.Ownership.UpdateImport(imp.ID, func(r *ownership.ImportRecord) {
		r.Status = ownership.ImportVerifiedSourceRemoved
		r.RemovedSourceAt = removedAt
		r.Message = "Original source file removed after independent re-verification of Romy-owned copy"
	})

	updated, _ := s.Ownership.GetImport(imp.ID)
	return updated, nil
}

// ListImports returns Manage-only import history sorted newest-first.
func (s *Service) ListImports() []ownership.ImportRecord {
	if s == nil || s.Ownership == nil {
		return []ownership.ImportRecord{}
	}
	return s.Ownership.ListImports()
}

// GetImport returns one Manage import record by ID.
func (s *Service) GetImport(id string) (ownership.ImportRecord, bool) {
	if s == nil || s.Ownership == nil {
		return ownership.ImportRecord{}, false
	}
	return s.Ownership.GetImport(id)
}

// DeclineDiscoveryCandidate records an explicit user decline for a passive
// discovery or import offer in Manage.
func (s *Service) DeclineDiscoveryCandidate(req DeclineCandidateRequest) (ownership.DeclinedCandidate, error) {
	if s == nil || s.Ownership == nil {
		return ownership.DeclinedCandidate{}, errors.New("Romy ownership ledger is not initialized")
	}
	return s.Ownership.DeclineCandidate(ownership.DeclinedCandidate{
		CandidateID: strings.TrimSpace(req.CandidateID),
		Kind:        strings.TrimSpace(req.Kind),
		Label:       strings.TrimSpace(req.Label),
		Reason:      strings.TrimSpace(req.Reason),
		DeclinedAt:  time.Now().UTC(),
	})
}

// RestoreDiscoveryCandidate clears a recorded decline so Manage offers it again.
func (s *Service) RestoreDiscoveryCandidate(candidateID string) error {
	if s == nil || s.Ownership == nil {
		return errors.New("Romy ownership ledger is not initialized")
	}
	return s.Ownership.RestoreCandidate(candidateID)
}

func (s *Service) resolveManagedImportDir(provider string) (string, string, error) {
	cfg := s.Config.Snapshot()
	for _, store := range cfg.ModelStorage.Stores {
		if store.Enabled && store.Managed && !store.ReadOnly && strings.EqualFold(store.Provider, provider) {
			canonical, err := storage.CanonicalPath(store.Path)
			if err != nil {
				return "", "", err
			}
			return canonical, store.ID, nil
		}
	}
	suggested, err := config.SuggestedProviderStorePath(cfg.ModelStorage.Root.Path, provider)
	if err != nil {
		return "", "", err
	}
	canonical, err := storage.CanonicalPath(suggested)
	if err != nil {
		return "", "", err
	}
	return canonical, provider + "-managed", nil
}

func defaultImportProviderForFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "gguf":
		return "llama.cpp"
	case "safetensors", "ckpt", "pt", "pth":
		return "comfyui"
	default:
		return "llama.cpp"
	}
}

func isAllowedImportProvider(provider string) bool {
	switch provider {
	case "llama.cpp", "comfyui":
		return true
	default:
		return false
	}
}

func sanitizeRelativeSubdir(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.ContainsRune(raw, 0) || strings.ContainsRune(raw, '\\') || filepath.IsAbs(raw) {
		return "", fmt.Errorf("invalid target_subdir %q", raw)
	}
	clean := filepath.Clean(raw)
	if clean == "." {
		return "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("target_subdir %q must not escape the managed store", raw)
	}
	for _, part := range strings.Split(filepath.ToSlash(clean), "/") {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return "", fmt.Errorf("invalid path segment %q in target_subdir", part)
		}
	}
	return clean, nil
}

func sanitizeDestinationFilename(name, requiredExt string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return "", fmt.Errorf("invalid destination filename %q", name)
	}
	if strings.ContainsAny(name, "/\\\x00") || filepath.Base(name) != name {
		return "", fmt.Errorf("destination filename %q must not contain path separators", name)
	}
	if requiredExt != "" && !strings.EqualFold(filepath.Ext(name), requiredExt) {
		return "", fmt.Errorf("destination filename %q must keep extension %s", name, requiredExt)
	}
	return name, nil
}

func placeFileNoOverwrite(tmpPath, destPath string) error {
	if err := os.Link(tmpPath, destPath); err == nil {
		_ = os.Remove(tmpPath)
		return nil
	} else if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("destination %q already exists", destPath)
	}
	if _, statErr := os.Lstat(destPath); statErr == nil {
		return fmt.Errorf("destination %q already exists", destPath)
	}
	return os.Rename(tmpPath, destPath)
}

func syncDirectoryBestEffort(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = f.Sync()
	_ = f.Close()
}
