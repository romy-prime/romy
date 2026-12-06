package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type ollamaDescriptor struct {
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type ollamaManifestChild struct {
	Digest    string                `json:"digest"`
	Size      int64                 `json:"size,omitempty"`
	Config    ollamaDescriptor      `json:"config"`
	Layers    []ollamaDescriptor    `json:"layers"`
	Manifests []ollamaManifestChild `json:"manifests,omitempty"`
}

type ollamaManifest struct {
	SchemaVersion int                   `json:"schemaVersion"`
	MediaType     string                `json:"mediaType"`
	Config        ollamaDescriptor      `json:"config"`
	Layers        []ollamaDescriptor    `json:"layers"`
	Manifests     []ollamaManifestChild `json:"manifests,omitempty"`
}

type OllamaManifestInventory struct {
	Reference       string   `json:"reference"`
	ManifestSHA256  string   `json:"manifest_sha256"`
	ManifestBytes   int64    `json:"manifest_bytes"`
	BlobDigests     []string `json:"blob_digests"`
	ReferencedBytes int64    `json:"referenced_bytes"`
}

type OllamaStoreInventory struct {
	Path             string                    `json:"path"`
	Identity         PhysicalStoreIdentity     `json:"identity"`
	ManifestCount    int                       `json:"manifest_count"`
	UniqueBlobCount  int                       `json:"unique_blob_count"`
	ReferencedBytes  int64                     `json:"referenced_bytes"`
	ManifestEntries  []OllamaManifestInventory `json:"manifest_entries"`
	MissingBlobs     []string                  `json:"missing_blobs,omitempty"`
	InvalidBlobs     []string                  `json:"invalid_blobs,omitempty"`
	InvalidManifests []string                  `json:"invalid_manifests,omitempty"`
	Warnings         []string                  `json:"warnings,omitempty"`
}

type OllamaMigrationPlan struct {
	Source                  OllamaStoreInventory `json:"source"`
	Destination             OllamaStoreInventory `json:"destination"`
	NewManifests            []string             `json:"new_manifests"`
	ExistingManifests       []string             `json:"already_present_manifests"`
	ManifestConflicts       []string             `json:"manifest_conflicts,omitempty"`
	BlobsToCopy             []string             `json:"blobs_to_copy"`
	BlobsAlreadyPresent     []string             `json:"blobs_already_present"`
	MissingSourceBlobs      []string             `json:"missing_source_blobs,omitempty"`
	CorruptSourceBlobs      []string             `json:"corrupt_source_blobs,omitempty"`
	CorruptDestinationBlobs []string             `json:"corrupt_destination_blobs,omitempty"`
	BytesToCopy             int64                `json:"bytes_to_copy"`
	SafeToExecute           bool                 `json:"safe_to_execute"`
	Warnings                []string             `json:"warnings,omitempty"`
}

type manifestRecord struct {
	relative      string
	data          []byte
	sha           string
	blobs         map[string]int64
	symlinkDigest string
}

type scannedStore struct {
	inventory OllamaStoreInventory
	manifests []manifestRecord
	blobs     map[string]int64
}

// InspectOllamaStore reads the manifest tree and verifies every referenced
// SHA-256 blob. It never changes provider-owned files.
func InspectOllamaStore(ctx context.Context, path string) (OllamaStoreInventory, error) {
	scanned, err := scanOllamaStore(ctx, path)
	if err != nil {
		return OllamaStoreInventory{}, err
	}
	return scanned.inventory, nil
}

// PlanOllamaStoreMigration compares two existing Ollama model stores. It
// performs a full source blob hash check and checks destination conflicts. It
// is read-only: no directories or files are created, moved, or deleted.
func PlanOllamaStoreMigration(ctx context.Context, source, destination string) (OllamaMigrationPlan, error) {
	srcPath, err := CanonicalPath(source)
	if err != nil {
		return OllamaMigrationPlan{}, err
	}
	dstPath, err := CanonicalPath(destination)
	if err != nil {
		return OllamaMigrationPlan{}, err
	}
	if sameOrNestedPath(srcPath, dstPath) || sameOrNestedPath(dstPath, srcPath) {
		return OllamaMigrationPlan{}, errors.New("source and destination model stores must be separate, non-nested directories")
	}
	srcID, err := IdentifyPhysicalStore("ollama", srcPath)
	if err != nil {
		return OllamaMigrationPlan{}, err
	}
	dstID, err := IdentifyPhysicalStore("ollama", dstPath)
	if err != nil {
		return OllamaMigrationPlan{}, err
	}
	if srcID.Key == dstID.Key {
		return OllamaMigrationPlan{}, errors.New("source and destination resolve to the same physical Ollama store")
	}
	src, err := scanOllamaStore(ctx, srcPath)
	if err != nil {
		return OllamaMigrationPlan{}, fmt.Errorf("inspect source Ollama store: %w", err)
	}
	dst, err := scanOllamaStore(ctx, dstPath)
	if err != nil {
		return OllamaMigrationPlan{}, fmt.Errorf("inspect destination Ollama store: %w", err)
	}
	plan := OllamaMigrationPlan{
		Source: src.inventory, Destination: dst.inventory,
		NewManifests: []string{}, ExistingManifests: []string{},
		BlobsToCopy: []string{}, BlobsAlreadyPresent: []string{},
		MissingSourceBlobs:      append([]string{}, src.inventory.MissingBlobs...),
		CorruptSourceBlobs:      append([]string{}, src.inventory.InvalidBlobs...),
		CorruptDestinationBlobs: append([]string{}, dst.inventory.InvalidBlobs...),
	}
	for _, invalid := range src.inventory.InvalidManifests {
		plan.Warnings = append(plan.Warnings, "source manifest invalid: "+invalid)
	}
	for _, invalid := range dst.inventory.InvalidManifests {
		plan.Warnings = append(plan.Warnings, "destination manifest invalid: "+invalid)
	}

	dstManifestByPath := make(map[string]manifestRecord, len(dst.manifests))
	for _, record := range dst.manifests {
		dstManifestByPath[record.relative] = record
	}
	for _, record := range src.manifests {
		if existing, ok := dstManifestByPath[record.relative]; ok {
			if existing.sha == record.sha {
				plan.ExistingManifests = append(plan.ExistingManifests, record.relative)
			} else {
				plan.ManifestConflicts = append(plan.ManifestConflicts, record.relative)
			}
		} else {
			plan.NewManifests = append(plan.NewManifests, record.relative)
		}
	}

	for digest, size := range src.blobs {
		if _, ok := dst.blobs[digest]; ok {
			plan.BlobsAlreadyPresent = append(plan.BlobsAlreadyPresent, digest)
			continue
		}
		// A provider store may contain an unreferenced blob left by an
		// interrupted/older pull. Reuse it only after verifying its content
		// digest; never overwrite a corrupt or non-regular destination entry.
		destinationBlob := filepath.Join(dstPath, "blobs", "sha256-"+digest)
		info, statErr := os.Lstat(destinationBlob)
		if statErr == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() != size {
				plan.CorruptDestinationBlobs = append(plan.CorruptDestinationBlobs, digest+": destination orphan is not a matching regular blob")
				continue
			}
			actual, actualSize, hashErr := sha256File(ctx, destinationBlob)
			if hashErr != nil {
				return OllamaMigrationPlan{}, fmt.Errorf("verify destination blob %s: %w", digest, hashErr)
			}
			if actual != digest || actualSize != size {
				plan.CorruptDestinationBlobs = append(plan.CorruptDestinationBlobs, digest+": destination orphan digest/size mismatch")
				continue
			}
			plan.BlobsAlreadyPresent = append(plan.BlobsAlreadyPresent, digest)
			continue
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return OllamaMigrationPlan{}, fmt.Errorf("inspect destination blob %s: %w", digest, statErr)
		}
		plan.BlobsToCopy = append(plan.BlobsToCopy, digest)
		plan.BytesToCopy += size
	}
	plan.CorruptDestinationBlobs = uniqueSorted(plan.CorruptDestinationBlobs)
	sort.Strings(plan.NewManifests)
	sort.Strings(plan.ExistingManifests)
	sort.Strings(plan.ManifestConflicts)
	sort.Strings(plan.BlobsToCopy)
	sort.Strings(plan.BlobsAlreadyPresent)
	plan.SafeToExecute = len(plan.MissingSourceBlobs) == 0 && len(plan.CorruptSourceBlobs) == 0 && len(plan.CorruptDestinationBlobs) == 0 && len(plan.ManifestConflicts) == 0 && len(src.inventory.InvalidManifests) == 0 && len(dst.inventory.InvalidManifests) == 0
	if !plan.SafeToExecute {
		plan.Warnings = append(plan.Warnings, "migration is blocked until missing, corrupt, invalid or conflicting artifacts are resolved")
	}
	if len(plan.NewManifests) == 0 && len(plan.BlobsToCopy) == 0 {
		plan.Warnings = append(plan.Warnings, "destination already contains all source model references; no copy is required")
	}
	return plan, nil
}

