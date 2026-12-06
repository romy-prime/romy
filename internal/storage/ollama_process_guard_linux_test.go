//go:build linux

package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func writeFakeOllamaProcess(t *testing.T, procRoot, pid, executable, commandLine, environment string) {
	t.Helper()
	base := filepath.Join(procRoot, pid)
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(executable, filepath.Join(base, "exe")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "cmdline"), []byte(commandLine), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "environ"), []byte(environment), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOllamaProcessGuardBlocksProviderUsingEitherStore(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "legacy-models")
	destination := filepath.Join(root, "ssd-models")
	if err := os.MkdirAll(source, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(destination, 0o750); err != nil {
		t.Fatal(err)
	}
	procRoot := filepath.Join(root, "proc")
	writeFakeOllamaProcess(t, procRoot, "1234", "/usr/bin/ollama", "/usr/bin/ollama\x00serve\x00", "HOME=/var/lib/romycore\x00OLLAMA_MODELS="+destination+"\x00")
	sourceID, err := IdentifyPhysicalStore("ollama", source)
	if err != nil {
		t.Fatal(err)
	}
	destinationID, err := IdentifyPhysicalStore("ollama", destination)
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureNoOllamaProcessUsingProc(context.Background(), procRoot, sourceID, destinationID); err == nil {
		t.Fatal("expected provider using destination store to block migration")
	}
}

func TestOllamaProcessGuardIgnoresSudoWrapperButChecksProviderChild(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "legacy-models")
	destination := filepath.Join(root, "ssd-models")
	if err := os.MkdirAll(source, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(destination, 0o750); err != nil {
		t.Fatal(err)
	}
	procRoot := filepath.Join(root, "proc")
	writeFakeOllamaProcess(t, procRoot, "2000", "/usr/bin/sudo", "sudo\x00-u\x00ollama\x00env\x00OLLAMA_MODELS="+destination+"\x00/usr/bin/ollama\x00serve\x00", "HOME=/home/h3x\x00")
	sourceID, err := IdentifyPhysicalStore("ollama", source)
	if err != nil {
		t.Fatal(err)
	}
	destinationID, err := IdentifyPhysicalStore("ollama", destination)
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureNoOllamaProcessUsingProc(context.Background(), procRoot, sourceID, destinationID); err != nil {
		t.Fatalf("sudo wrapper must not be mistaken for the provider process: %v", err)
	}
	writeFakeOllamaProcess(t, procRoot, "2001", "/usr/bin/ollama", "/usr/bin/ollama\x00serve\x00", "HOME=/var/lib/romycore\x00OLLAMA_MODELS="+destination+"\x00")
	if err := ensureNoOllamaProcessUsingProc(context.Background(), procRoot, sourceID, destinationID); err == nil {
		t.Fatal("expected the actual Ollama child process to block migration")
	}
}

func TestOllamaProcessGuardFailsClosedWhenStoreCannotBeDetermined(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "legacy-models")
	destination := filepath.Join(root, "ssd-models")
	if err := os.MkdirAll(source, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(destination, 0o750); err != nil {
		t.Fatal(err)
	}
	procRoot := filepath.Join(root, "proc")
	writeFakeOllamaProcess(t, procRoot, "3000", "/usr/bin/ollama", "/usr/bin/ollama\x00serve\x00", "PATH=/usr/bin\x00")
	sourceID, err := IdentifyPhysicalStore("ollama", source)
	if err != nil {
		t.Fatal(err)
	}
	destinationID, err := IdentifyPhysicalStore("ollama", destination)
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureNoOllamaProcessUsingProc(context.Background(), procRoot, sourceID, destinationID); err == nil {
		t.Fatal("expected unknown provider store to fail closed")
	}
}
