package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ComputeRetentionScore evaluates explicit multi-signal retention priority
// (0.0 to 1.0) rather than relying solely on file age. Signals include:
//   - owner pinning (always retained on SSD / eligible for hot tier)
//   - recency of last access
//   - reuse frequency
//   - importance & confirmation state
//   - inbound relationship references from newer records
func ComputeRetentionScore(rec Record, inboundRefs int, now time.Time, warmRetentionDays int) float64 {
	if rec.Pinned {
		return 1.0
	}
	if warmRetentionDays <= 0 {
		warmRetentionDays = 90
	}
	refTime := rec.LastAccessedAt
	if refTime.IsZero() {
		refTime = rec.UpdatedAt
	}
	if refTime.IsZero() {
		refTime = now
	}
	ageDays := now.Sub(refTime).Hours() / 24.0
	if ageDays < 0 {
		ageDays = 0
	}

	// Recency decays smoothly across warmRetentionDays.
	recency := math.Exp(-ageDays / float64(warmRetentionDays))

	// Reuse boost saturates cleanly via log scaling.
	reuseBoost := math.Min(0.35, math.Log1p(float64(rec.ReuseCount))*0.12)

	// Reference boost keeps foundational facts referenced by newer records warm.
	refBoost := math.Min(0.20, float64(inboundRefs)*0.07)

	// Importance & confirmation weighting.
	imp := rec.Importance
	if imp <= 0 {
		imp = 0.5
	}
	confBonus := 0.0
	switch rec.Provenance.Confirmation {
	case ConfirmConfirmed:
		confBonus = 0.08
	case ConfirmSuperseded:
		confBonus = -0.25
	case ConfirmTentative:
		confBonus = -0.10
	}

	score := recency*0.45 + imp*0.25 + reuseBoost + refBoost + confBonus
	if score < 0 {
		return 0
	}
	if score > 1 {
		return 1
	}
	return math.Round(score*1000) / 1000
}

// RunLifecyclePass executes Romy's multi-tier promotion/demotion lifecycle:
//  1. Enforces volatile RAM tmpfs capacity ceiling (LRU eviction).
//  2. Stages top hot/pinned/frequently-reused records into volatile RAM.
//  3. Safely demotes eligible old, unpinned, low-retention Warm SSD records to
//     Deep HDD using atomic copy + SHA-256 verification (failed move never loses data).
func (e *Engine) RunLifecyclePass(now time.Time) LifecycleReport {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rep := LifecycleReport{RanAt: now}
	if e == nil || e.store == nil {
		return rep
	}

	rep.HotEvicted = e.hot.EvictToBudget()

	records, err := e.store.QueryRecords(QueryFilter{Limit: 500})
	if err != nil {
		rep.Errors = append(rep.Errors, err.Error())
		return rep
	}
	inbound := e.store.InboundRelationCounts()
	warmDays := e.policy.EffectiveWarmRetentionDays()
	deepEnabled := strings.TrimSpace(e.deepDir) != ""

	for _, rec := range records {
		score := ComputeRetentionScore(rec, inbound[rec.ID], now, warmDays)
		ageDays := now.Sub(rec.LastAccessedAt).Hours() / 24.0

		// Stage high-value or pinned warm records into volatile RAM working memory.
		if rec.Tier != TierDeep && (rec.Pinned || score >= 0.72 || rec.ReuseCount >= 2) && !e.hot.Contains(rec.ID) {
			rec.RetentionScore = score
			rep.HotEvicted += e.hot.Stage(rec)
			rep.HotStaged++
		}

		// Promote deep records that became pinned or highly pertinent again.
		if rec.Tier == TierDeep && (rec.Pinned || score >= 0.65) {
			if err := e.PromoteRecordToWarm(rec.ID); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("promote %s: %v", rec.ID, err))
			} else {
				rep.PromotedWarm++
			}
			continue
		}

		// Demote unpinned, aged, low-retention warm records to Deep HDD when configured.
		if deepEnabled && rec.Tier == TierWarm && !rec.Pinned && ageDays >= float64(warmDays) && score < 0.35 {
			if err := e.DemoteRecordToDeep(rec.ID); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("demote %s: %v", rec.ID, err))
			} else {
				rep.DemotedDeep++
			}
			continue
		}
		rep.Skipped++
	}

	e.mu.Lock()
	t := now
	e.lastLifecycle = &t
	e.mu.Unlock()
	return rep
}

