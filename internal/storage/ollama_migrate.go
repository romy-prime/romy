package storage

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
)

type OllamaMigrationResult struct {
	SourcePath       string   `json:"source_path"`
	DestinationPath  string   `json:"destination_path"`
	CopiedBlobs      []string `json:"copied_blobs"`
	ReusedBlobs      []string `json:"reused_blobs"`
	CopiedManifests  []string `json:"copied_manifests"`
	ReusedManifests  []string `json:"reused_manifests"`
	VerifiedManifest int      `json:"verified_manifests"`
	VerifiedBlobs    int      `json:"verified_blobs"`
	SourcePreserved  bool     `json:"source_preserved"`
}

// CheckOllamaStoreProcesses reports whether any local Ollama server is still
// using either store. The check is read-only and fails closed if a server's
// store path cannot be established.
func CheckOllamaStoreProcesses(ctx context.Context, source, destination string) error {
	src, err := CanonicalPath(source)
	if err != nil {
		return err
	}
	dst, err := CanonicalPath(destination)
	if err != nil {
		return err
	}
	return ensureNoOllamaProcessUsing(ctx, src, dst)
}

// CopyOllamaStore copies only verified blobs and manifests that are missing
// from the destination. It never deletes or modifies the source. Destination
// files are created with no-replace semantics and verified after the copy.
func CopyOllamaStore(ctx context.Context, source, destination string, ownerUID, ownerGID int) (OllamaMigrationResult, error) {
	plan, err := PlanOllamaStoreMigration(ctx, source, destination)
	if err != nil {
		return OllamaMigrationResult{}, err
	}
	if !plan.SafeToExecute {
		return OllamaMigrationResult{}, fmt.Errorf("migration plan is not safe to execute: missing=%d corrupt_source=%d corrupt_destination=%d invalid_manifests=%d conflicts=%d", len(plan.MissingSourceBlobs), len(plan.CorruptSourceBlobs), len(plan.CorruptDestinationBlobs), len(plan.Source.InvalidManifests)+len(plan.Destination.InvalidManifests), len(plan.ManifestConflicts))
	}
	srcRoot, dstRoot := plan.Source.Path, plan.Destination.Path
	if err := ensureNoOllamaProcessUsing(ctx, srcRoot, dstRoot); err != nil {
		return OllamaMigrationResult{}, err
	}
	release, err := acquireStoreLocks(ctx, dstRoot, ownerUID, ownerGID)
	if err != nil {
		return OllamaMigrationResult{}, err
	}
	defer release()

	// Recheck process ownership after acquiring the destination lock. This
	// narrows the start-up race between the initial maintenance-window check
	// and the first write; operators must still keep both stores quiescent for
	// the duration of the copy.
	if err := ensureNoOllamaProcessUsing(ctx, srcRoot, dstRoot); err != nil {
		return OllamaMigrationResult{}, err
	}

	// Re-plan after acquiring the destination provider lock to detect changes
	// since the initial preflight. No write starts unless this second check is clean.
	// initial preflight. No write starts unless this second check is clean.
	plan, err = PlanOllamaStoreMigration(ctx, srcRoot, dstRoot)
	if err != nil {
		return OllamaMigrationResult{}, err
	}
	if !plan.SafeToExecute {
		return OllamaMigrationResult{}, errors.New("source or destination changed after preflight; migration was not started")
	}

	result := OllamaMigrationResult{
		SourcePath: srcRoot, DestinationPath: dstRoot,
		CopiedBlobs: []string{}, ReusedBlobs: append([]string{}, plan.BlobsAlreadyPresent...),
		CopiedManifests: []string{}, ReusedManifests: append([]string{}, plan.ExistingManifests...),
	}
	for _, digest := range plan.BlobsToCopy {
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		default:
		}
		sourcePath := filepath.Join(srcRoot, "blobs", "sha256-"+digest)
		destinationPath := filepath.Join(dstRoot, "blobs", "sha256-"+digest)
		if err := copyVerifiedFile(ctx, sourcePath, destinationPath, digest, ownerUID, ownerGID); err != nil {
			return result, fmt.Errorf("copy blob %s: %w", digest, err)
		}
		result.CopiedBlobs = append(result.CopiedBlobs, digest)
	}

	sourceScan, err := scanOllamaStore(ctx, srcRoot)
	if err != nil {
		return result, err
	}
	existingManifests := make(map[string]bool, len(plan.ExistingManifests))
	for _, relative := range plan.ExistingManifests {
		existingManifests[relative] = true
	}
	for _, manifest := range sourceScan.manifests {
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		default:
		}
		if existingManifests[manifest.relative] {
			result.ReusedManifests = appendIfMissing(result.ReusedManifests, manifest.relative)
			continue
		}
		destinationPath, err := safeStoreChild(dstRoot, manifest.relative)
		if err != nil {
			return result, err
		}
		rootName := strings.Split(filepath.FromSlash(manifest.relative), string(os.PathSeparator))[0]
		if rootName != "manifests" && rootName != "manifests-v2" {
			return result, fmt.Errorf("unexpected Ollama manifest root %q", rootName)
		}
		manifestRoot := filepath.Join(dstRoot, rootName)
		if err := ensureOwnedDirTree(manifestRoot, filepath.Dir(destinationPath), ownerUID, ownerGID); err != nil {
			return result, fmt.Errorf("prepare manifest directory: %w", err)
		}
		if manifest.symlinkDigest != "" {
			// Ollama v2 names are symlinks to content-addressed manifest blobs.
			// Recreate the link only after that blob has been copied and verified.
			destinationBlob := filepath.Join(dstRoot, "blobs", "sha256-"+manifest.symlinkDigest)
			if _, err := os.Stat(destinationBlob); err != nil {
				return result, fmt.Errorf("v2 manifest %s references a blob not present in destination: %w", manifest.relative, err)
			}
			linkTarget, err := filepath.Rel(filepath.Dir(destinationPath), destinationBlob)
			if err != nil {
				return result, err
			}
			if err := os.Symlink(linkTarget, destinationPath); err != nil {
				return result, fmt.Errorf("copy v2 manifest link %s: %w", manifest.relative, err)
			}
			if err := syncDirectory(filepath.Dir(destinationPath)); err != nil {
				return result, err
			}
		} else if err := copyVerifiedBytes(ctx, manifest.data, destinationPath, manifest.sha, ownerUID, ownerGID); err != nil {
			return result, fmt.Errorf("copy manifest %s: %w", manifest.relative, err)
		}
		result.CopiedManifests = append(result.CopiedManifests, manifest.relative)
	}

	verified, err := scanOllamaStore(ctx, dstRoot)
	if err != nil {
		return result, fmt.Errorf("post-copy destination verification failed: %w", err)
	}
	verifiedManifests := make(map[string]string, len(verified.manifests))
	for _, record := range verified.manifests {
		verifiedManifests[record.relative] = record.sha
	}
	for _, record := range sourceScan.manifests {
		if verifiedManifests[record.relative] != record.sha {
			return result, fmt.Errorf("post-copy verification failed for manifest %s", record.relative)
		}
	}
	for digest := range sourceScan.blobs {
		blobPath := filepath.Join(dstRoot, "blobs", "sha256-"+digest)
		actual, _, hashErr := sha256File(ctx, blobPath)
		if hashErr != nil || actual != digest {
			if hashErr == nil {
				hashErr = errors.New("digest mismatch")
			}
			return result, fmt.Errorf("post-copy verification failed for blob %s: %w", digest, hashErr)
		}
	}
	result.VerifiedManifest = len(sourceScan.manifests)
	result.VerifiedBlobs = len(sourceScan.blobs)
	result.SourcePreserved = true
	return result, nil
}

