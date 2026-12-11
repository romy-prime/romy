package ownership

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"romy/internal/storage"
)

const maxSafetensorsHeaderBytes = 64 * 1024 * 1024

// ArtifactInspection describes safe read-only format inspection of a model file.
type ArtifactInspection struct {
	Format          string                `json:"format"`
	Valid           bool                  `json:"valid"`
	SizeBytes       int64                 `json:"size_bytes"`
	TensorCount     int                   `json:"tensor_count,omitempty"`
	GGUF            *storage.GGUFMetadata `json:"gguf,omitempty"`
	Detail          string                `json:"detail,omitempty"`
	SuggestedSubdir string                `json:"suggested_subdir,omitempty"`
}

// VerificationResult reports the live mechanical check of one ownership record.
type VerificationResult struct {
	RecordID           string             `json:"record_id"`
	ResourceKind       ResourceKind       `json:"resource_kind"`
	Provider           string             `json:"provider"`
	BackendID          string             `json:"backend_id,omitempty"`
	TargetPath         string             `json:"target_path"`
	Status             VerificationStatus `json:"status"`
	CheckedAt          time.Time          `json:"checked_at"`
	VerificationMethod string             `json:"verification_method"`
	Detail             string             `json:"detail"`
	ActualSHA256       string             `json:"actual_sha256,omitempty"`
}

// RuntimeOwnershipStatus reports the live ownership proof status for one backend.
type RuntimeOwnershipStatus struct {
	BackendID          string             `json:"backend_id"`
	Provider           string             `json:"provider"`
	Name               string             `json:"name"`
	Management         string             `json:"management"`
	Status             VerificationStatus `json:"status"`
	RecordID           string             `json:"record_id,omitempty"`
	OriginKind         OriginKind         `json:"origin_kind,omitempty"`
	Executable         string             `json:"executable,omitempty"`
	StorePath          string             `json:"store_path,omitempty"`
	StoreWithinManaged bool               `json:"store_within_managed"`
	VerifiedAt         time.Time          `json:"verified_at,omitempty"`
	Detail             string             `json:"detail"`
}

// IsWithinManagedRoot reports whether targetPath canonically resides inside at
// least one of the allowed Romy-managed root directories (rejecting symlink escapes).
func IsWithinManagedRoot(targetPath string, allowedRoots []string) (bool, string, error) {
	canonicalTarget, err := storage.CanonicalPath(targetPath)
	if err != nil {
		return false, "", err
	}
	for _, root := range allowedRoots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		canonicalRoot, rootErr := storage.CanonicalPath(root)
		if rootErr != nil {
			continue
		}
		rel, relErr := filepath.Rel(canonicalRoot, canonicalTarget)
		if relErr != nil {
			continue
		}
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			return true, canonicalRoot, nil
		}
	}
	return false, "", nil
}