// DemoteRecordToDeep writes a verified archival bundle on Deep HDD before
// marking the record's tier as deep. The searchable metadata stays indexed in
// SQLite so deep records remain discoverable and promotable on demand.
func (e *Engine) DemoteRecordToDeep(recordID string) error {
	if strings.TrimSpace(e.deepDir) == "" {
		return errors.New("deep retention archive directory is not configured")
	}
	detail, found, err := e.store.GetRecord(recordID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("memory record %q not found", recordID)
	}
	if detail.Record.Pinned {
		return fmt.Errorf("memory record %q is pinned and cannot be demoted to deep retention", recordID)
	}

	deepRecordsDir := filepath.Join(e.deepDir, "deep-memory", "records")
	if err := os.MkdirAll(deepRecordsDir, 0o750); err != nil {
		return fmt.Errorf("create deep records directory: %w", err)
	}
	payload, err := json.MarshalIndent(detail, "", "  ")
	if err != nil {
		return err
	}
	expectedSum := sha256.Sum256(payload)
	archivePath := filepath.Join(deepRecordsDir, detail.Record.ID+".json")
	if err := atomicWriteFile(archivePath, payload, 0o640); err != nil {
		return fmt.Errorf("write deep archive bundle: %w", err)
	}
	// Verify integrity on Deep HDD before updating tier pointer.
	verifiedBytes, err := os.ReadFile(archivePath)
	if err != nil {
		return fmt.Errorf("verify deep archive readback: %w", err)
	}
	if sha256.Sum256(verifiedBytes) != expectedSum {
		return errors.New("deep archive integrity verification failed (SHA-256 mismatch)")
	}

	// If record has an original media file, safely copy + verify to Deep HDD too
	// (keeping the compact WebP preview on SSD for instant visual lookup!).
	if detail.Record.Media != nil && detail.Record.Media.OriginalPath != "" {
		if origBytes, rErr := os.ReadFile(detail.Record.Media.OriginalPath); rErr == nil && len(origBytes) > 0 {
			deepMediaDir := filepath.Join(e.deepDir, "deep-memory", "media")
			if mkErr := os.MkdirAll(deepMediaDir, 0o750); mkErr == nil {
				deepMediaPath := filepath.Join(deepMediaDir, filepath.Base(detail.Record.Media.OriginalPath))
				if wErr := atomicWriteFile(deepMediaPath, origBytes, 0o640); wErr == nil {
					if checkBytes, cErr := os.ReadFile(deepMediaPath); cErr == nil && sha256.Sum256(checkBytes) == sha256.Sum256(origBytes) {
						_ = e.store.SetMediaTier(detail.Record.Media.ID, TierDeep, deepMediaPath)
					}
				}
			}
		}
	}

	e.hot.Remove(detail.Record.ID)
	return e.store.SetRecordTier(detail.Record.ID, TierDeep, archivePath)
}

// PromoteRecordToWarm brings a Deep HDD record back to Warm SSD (verifying/restoring
// media if needed) and stages it into Volatile RAM working memory.
func (e *Engine) PromoteRecordToWarm(recordID string) error {
	detail, found, err := e.store.GetRecord(recordID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("memory record %q not found", recordID)
	}
	if detail.Record.Media != nil && detail.Record.Media.ArchivedPath != "" {
		// Restore original back to Warm SSD if missing there.
		if _, statErr := os.Stat(detail.Record.Media.OriginalPath); errors.Is(statErr, os.ErrNotExist) {
			if raw, rErr := os.ReadFile(detail.Record.Media.ArchivedPath); rErr == nil {
				_ = atomicWriteFile(detail.Record.Media.OriginalPath, raw, 0o640)
			}
		}
		_ = e.store.SetMediaTier(detail.Record.Media.ID, TierWarm, detail.Record.Media.ArchivedPath)
	}
	if err := e.store.SetRecordTier(detail.Record.ID, TierWarm, detail.Record.ArchivedPath); err != nil {
		return err
	}
	detail.Record.Tier = TierWarm
	e.hot.Stage(detail.Record)
	return nil
}

// ReadMediaBytes loads either the WebP representation ("webp", default) or the
// original full-resolution asset ("original"), transparently falling back to
// Deep HDD archived originals if demoted.
func (e *Engine) ReadMediaBytes(mediaID, variant string) ([]byte, string, string, error) {
	m, found, err := e.store.GetMedia(mediaID)
	if err != nil {
		return nil, "", "", err
	}
	if !found {
		return nil, "", "", fmt.Errorf("media asset %q not found", mediaID)
	}
	variant = strings.ToLower(strings.TrimSpace(variant))
	if variant == "" {
		variant = "webp"
	}

	if variant == "webp" && m.WebPPath != "" {
		if data, rErr := os.ReadFile(m.WebPPath); rErr == nil && len(data) > 0 {
			return data, "image/webp", strings.TrimSuffix(m.Filename, filepath.Ext(m.Filename)) + ".webp", nil
		}
	}

	// Original path on Warm SSD first, then Deep HDD archive fallback.
	if m.OriginalPath != "" {
		if data, rErr := os.ReadFile(m.OriginalPath); rErr == nil && len(data) > 0 {
			return data, m.MimeType, m.Filename, nil
		}
	}
	if m.ArchivedPath != "" {
		if data, rErr := os.ReadFile(m.ArchivedPath); rErr == nil && len(data) > 0 {
			return data, m.MimeType, m.Filename, nil
		}
	}
	return nil, "", "", fmt.Errorf("media file for %q could not be read from warm or deep storage", mediaID)
}

func sha256Hex(raw []byte) string {
	s := sha256.Sum256(raw)
	return hex.EncodeToString(s[:])
}
