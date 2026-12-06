// Command romy-store-migrate audits and safely copies Ollama model stores.
// It never deletes, renames or modifies the source store.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"strings"
	"time"

	"romy/internal/storage"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "romy-store-migrate:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: romy-store-migrate plan|copy --source <ollama-models-dir> --destination <ollama-models-dir> [--execute --owner-user romycore --owner-group romycore]")
	}
	command := args[0]
	if command != "plan" && command != "copy" {
		return fmt.Errorf("unknown command %q; expected plan or copy", command)
	}
	fs := flag.NewFlagSet("romy-store-migrate "+command, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	source := fs.String("source", "/var/lib/ollama/.ollama/models", "legacy Ollama model-store directory")
	destination := fs.String("destination", "/srv/models/providers/ollama/models", "authoritative Ollama model-store directory")
	execute := fs.Bool("execute", false, "approve copying verified missing model artifacts; the source is never deleted")
	ownerUser := fs.String("owner-user", "romycore", "owner for newly copied destination files")
	ownerGroup := fs.String("owner-group", "romycore", "group for newly copied destination files")
	jsonOutput := fs.Bool("json", false, "emit machine-readable JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || strings.TrimSpace(*source) == "" || strings.TrimSpace(*destination) == "" {
		return errors.New("--source and --destination are required; no positional arguments are accepted")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
	defer cancel()
	plan, err := storage.PlanOllamaStoreMigration(ctx, *source, *destination)
	if err != nil {
		return err
	}
	processErr := storage.CheckOllamaStoreProcesses(ctx, *source, *destination)
	executionReady := plan.SafeToExecute && processErr == nil
	if command == "plan" || !*execute {
		out := map[string]any{"plan": plan, "execution_ready": executionReady, "source_will_be_preserved": true}
		if processErr != nil {
			out["execution_blocker"] = processErr.Error()
		}
		if *jsonOutput {
			return writeJSON(out)
		}
		printPlan(plan, executionReady, processErr)
		if command == "copy" && !*execute {
			return errors.New("dry run only: repeat with copy --execute after the plan is clean and all Ollama servers using either store are stopped")
		}
		return nil
	}
	if !*execute {
		return errors.New("copy requires explicit --execute")
	}
	if processErr != nil {
		return processErr
	}
	if !plan.SafeToExecute {
		return errors.New("migration plan is not safe to execute; resolve listed missing, corrupt or conflicting artifacts first")
	}
	if os.Geteuid() != 0 {
		return errors.New("copy requires root privileges to preserve romycore ownership; rerun with sudo")
	}
	uid, err := lookupUID(*ownerUser)
	if err != nil {
		return err
	}
	gid, err := lookupGID(*ownerGroup)
	if err != nil {
		return err
	}
	result, err := storage.CopyOllamaStore(ctx, *source, *destination, uid, gid)
	if err != nil {
		return err
	}
	if *jsonOutput {
		return writeJSON(map[string]any{"ok": true, "result": result, "source_deleted": false})
	}
	fmt.Printf("Copied %d blobs and %d manifests; reused %d blobs and %d manifests.\n", len(result.CopiedBlobs), len(result.CopiedManifests), len(result.ReusedBlobs), len(result.ReusedManifests))
	fmt.Printf("Verified %d manifests and %d blobs in %s.\n", result.VerifiedManifest, result.VerifiedBlobs, result.DestinationPath)
	fmt.Println("The source store was preserved. No source files were removed or modified.")
	return nil
}

func lookupUID(name string) (int, error) {
	entry, err := user.Lookup(name)
	if err != nil {
		return 0, fmt.Errorf("lookup owner user %q: %w", name, err)
	}
	value, err := strconv.Atoi(entry.Uid)
	if err != nil {
		return 0, fmt.Errorf("parse UID for %q: %w", name, err)
	}
	return value, nil
}

func lookupGID(name string) (int, error) {
	entry, err := user.LookupGroup(name)
	if err != nil {
		return 0, fmt.Errorf("lookup owner group %q: %w", name, err)
	}
	value, err := strconv.Atoi(entry.Gid)
	if err != nil {
		return 0, fmt.Errorf("parse GID for %q: %w", name, err)
	}
	return value, nil
}

func writeJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func printPlan(plan storage.OllamaMigrationPlan, executionReady bool, processErr error) {
	fmt.Printf("Source:      %s (%d manifests, %d unique blobs, %.2f GiB referenced)\n", plan.Source.Path, plan.Source.ManifestCount, plan.Source.UniqueBlobCount, float64(plan.Source.ReferencedBytes)/(1<<30))
	fmt.Printf("Destination: %s (%d manifests, %d unique blobs, %.2f GiB referenced)\n", plan.Destination.Path, plan.Destination.ManifestCount, plan.Destination.UniqueBlobCount, float64(plan.Destination.ReferencedBytes)/(1<<30))
	fmt.Printf("New manifests: %d | existing manifests: %d | conflicts: %d\n", len(plan.NewManifests), len(plan.ExistingManifests), len(plan.ManifestConflicts))
	fmt.Printf("Blobs to copy: %d | already present: %d | bytes to copy: %.2f GiB\n", len(plan.BlobsToCopy), len(plan.BlobsAlreadyPresent), float64(plan.BytesToCopy)/(1<<30))
	fmt.Printf("Content integrity safe: %t | execution ready: %t\n", plan.SafeToExecute, executionReady)
	if processErr != nil {
		fmt.Printf("Execution blocker: %s\n", processErr)
	}
	for _, warning := range plan.Warnings {
		fmt.Printf("Warning: %s\n", warning)
	}
	fmt.Println("Dry run only. Source files are never deleted by this tool.")
}
