package hardware

import (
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
