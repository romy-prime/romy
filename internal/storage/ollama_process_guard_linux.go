//go:build linux

package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func ensureNoOllamaProcessUsing(ctx context.Context, source, destination string) error {
	sourceIdentity, err := IdentifyPhysicalStore("ollama", source)
	if err != nil {
		return err
	}
	destinationIdentity, err := IdentifyPhysicalStore("ollama", destination)
	if err != nil {
		return err
	}
	return ensureNoOllamaProcessUsingProc(ctx, "/proc", sourceIdentity, destinationIdentity)
}

func ensureNoOllamaProcessUsingProc(ctx context.Context, procRoot string, sourceIdentity, destinationIdentity PhysicalStoreIdentity) error {
	wanted := map[string]bool{sourceIdentity.Key: true, destinationIdentity.Key: true}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return fmt.Errorf("cannot inspect running provider processes: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		base := filepath.Join(procRoot, entry.Name())
		executable, exeErr := os.Readlink(filepath.Join(base, "exe"))
		if exeErr != nil || strings.ToLower(filepath.Base(executable)) != "ollama" {
			// Ignore sudo/shell wrappers. Only the actual provider server binary
			// owns and mutates the store; its child process is inspected below.
			continue
		}
		cmdData, readErr := os.ReadFile(filepath.Join(base, "cmdline"))
		if readErr != nil {
			continue
		}
		args := strings.Fields(strings.ReplaceAll(string(cmdData), "\x00", " "))
		if len(args) < 2 || args[1] != "serve" {
			continue
		}
		envData, envErr := os.ReadFile(filepath.Join(base, "environ"))
		if envErr != nil {
			return fmt.Errorf("cannot prove whether Ollama process %s uses a migration store (environment unreadable): %w", entry.Name(), envErr)
		}
		env := map[string]string{}
		for _, item := range strings.Split(string(envData), "\x00") {
			key, value, ok := strings.Cut(item, "=")
			if ok && (key == "OLLAMA_MODELS" || key == "HOME") {
				env[key] = value
			}
		}
		storePath := strings.TrimSpace(env["OLLAMA_MODELS"])
		if storePath == "" {
			home := strings.TrimSpace(env["HOME"])
			if home == "" {
				return fmt.Errorf("cannot prove which model store Ollama process %s uses; OLLAMA_MODELS and HOME are absent", entry.Name())
			}
			storePath = filepath.Join(home, ".ollama", "models")
		}
		identity, pathErr := IdentifyPhysicalStore("ollama", storePath)
		if pathErr != nil {
			return fmt.Errorf("cannot resolve model store for Ollama process %s: %w", entry.Name(), pathErr)
		}
		if wanted[identity.Key] {
			return fmt.Errorf("Ollama process %s is still running against migration source or destination %s; migration requires both stores to be quiescent", entry.Name(), identity.CanonicalPath)
		}
	}
	return nil
}