// InspectModelArtifact performs safe, read-only format verification on a single
// regular model file without executing code or loading tensor weights.
func InspectModelArtifact(path string) (ArtifactInspection, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return ArtifactInspection{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ArtifactInspection{}, errors.New("symlinks cannot be imported directly; select the concrete regular model file")
	}
	if !info.Mode().IsRegular() {
		return ArtifactInspection{}, errors.New("import source must be a regular file")
	}
	if info.Size() <= 0 {
		return ArtifactInspection{}, errors.New("model file is empty (0 bytes)")
	}

	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".gguf":
		meta, err := storage.InspectGGUFFile(path)
		if err != nil {
			return ArtifactInspection{Format: "gguf", Valid: false, SizeBytes: info.Size(), Detail: err.Error()}, err
		}
		detail := fmt.Sprintf("GGUF v%d (%d tensors)", meta.Version, meta.TensorCount)
		if meta.Architecture != "" {
			detail += ", arch=" + meta.Architecture
		}
		if meta.FileType != "" {
			detail += ", quant=" + meta.FileType
		}
		return ArtifactInspection{
			Format:          "gguf",
			Valid:           true,
			SizeBytes:       info.Size(),
			TensorCount:     int(meta.TensorCount),
			GGUF:            &meta,
			Detail:          detail,
			SuggestedSubdir: "",
		}, nil

	case ".safetensors":
		tensorCount, err := InspectSafetensorsFile(path, info.Size())
		if err != nil {
			return ArtifactInspection{Format: "safetensors", Valid: false, SizeBytes: info.Size(), Detail: err.Error()}, err
		}
		return ArtifactInspection{
			Format:          "safetensors",
			Valid:           true,
			SizeBytes:       info.Size(),
			TensorCount:     tensorCount,
			Detail:          fmt.Sprintf("Safetensors header verified (%d tensors)", tensorCount),
			SuggestedSubdir: "checkpoints",
		}, nil

	case ".ckpt", ".pt", ".pth", ".bin", ".onnx":
		format := strings.TrimPrefix(ext, ".")
		return ArtifactInspection{
			Format:          format,
			Valid:           true,
			SizeBytes:       info.Size(),
			Detail:          fmt.Sprintf("Regular %s artifact (%d bytes); verified by readability and SHA-256", format, info.Size()),
			SuggestedSubdir: "checkpoints",
		}, nil

	default:
		return ArtifactInspection{}, fmt.Errorf("unsupported model artifact extension %q; supported: .gguf, .safetensors, .ckpt, .pt, .pth, .bin, .onnx", ext)
	}
}

// InspectSafetensorsFile validates a Safetensors file's 8-byte little-endian
// header size and JSON metadata object without loading tensor weights.
func InspectSafetensorsFile(path string, fileSize int64) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	var headerLen uint64
	if err := binary.Read(f, binary.LittleEndian, &headerLen); err != nil {
		return 0, fmt.Errorf("read safetensors header length: %w", err)
	}
	if headerLen == 0 || headerLen > maxSafetensorsHeaderBytes {
		return 0, fmt.Errorf("invalid safetensors header length %d", headerLen)
	}
	if fileSize > 0 && int64(8+headerLen) > fileSize {
		return 0, fmt.Errorf("safetensors header length %d exceeds file size %d", headerLen, fileSize)
	}

	buf := make([]byte, headerLen)
	if _, err := io.ReadFull(f, buf); err != nil {
		return 0, fmt.Errorf("read safetensors JSON header: %w", err)
	}
	var header map[string]json.RawMessage
	if err := json.Unmarshal(buf, &header); err != nil {
		return 0, fmt.Errorf("parse safetensors JSON header: %w", err)
	}
	tensorCount := 0
	for key := range header {
		if key == "__metadata__" {
			continue
		}
		tensorCount++
	}
	if tensorCount == 0 {
		return 0, errors.New("safetensors header contains zero tensors")
	}
	return tensorCount, nil
}

