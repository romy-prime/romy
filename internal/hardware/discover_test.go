package hardware

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRenderNodesByPCIMapsEachNodeToItsOwningDevice(t *testing.T) {
	root := t.TempDir()
	classDir := filepath.Join(root, "sys", "class", "drm")
	devDir := filepath.Join(root, "dev", "dri")

	devices := []struct {
		node string
		pci  string
	}{
		{node: "renderD128", pci: "0000:17:00.0"},
		{node: "renderD129", pci: "0000:01:00.0"},
	}
	for _, item := range devices {
		nodeDir := filepath.Join(classDir, item.node)
		pciDir := filepath.Join(root, "sys", "devices", "pci0000:00", item.pci)
		if err := os.MkdirAll(nodeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(pciDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(pciDir, filepath.Join(nodeDir, "device")); err != nil {
			t.Fatal(err)
		}
	}

	got, total, unmapped := renderNodesByPCI(classDir, devDir)
	if total != 2 {
		t.Fatalf("total nodes = %d, want 2", total)
	}
	if unmapped != 0 {
		t.Fatalf("unmapped nodes = %d, want 0", unmapped)
	}
	want := map[string][]string{
		"0000:17:00.0": {filepath.Join(devDir, "renderD128")},
		"0000:01:00.0": {filepath.Join(devDir, "renderD129")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mapping = %#v, want %#v", got, want)
	}
}

func TestRenderNodesByPCIReportsUnmappedNodes(t *testing.T) {
	root := t.TempDir()
	classDir := filepath.Join(root, "sys", "class", "drm")
	if err := os.MkdirAll(filepath.Join(classDir, "renderD128"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, total, unmapped := renderNodesByPCI(classDir, filepath.Join(root, "dev", "dri"))
	if len(got) != 0 || total != 1 || unmapped != 1 {
		t.Fatalf("mapping = %#v, total = %d, unmapped = %d; want empty mapping, 1, 1", got, total, unmapped)
	}
}


func TestDiscoverSkipsLiveRuntimeCommandsWhenRequested(t *testing.T) {
	root := t.TempDir()
	probeLog := filepath.Join(root, "probes.log")
	for _, name := range []string{"nvidia-smi", "rocminfo", "vulkaninfo", "clinfo"} {
		script := "#!/bin/sh\\nprintf '%s\\n' \\"" + name + "\\" >> \\"$ROMY_HARDWARE_PROBE_TEST_LOG\\"\\n"
		if err := os.WriteFile(filepath.Join(root, name), []byte(script), 0o755); err != nil {
			t.Fatalf("write fake %s: %v", name, err)
		}
	}
	t.Setenv("PATH", root)
	t.Setenv("ROMY_HARDWARE_PROBE_TEST_LOG", probeLog)
	t.Setenv("ROMY_SKIP_HARDWARE_RUNTIME_PROBES", "1")

	report := Discover(context.Background())
	if len(report.Runtimes) != 4 {
		t.Fatalf("runtime checks = %d, want 4", len(report.Runtimes))
	}
	for _, check := range report.Runtimes {
		if check.Status != "not_checked" {
			t.Errorf("runtime %q status = %q, want not_checked", check.Name, check.Status)
		}
		if check.Detail != "Skipped by ROMY_SKIP_HARDWARE_RUNTIME_PROBES" {
			t.Errorf("runtime %q detail = %q", check.Name, check.Detail)
		}
	}
	if _, err := os.Stat(probeLog); !os.IsNotExist(err) {
		t.Fatalf("a live runtime command was executed; probe log stat error = %v", err)
	}
}

func TestEnrichGPUVRAMSkipsNVIDIAUtilityWhenRequested(t *testing.T) {
	root := t.TempDir()
	probeLog := filepath.Join(root, "nvidia-smi.log")
	script := "#!/bin/sh\\nprintf 'called\\n' >> \\"$ROMY_HARDWARE_PROBE_TEST_LOG\\"\\n"
	if err := os.WriteFile(filepath.Join(root, "nvidia-smi"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake nvidia-smi: %v", err)
	}
	t.Setenv("PATH", root)
	t.Setenv("ROMY_HARDWARE_PROBE_TEST_LOG", probeLog)
	t.Setenv("ROMY_SKIP_HARDWARE_RUNTIME_PROBES", "true")

	enrichGPUVRAM(context.Background(), []Device{{ID: "0000:01:00.0", Vendor: "NVIDIA"}})
	if _, err := os.Stat(probeLog); !os.IsNotExist(err) {
		t.Fatalf("nvidia-smi was executed; probe log stat error = %v", err)
	}
}