func copyVerifiedFile(ctx context.Context, source, destination, digest string, uid, gid int) error {
	if existing, ok, err := hashIfRegular(ctx, destination); err != nil {
		return err
	} else if ok {
		if existing != digest {
			return fmt.Errorf("destination already exists with unexpected content; refusing to overwrite")
		}
		return nil
	}
	if err := ensureOwnedDirTree(filepath.Dir(filepath.Dir(destination)), filepath.Dir(destination), uid, gid); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(destination), ".romy-model-migrate-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	h := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmp, h), &contextReader{ctx: ctx, reader: in})
	if copyErr != nil {
		_ = tmp.Close()
		return copyErr
	}
	if hex.EncodeToString(h.Sum(nil)) != digest {
		_ = tmp.Close()
		return errors.New("source content digest changed during copy")
	}
	if written == 0 {
		_ = tmp.Close()
		return errors.New("refusing to create an empty provider blob")
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if uid >= 0 && gid >= 0 {
		if err := tmp.Chown(uid, gid); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := tmp.Chmod(0o660); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Linking the fully written temporary file is atomic and refuses to
	// replace a concurrent destination artifact.
	if err := os.Link(tmpName, destination); err != nil {
		if errors.Is(err, os.ErrExist) {
			existing, ok, hashErr := hashIfRegular(ctx, destination)
			if hashErr == nil && ok && existing == digest {
				return nil
			}
			return fmt.Errorf("destination appeared during copy with different or invalid content")
		}
		return err
	}
	if err := syncDirectory(filepath.Dir(destination)); err != nil {
		return err
	}
	return nil
}

func copyVerifiedBytes(ctx context.Context, data []byte, destination, expectedSHA string, uid, gid int) error {
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != expectedSHA {
		return errors.New("manifest content digest mismatch")
	}
	tmp, err := os.CreateTemp(filepath.Dir(destination), ".romy-manifest-migrate-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if uid >= 0 && gid >= 0 {
		if err := tmp.Chown(uid, gid); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := tmp.Chmod(0o660); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmpName, destination); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(destination))
}

func hashIfRegular(ctx context.Context, path string) (string, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", false, fmt.Errorf("%s exists but is not a regular file", path)
	}
	digest, _, err := sha256File(ctx, path)
	return digest, true, err
}