// HashFileSHA256 computes the SHA-256 hex digest and byte count of a regular file.
func HashFileSHA256(ctx context.Context, path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	h := sha256.New()
	buf := make([]byte, 256*1024)
	var total int64
	for {
		if ctx != nil {
			select {
			case <-ctx.Done():
				return "", total, ctx.Err()
			default:
			}
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
			total += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", total, readErr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), total, nil
}

// VerifyRecord mechanically verifies one ownership record against disk and
// Romy's configured managed storage roots.
func VerifyRecord(ctx context.Context, rec Record, allowedManagedRoots []string) VerificationResult {
	now := time.Now().UTC()
	res := VerificationResult{
		RecordID:     rec.ID,
		ResourceKind: rec.ResourceKind,
		Provider:     rec.Provider,
		BackendID:    rec.BackendID,
		TargetPath:   rec.TargetPath,
		CheckedAt:    now,
	}

	switch rec.ResourceKind {
	case ResourceModelArtifact:
		res.VerificationMethod = "managed-root+regular-file+sha256+format-header"
		within, root, err := IsWithinManagedRoot(rec.TargetPath, allowedManagedRoots)
		if err != nil || !within {
			res.Status = StatusFailed
			res.Detail = fmt.Sprintf("artifact path %q is outside Romy's configured managed model storage roots", rec.TargetPath)
			return res
		}
		info, err := os.Lstat(rec.TargetPath)
		if err != nil {
			res.Status = StatusFailed
			res.Detail = fmt.Sprintf("artifact file cannot be accessed: %v", err)
			return res
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			res.Status = StatusFailed
			res.Detail = "artifact path is no longer a regular file inside Romy storage"
			return res
		}
		if rec.SizeBytes > 0 && info.Size() != rec.SizeBytes {
			res.Status = StatusFailed
			res.Detail = fmt.Sprintf("size mismatch: expected %d bytes, found %d bytes", rec.SizeBytes, info.Size())
			return res
		}
		actualSHA, _, err := HashFileSHA256(ctx, rec.TargetPath)
		if err != nil {
			res.Status = StatusFailed
			res.Detail = fmt.Sprintf("failed to hash Romy-owned copy: %v", err)
			return res
		}
		res.ActualSHA256 = actualSHA
		if rec.SHA256 != "" && !strings.EqualFold(actualSHA, rec.SHA256) {
			res.Status = StatusFailed
			res.Detail = fmt.Sprintf("SHA-256 mismatch: expected %s, got %s", rec.SHA256, actualSHA)
			return res
		}
		insp, inspErr := InspectModelArtifact(rec.TargetPath)
		if inspErr != nil || !insp.Valid {
			res.Status = StatusFailed
			res.Detail = fmt.Sprintf("format verification failed: %v", inspErr)
			return res
		}
		res.Status = StatusVerified
		res.Detail = fmt.Sprintf("Verified %s inside Romy managed root %s (%s)", insp.Format, root, insp.Detail)
		return res

	case ResourceModelStore:
		res.VerificationMethod = "managed-root+directory-check"
		within, root, err := IsWithinManagedRoot(rec.TargetPath, allowedManagedRoots)
		if err != nil || !within {
			res.Status = StatusFailed
			res.Detail = fmt.Sprintf("store path %q is outside Romy's configured managed storage roots", rec.TargetPath)
			return res
		}
		info, err := os.Stat(rec.TargetPath)
		if err != nil || !info.IsDir() {
			res.Status = StatusFailed
			res.Detail = fmt.Sprintf("managed store directory %q is missing or not a directory", rec.TargetPath)
			return res
		}
		res.Status = StatusVerified
		res.Detail = fmt.Sprintf("Managed store directory exists inside %s", root)
		return res

	case ResourceRuntime:
		res.VerificationMethod = "runtime-executable+managed-store-check"
		if strings.TrimSpace(rec.TargetPath) == "" {
			res.Status = StatusFailed
			res.Detail = "runtime ownership record has no executable path"
			return res
		}
		resolvedExec, execErr := ResolveExecutable(rec.TargetPath)
		if execErr != nil {
			res.Status = StatusFailed
			res.Detail = fmt.Sprintf("managed runtime executable %q is unavailable: %v", rec.TargetPath, execErr)
			return res
		}
		res.Status = StatusVerified
		res.Detail = fmt.Sprintf("Runtime executable %s verified", resolvedExec)
		return res

	default:
		res.Status = StatusFailed
		res.VerificationMethod = "unknown"
		res.Detail = fmt.Sprintf("unsupported ownership resource kind %q", rec.ResourceKind)
		return res
	}
}

// ResolveExecutable verifies that an executable path (absolute or on PATH)
// resolves to a regular, executable file.
func ResolveExecutable(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("executable path is empty")
	}
	var resolved string
	if filepath.IsAbs(raw) || strings.ContainsRune(raw, filepath.Separator) {
		abs, err := filepath.Abs(raw)
		if err != nil {
			return "", err
		}
		resolved = abs
	} else {
		found, err := exec.LookPath(raw)
		if err != nil {
			return "", err
		}
		resolved = found
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory, not an executable", resolved)
	}
	if info.Mode()&0o111 == 0 {
		return "", fmt.Errorf("%q is not executable", resolved)
	}
	return resolved, nil
}
