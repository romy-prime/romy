package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func createTestOllamaStore(t *testing.T, root, modelRef string, blob []byte, manifestExtra string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "manifests", filepath.Dir(modelRef)), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "blobs"), 0o2770); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(blob)
	digest := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(root, "blobs", "sha256-"+digest), blob, 0o660); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.docker.distribution.manifest.v2+json",
		"config": map[string]any{
			"mediaType": "application/vnd.ollama.image.model",
			"digest":    "sha256:" + digest,
			"size":      len(blob),
		},
		"layers": []any{},
		"extra":  manifestExtra,
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "manifests", modelRef), data, 0o660); err != nil {
		t.Fatal(err)
	}
	return digest
}

func TestPlanOllamaStoreMigrationIsReadOnlyAndDeduplicatesBlobs(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	modelRef := "registry.ollama.ai/library/demo/latest"
	manifestPath := filepath.ToSlash(filepath.Join("manifests", modelRef))
	digest := createTestOllamaStore(t, source, modelRef, []byte("same provider blob"), "source")
	if err := os.MkdirAll(filepath.Join(destination, "manifests"), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(destination, "blobs"), 0o2770); err != nil {
		t.Fatal(err)
	}
	// An unreferenced destination blob with the exact same verified digest is
	// safely reusable without creating a second disk copy.
	if err := os.WriteFile(filepath.Join(destination, "blobs", "sha256-"+digest), []byte("same provider blob"), 0o660); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(filepath.Join(source, "blobs", "sha256-"+digest))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanOllamaStoreMigration(context.Background(), source, destination)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.SafeToExecute {
		t.Fatalf("expected a safe plan, got %#v", plan)
	}
	if len(plan.BlobsToCopy) != 0 || len(plan.BlobsAlreadyPresent) != 1 {
		t.Fatalf("unexpected blob plan: %#v", plan)
	}
	if len(plan.NewManifests) != 1 || plan.NewManifests[0] != manifestPath {
		t.Fatalf("unexpected manifest plan: %#v", plan.NewManifests)
	}
	if _, err := os.Stat(filepath.Join(destination, ".romy-model-store.lock")); !os.IsNotExist(err) {
		t.Fatalf("read-only plan created a lock file: %v", err)
	}
	after, err := os.Stat(filepath.Join(source, "blobs", "sha256-"+digest))
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(after.ModTime()) || before.Size() != after.Size() {
		t.Fatal("source blob metadata changed during read-only planning")
	}
}