func safeStoreChild(root, relative string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(relative))
	if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("unsafe Ollama store relative path %q", relative)
	}
	path := filepath.Join(root, clean)
	if !sameOrNestedPath(root, path) || path == root {
		return "", fmt.Errorf("Ollama store path escapes root: %q", relative)
	}
	return path, nil
}

func ensureOwnedDirTree(base, target string, uid, gid int) error {
	if !sameOrNestedPath(base, target) {
		return fmt.Errorf("directory %s is outside destination tree %s", target, base)
	}
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return err
	}
	current := base
	paths := []string{current}
	if rel != "." {
		for _, part := range strings.Split(rel, string(os.PathSeparator)) {
			current = filepath.Join(current, part)
			paths = append(paths, current)
		}
	}
	for _, path := range paths {
		if err := os.MkdirAll(path, 0o2770); err != nil {
			return err
		}
		if uid >= 0 && gid >= 0 {
			if err := os.Chown(path, uid, gid); err != nil {
				return err
			}
		}
		if err := os.Chmod(path, 0o2770); err != nil {
			return err
		}
	}
	return nil
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func appendIfMissing(values []string, target string) []string {
	if containsString(values, target) {
		return values
	}
	return append(values, target)
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(buffer []byte) (int, error) {
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	default:
		return r.reader.Read(buffer)
	}
}

func acquireStoreLocks(ctx context.Context, destination string, uid, gid int) (func(), error) {
	// Lock only the destination: the source must remain byte-for-byte and
	// metadata-for-metadata untouched, including no lock-file creation.
	files := make([]*os.File, 0, 1)
	for _, path := range []string{destination} {
		lockPath := filepath.Join(path, ".romy-model-store.lock")
		file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o660)
		if err != nil {
			closeLocks(files)
			return nil, fmt.Errorf("open store lock %s: %w", lockPath, err)
		}
		if uid >= 0 && gid >= 0 {
			if err := file.Chown(uid, gid); err != nil {
				_ = file.Close()
				closeLocks(files)
				return nil, err
			}
		}
		if err := file.Chmod(0o660); err != nil {
			_ = file.Close()
			closeLocks(files)
			return nil, err
		}
		if err := flockContext(ctx, file); err != nil {
			_ = file.Close()
			closeLocks(files)
			return nil, err
		}
		files = append(files, file)
	}
	return func() { closeLocks(files) }, nil
}

func flockContext(ctx context.Context, file *os.File) error {
	for {
		if err := lockPersistentFile(ctx, file); err == nil {
			return nil
		} else {
			return err
		}
	}
}

func closeLocks(files []*os.File) {
	for i := len(files) - 1; i >= 0; i-- {
		_ = unlockPersistentFile(files[i])
		_ = files[i].Close()
	}
}