func scanOllamaStore(ctx context.Context, rawPath string) (scannedStore, error) {
	path, err := CanonicalPath(rawPath)
	if err != nil {
		return scannedStore{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return scannedStore{}, err
	}
	if !info.IsDir() {
		return scannedStore{}, fmt.Errorf("%q is not a directory", path)
	}
	identity, err := IdentifyPhysicalStore("ollama", path)
	if err != nil {
		return scannedStore{}, err
	}
	blobsRoot := filepath.Join(path, "blobs")
	blobsInfo, err := os.Lstat(blobsRoot)
	if err != nil {
		return scannedStore{}, fmt.Errorf("%q does not contain an accessible Ollama blobs directory: %w", path, err)
	}
	if blobsInfo.Mode()&os.ModeSymlink != 0 || !blobsInfo.IsDir() {
		return scannedStore{}, fmt.Errorf("Ollama blobs path %q must be a real directory", blobsRoot)
	}

	// Ollama 0.40.18 can have legacy regular manifests under manifests/ and
	// content-addressed v2 manifest symlinks under manifests-v2/. Both trees
	// are part of the same store and must be migrated together.
	manifestRoots := make([]string, 0, 2)
	for _, name := range []string{"manifests", "manifests-v2"} {
		root := filepath.Join(path, name)
		rootInfo, statErr := os.Lstat(root)
		if errors.Is(statErr, os.ErrNotExist) {
			continue
		}
		if statErr != nil {
			return scannedStore{}, fmt.Errorf("inspect Ollama %s directory: %w", name, statErr)
		}
		if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
			return scannedStore{}, fmt.Errorf("Ollama %s path %q must be a real directory", name, root)
		}
		manifestRoots = append(manifestRoots, root)
	}
	if len(manifestRoots) == 0 {
		return scannedStore{}, fmt.Errorf("%q contains neither manifests nor manifests-v2", path)
	}

	inventory := OllamaStoreInventory{
		Path: path, Identity: identity,
		ManifestEntries: []OllamaManifestInventory{},
		MissingBlobs:    []string{}, InvalidBlobs: []string{},
		InvalidManifests: []string{}, Warnings: []string{},
	}
	state := &ollamaScanState{
		ctx: ctx, storeRoot: path, blobsRoot: blobsRoot,
		allBlobs: make(map[string]int64), verifiedBlobs: make(map[string]int64),
	}
	manifests := make([]manifestRecord, 0)
	manifestPaths := make([]string, 0)
	for _, root := range manifestRoots {
		err = filepath.WalkDir(root, func(filePath string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			if entry.IsDir() {
				if entry.Type()&os.ModeSymlink != 0 {
					return fmt.Errorf("symlink directory is not permitted in provider manifests tree: %s", filePath)
				}
				return nil
			}
			manifestPaths = append(manifestPaths, filePath)
			return nil
		})
		if err != nil {
			return scannedStore{}, fmt.Errorf("walk manifests in %s: %w", root, err)
		}
	}
	sort.Strings(manifestPaths)
	for _, manifestPath := range manifestPaths {
		select {
		case <-ctx.Done():
			return scannedStore{}, ctx.Err()
		default:
		}

		fileInfo, statErr := os.Lstat(manifestPath)
		if statErr != nil {
			return scannedStore{}, fmt.Errorf("inspect manifest %s: %w", manifestPath, statErr)
		}
		var data []byte
		var symlinkDigest string
		if fileInfo.Mode()&os.ModeSymlink != 0 {
			var linkErr error
			symlinkDigest, linkErr = manifestSymlinkBlobDigest(blobsRoot, manifestPath)
			if linkErr != nil {
				relative := mustRelative(path, manifestPath)
				inventory.InvalidManifests = append(inventory.InvalidManifests, filepath.ToSlash(relative)+": "+linkErr.Error())
				continue
			}
		} else if !fileInfo.Mode().IsRegular() {
			relative := mustRelative(path, manifestPath)
			inventory.InvalidManifests = append(inventory.InvalidManifests, filepath.ToSlash(relative)+": manifest is not a regular file or valid v2 blob symlink")
			continue
		}
		data, err = os.ReadFile(manifestPath)
		if err != nil {
			return scannedStore{}, fmt.Errorf("read manifest %s: %w", manifestPath, err)
		}

		references := make(map[string]int64)
		beforeMissing, beforeInvalid := len(state.missingBlobs), len(state.invalidBlobs)
		if symlinkDigest != "" {
			if _, ok := state.verifyBlob(symlinkDigest, 0, references); !ok {
				// verifyBlob records the concrete missing/corrupt reason.
			}
		}
		parseErr := state.inspectManifestDocument(data, references, make(map[string]bool))
		relative, relErr := filepath.Rel(path, manifestPath)
		if relErr != nil {
			return scannedStore{}, relErr
		}
		relative = filepath.ToSlash(relative)
		if parseErr != nil {
			inventory.InvalidManifests = append(inventory.InvalidManifests, relative+": "+parseErr.Error())
			continue
		}
		if len(state.missingBlobs) != beforeMissing || len(state.invalidBlobs) != beforeInvalid {
			inventory.InvalidManifests = append(inventory.InvalidManifests, relative+": one or more referenced blobs are missing or corrupt")
			continue
		}

		sum := sha256.Sum256(data)
		manifestSHA := hex.EncodeToString(sum[:])
		blobDigests := make([]string, 0, len(references))
		var referencedBytes int64
		for digest, size := range references {
			blobDigests = append(blobDigests, digest)
			referencedBytes += size
		}
		sort.Strings(blobDigests)
		manifests = append(manifests, manifestRecord{
			relative: relative, data: data, sha: manifestSHA,
			blobs: references, symlinkDigest: symlinkDigest,
		})
		inventory.ManifestEntries = append(inventory.ManifestEntries, OllamaManifestInventory{
			Reference: relative, ManifestSHA256: manifestSHA,
			ManifestBytes: int64(len(data)), BlobDigests: blobDigests,
			ReferencedBytes: referencedBytes,
		})
	}

	inventory.ManifestCount = len(inventory.ManifestEntries)
	inventory.UniqueBlobCount = len(state.allBlobs)
	for _, size := range state.allBlobs {
		inventory.ReferencedBytes += size
	}
	inventory.MissingBlobs = uniqueSorted(state.missingBlobs)
	inventory.InvalidBlobs = uniqueSorted(state.invalidBlobs)
	inventory.InvalidManifests = uniqueSorted(inventory.InvalidManifests)
	return scannedStore{inventory: inventory, manifests: manifests, blobs: state.allBlobs}, nil
}