func TestCopyOllamaStoreCopiesAndVerifiesWithoutChangingSource(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	modelRef := "registry.ollama.ai/library/demo/latest"
	blob := []byte("model artifact bytes for migration")
	digest := createTestOllamaStore(t, source, modelRef, blob, "same")
	if err := os.MkdirAll(filepath.Join(destination, "manifests"), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(destination, "blobs"), 0o2770); err != nil {
		t.Fatal(err)
	}
	sourceManifest := filepath.Join(source, "manifests", modelRef)
	sourceBlob := filepath.Join(source, "blobs", "sha256-"+digest)
	manifestBefore, err := os.ReadFile(sourceManifest)
	if err != nil {
		t.Fatal(err)
	}
	blobBefore, err := os.ReadFile(sourceBlob)
	if err != nil {
		t.Fatal(err)
	}
	result, err := CopyOllamaStore(context.Background(), source, destination, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	if !result.SourcePreserved || result.VerifiedManifest != 1 || result.VerifiedBlobs != 1 {
		t.Fatalf("unexpected migration result: %#v", result)
	}
	if len(result.CopiedBlobs) != 1 || len(result.CopiedManifests) != 1 {
		t.Fatalf("expected one blob and one manifest copied: %#v", result)
	}
	if got, err := os.ReadFile(filepath.Join(destination, "blobs", "sha256-"+digest)); err != nil || string(got) != string(blob) {
		t.Fatalf("destination blob mismatch: err=%v", err)
	}
	if got, err := os.ReadFile(filepath.Join(destination, "manifests", modelRef)); err != nil || string(got) != string(manifestBefore) {
		t.Fatalf("destination manifest mismatch: err=%v", err)
	}
	if got, err := os.ReadFile(sourceManifest); err != nil || string(got) != string(manifestBefore) {
		t.Fatalf("source manifest changed: err=%v", err)
	}
	if got, err := os.ReadFile(sourceBlob); err != nil || string(got) != string(blobBefore) {
		t.Fatalf("source blob changed: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(source, ".romy-model-store.lock")); !os.IsNotExist(err) {
		t.Fatalf("migration created a lock file in source store: %v", err)
	}
	if _, err := os.Stat(filepath.Join(destination, ".romy-model-store.lock")); err != nil {
		t.Fatalf("destination provider lock not created: %v", err)
	}
}

func TestPlanOllamaStoreMigrationRejectsManifestConflict(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	modelRef := "registry.ollama.ai/library/demo/latest"
	manifestPath := filepath.ToSlash(filepath.Join("manifests", modelRef))
	blob := []byte("same blob content")
	createTestOllamaStore(t, source, modelRef, blob, "source")
	createTestOllamaStore(t, destination, modelRef, blob, "different destination metadata")
	plan, err := PlanOllamaStoreMigration(context.Background(), source, destination)
	if err != nil {
		t.Fatal(err)
	}
	if plan.SafeToExecute || len(plan.ManifestConflicts) != 1 || plan.ManifestConflicts[0] != manifestPath {
		t.Fatalf("expected blocking manifest conflict, got %#v", plan)
	}
}

func TestPlanOllamaStoreMigrationRejectsCorruptSourceBlob(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	modelRef := "registry.ollama.ai/library/demo/latest"
	digest := createTestOllamaStore(t, source, modelRef, []byte("expected content"), "source")
	if err := os.MkdirAll(filepath.Join(destination, "manifests"), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(destination, "blobs"), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "blobs", "sha256-"+digest), []byte("corrupt"), 0o660); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanOllamaStoreMigration(context.Background(), source, destination)
	if err != nil {
		t.Fatal(err)
	}
	if plan.SafeToExecute || len(plan.CorruptSourceBlobs) == 0 {
		t.Fatalf("expected corrupt source blob to block migration: %#v", plan)
	}
}

func TestCopyOllamaStorePreservesV2ManifestLinksAndManifestListBlobs(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	blobs := filepath.Join(source, "blobs")
	v2Name := filepath.Join(source, "manifests-v2", "ollama.com", "library", "demo", "latest")
	if err := os.MkdirAll(blobs, 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(source, "manifests"), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(v2Name), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(destination, "blobs"), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(destination, "manifests"), 0o2770); err != nil {
		t.Fatal(err)
	}

	// The child manifest references the actual model blob. The parent
	// manifest-list references that child manifest by content digest, and the
	// named manifests-v2 entry is a relative symlink to the parent blob.
	modelBlob := []byte("v2 model tensor payload")
	modelSum := sha256.Sum256(modelBlob)
	modelDigest := hex.EncodeToString(modelSum[:])
	if err := os.WriteFile(filepath.Join(blobs, "sha256-"+modelDigest), modelBlob, 0o660); err != nil {
		t.Fatal(err)
	}
	childData, err := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.docker.distribution.manifest.v2+json",
		"config":        map[string]any{"digest": "sha256:" + modelDigest, "size": len(modelBlob)},
		"layers":        []any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	childSum := sha256.Sum256(childData)
	childDigest := hex.EncodeToString(childSum[:])
	if err := os.WriteFile(filepath.Join(blobs, "sha256-"+childDigest), childData, 0o660); err != nil {
		t.Fatal(err)
	}
	parentData, err := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.ollama.manifest.list.v2+json",
		"manifests": []any{map[string]any{
			"mediaType": "application/vnd.ollama.manifest.v2+json",
			"digest":    "sha256:" + childDigest,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	parentSum := sha256.Sum256(parentData)
	parentDigest := hex.EncodeToString(parentSum[:])
	if err := os.WriteFile(filepath.Join(blobs, "sha256-"+parentDigest), parentData, 0o660); err != nil {
		t.Fatal(err)
	}
	linkTarget, err := filepath.Rel(filepath.Dir(v2Name), filepath.Join(blobs, "sha256-"+parentDigest))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linkTarget, v2Name); err != nil {
		t.Fatal(err)
	}

	plan, err := PlanOllamaStoreMigration(context.Background(), source, destination)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.SafeToExecute {
		t.Fatalf("expected v2 manifest list to be safe, got %#v", plan)
	}
	if len(plan.BlobsToCopy) != 3 {
		t.Fatalf("expected model, child-manifest and parent-manifest blobs, got %#v", plan.BlobsToCopy)
	}
	result, err := CopyOllamaStore(context.Background(), source, destination, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	if result.VerifiedManifest != 1 || result.VerifiedBlobs != 3 || !result.SourcePreserved {
		t.Fatalf("unexpected v2 migration result: %#v", result)
	}
	destinationLink := filepath.Join(destination, "manifests-v2", "ollama.com", "library", "demo", "latest")
	linkInfo, err := os.Lstat(destinationLink)
	if err != nil {
		t.Fatal(err)
	}
	if linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Fatal("destination v2 manifest was not preserved as a symlink")
	}
	resolved, err := filepath.EvalSymlinks(destinationLink)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(resolved) != "sha256-"+parentDigest {
		t.Fatalf("destination v2 manifest points to %q, want parent digest %s", resolved, parentDigest)
	}
	repeat, err := CopyOllamaStore(context.Background(), source, destination, -1, -1)
	if err != nil {
		t.Fatalf("repeat migration should safely reuse existing v2 symlink: %v", err)
	}
	if len(repeat.CopiedManifests) != 0 || len(repeat.CopiedBlobs) != 0 || len(repeat.ReusedManifests) != 1 {
		t.Fatalf("repeat migration was not idempotent: %#v", repeat)
	}
	copiedModel, err := os.ReadFile(filepath.Join(destination, "blobs", "sha256-"+modelDigest))
	if err != nil || string(copiedModel) != string(modelBlob) {
		t.Fatalf("copied model blob mismatch: %v", err)
	}
}

func TestPlanOllamaStoreMigrationRejectsExternalManifestSymlink(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	if err := os.MkdirAll(filepath.Join(source, "blobs"), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(source, "manifests-v2", "ollama.com", "library", "demo"), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(source, "manifests"), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(destination, "blobs"), 0o2770); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(destination, "manifests"), 0o2770); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(root, "outside.json")
	if err := os.WriteFile(external, []byte(`{"schemaVersion":2,"config":{},"layers":[]}`), 0o660); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(source, "manifests-v2", "ollama.com", "library", "demo", "latest")
	if err := os.Symlink(external, link); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanOllamaStoreMigration(context.Background(), source, destination)
	if err != nil {
		t.Fatal(err)
	}
	if plan.SafeToExecute || len(plan.Source.InvalidManifests) == 0 {
		t.Fatalf("external v2 manifest symlink must block migration: %#v", plan)
	}
}