type ollamaScanState struct {
	ctx           context.Context
	storeRoot     string
	blobsRoot     string
	allBlobs      map[string]int64
	verifiedBlobs map[string]int64
	missingBlobs  []string
	invalidBlobs  []string
}

// inspectManifestDocument walks regular Ollama manifests and manifest-list
// documents. Manifest-list child digests are themselves blobs containing a
// manifest document, so their config/layer references must be followed too.
func (s *ollamaScanState) inspectManifestDocument(data []byte, references map[string]int64, visiting map[string]bool) error {
	var manifest ollamaManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("invalid manifest JSON: %w", err)
	}
	if manifest.SchemaVersion != 0 && manifest.SchemaVersion != 2 {
		return fmt.Errorf("unsupported manifest schema version %d", manifest.SchemaVersion)
	}
	if err := s.inspectDescriptors(append([]ollamaDescriptor{}, manifest.Layers...), manifest.Config, references); err != nil {
		return err
	}
	for _, child := range manifest.Manifests {
		if child.Digest != "" {
			digest, ok := ollamaBlobDigest(child.Digest)
			if !ok {
				return fmt.Errorf("invalid child manifest digest %q", child.Digest)
			}
			if _, valid := s.verifyBlob(digest, child.Size, references); !valid {
				continue
			}
			if visiting[digest] {
				return fmt.Errorf("manifest-list digest cycle detected at %s", digest)
			}
			blobPath := filepath.Join(s.blobsRoot, "sha256-"+digest)
			childData, err := os.ReadFile(blobPath)
			if err != nil {
				return fmt.Errorf("read child manifest blob %s: %w", digest, err)
			}
			visiting[digest] = true
			childErr := s.inspectManifestDocument(childData, references, visiting)
			delete(visiting, digest)
			if childErr != nil {
				return fmt.Errorf("inspect child manifest %s: %w", digest, childErr)
			}
		} else {
			if err := s.inspectDescriptors(append([]ollamaDescriptor{}, child.Layers...), child.Config, references); err != nil {
				return err
			}
			if len(child.Manifests) > 0 {
				childData, err := json.Marshal(ollamaManifest{SchemaVersion: 2, Manifests: child.Manifests})
				if err != nil {
					return err
				}
				if err := s.inspectManifestDocument(childData, references, visiting); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *ollamaScanState) inspectDescriptors(layers []ollamaDescriptor, config ollamaDescriptor, references map[string]int64) error {
	descriptors := layers
	if config.Digest != "" {
		descriptors = append(descriptors, config)
	}
	for _, descriptor := range descriptors {
		digest, ok := ollamaBlobDigest(descriptor.Digest)
		if !ok {
			return fmt.Errorf("invalid blob digest %q", descriptor.Digest)
		}
		if _, valid := s.verifyBlob(digest, descriptor.Size, references); !valid {
			continue
		}
	}
	return nil
}

// verifyBlob validates a provider blob once per store scan and adds it to the
// top-level manifest's reference set. It never follows a symlink in the blobs
// directory and checks both the descriptor size and content SHA-256.
func (s *ollamaScanState) verifyBlob(digest string, expectedSize int64, references map[string]int64) (int64, bool) {
	if actualSize, ok := s.verifiedBlobs[digest]; ok {
		if expectedSize > 0 && actualSize != expectedSize {
			s.invalidBlobs = append(s.invalidBlobs, fmt.Sprintf("%s: size mismatch (manifest=%d, file=%d)", digest, expectedSize, actualSize))
			return actualSize, false
		}
		references[digest] = actualSize
		return actualSize, true
	}
	blobPath := filepath.Join(s.blobsRoot, "sha256-"+digest)
	blobInfo, err := os.Lstat(blobPath)
	if errors.Is(err, os.ErrNotExist) {
		s.missingBlobs = append(s.missingBlobs, digest)
		return 0, false
	}
	if err != nil {
		s.invalidBlobs = append(s.invalidBlobs, digest+": "+err.Error())
		return 0, false
	}
	if blobInfo.Mode()&os.ModeSymlink != 0 || !blobInfo.Mode().IsRegular() {
		s.invalidBlobs = append(s.invalidBlobs, digest+": blob is not a regular file")
		return 0, false
	}
	if expectedSize > 0 && blobInfo.Size() != expectedSize {
		s.invalidBlobs = append(s.invalidBlobs, fmt.Sprintf("%s: size mismatch (manifest=%d, file=%d)", digest, expectedSize, blobInfo.Size()))
		return 0, false
	}
	actual, size, hashErr := sha256File(s.ctx, blobPath)
	if hashErr != nil {
		s.invalidBlobs = append(s.invalidBlobs, digest+": hash failed: "+hashErr.Error())
		return 0, false
	}
	if actual != digest {
		s.invalidBlobs = append(s.invalidBlobs, digest+": SHA-256 content mismatch")
		return 0, false
	}
	s.verifiedBlobs[digest] = size
	s.allBlobs[digest] = size
	references[digest] = size
	return size, true
}

// manifestSymlinkBlobDigest accepts the exact symlink layout Ollama uses for
// v2 manifests: a named file linking directly to blobs/sha256-<digest> within
// the same store. Any external or non-content-addressed link is rejected.
func manifestSymlinkBlobDigest(blobsRoot, manifestPath string) (string, error) {
	target, err := filepath.EvalSymlinks(manifestPath)
	if err != nil {
		return "", fmt.Errorf("resolve manifest symlink: %w", err)
	}
	target, err = filepath.Abs(target)
	if err != nil {
		return "", err
	}
	blobsRoot, err = filepath.Abs(blobsRoot)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(blobsRoot, target)
	if err != nil || filepath.Dir(relative) != "." || filepath.IsAbs(relative) || strings.HasPrefix(relative, "..") {
		return "", fmt.Errorf("manifest symlink target %q is outside this store's blobs directory", target)
	}
	base := filepath.Base(relative)
	if !strings.HasPrefix(base, "sha256-") {
		return "", fmt.Errorf("manifest symlink target %q is not a SHA-256 blob", target)
	}
	digest, ok := ollamaBlobDigest(strings.Replace(base, "sha256-", "sha256:", 1))
	if !ok {
		return "", fmt.Errorf("manifest symlink target %q has an invalid digest", target)
	}
	expected := filepath.Join(blobsRoot, "sha256-"+digest)
	targetInfo, targetErr := os.Stat(target)
	expectedInfo, expectedErr := os.Stat(expected)
	if targetErr != nil || expectedErr != nil || !os.SameFile(targetInfo, expectedInfo) {
		return "", fmt.Errorf("manifest symlink target %q does not resolve to its expected store blob", target)
	}
	return digest, nil
}

func ollamaBlobDigest(raw string) (string, bool) {
	if !strings.HasPrefix(raw, "sha256:") {
		return "", false
	}
	digest := strings.TrimPrefix(raw, "sha256:")
	if len(digest) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return "", false
	}
	return strings.ToLower(digest), true
}

func sha256File(ctx context.Context, path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	hasher := sha256.New()
	buf := make([]byte, 4*1024*1024)
	var total int64
	for {
		select {
		case <-ctx.Done():
			return "", total, ctx.Err()
		default:
		}
		n, readErr := file.Read(buf)
		if n > 0 {
			_, _ = hasher.Write(buf[:n])
			total += int64(n)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return "", total, readErr
		}
	}
	return hex.EncodeToString(hasher.Sum(nil)), total, nil
}

func sameOrNestedPath(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel))
}

func mustRelative(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

func uniqueSorted(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	sort.Strings(out)
	return out
}
