package provision

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"romy/internal/config"
)

const sampleLsblkJSON = `{
  "blockdevices": [
    {
      "name": "nvme0n1",
      "path": "/dev/nvme0n1",
      "type": "disk",
      "size": 1000204886016,
      "fstype": null,
      "uuid": null,
      "mountpoint": null,
      "label": null,
      "model": "Samsung SSD 990 PRO",
      "rota": false,
      "pkname": null,
      "rm": false,
      "children": [
        {
          "name": "nvme0n1p1",
          "path": "/dev/nvme0n1p1",
          "type": "part",
          "size": 500107862016,
          "fstype": "btrfs",
          "uuid": "1111-aaaa",
          "mountpoint": "/home/ai_ssd",
          "label": "AI_SSD",
          "model": null,
          "rota": false,
          "pkname": "nvme0n1",
          "rm": false
        },
        {
          "name": "nvme0n1p2",
          "path": "/dev/nvme0n1p2",
          "type": "part",
          "size": 500000000000,
          "fstype": "ext4",
          "uuid": "2222-bbbb",
          "mountpoint": "/",
          "label": "ROOT",
          "model": null,
          "rota": false,
          "pkname": "nvme0n1",
          "rm": false
        }
      ]
    },
    {
      "name": "sda",
      "path": "/dev/sda",
      "type": "disk",
      "size": 8001563222016,
      "fstype": null,
      "uuid": null,
      "mountpoint": null,
      "label": null,
      "model": "ST8000DM004",
      "rota": true,
      "pkname": null,
      "rm": false,
      "children": [
        {
          "name": "sda1",
          "path": "/dev/sda1",
          "type": "part",
          "size": 8589934592,
          "fstype": "swap",
          "uuid": "3333-cccc",
          "mountpoint": "[SWAP]",
          "label": null,
          "model": null,
          "rota": true,
          "pkname": "sda",
          "rm": false
        },
        {
          "name": "sda3",
          "path": "/dev/sda3",
          "type": "part",
          "size": 4000000000000,
          "fstype": "xfs",
          "uuid": "4444-dddd",
          "mountpoint": "/home/ai_hdd",
          "label": "AI_HDD",
          "model": null,
          "rota": true,
          "pkname": "sda",
          "rm": false
        },
        {
          "name": "sda4",
          "path": "/dev/sda4",
          "type": "part",
          "size": 500000000000,
          "fstype": null,
          "uuid": null,
          "mountpoint": null,
          "label": null,
          "model": null,
          "rota": true,
          "pkname": "sda",
          "rm": false
        }
      ]
    }
  ]
}`

func TestParseLsblkEnforcesPartitionOnlySafety(t *testing.T) {
	devs, err := ParseLsblkJSON([]byte(sampleLsblkJSON))
	if err != nil {
		t.Fatalf("ParseLsblkJSON failed: %v", err)
	}

	// Whole physical drives MUST be rejected.
	for _, wholeDisk := range []string{"/dev/nvme0n1", "/dev/sda"} {
		if _, err := ValidatePartitionSelection(wholeDisk, devs); err == nil {
			t.Fatalf("expected whole physical disk %s to be rejected", wholeDisk)
		} else if !strings.Contains(err.Error(), "Whole physical drive") {
			t.Fatalf("expected clear whole-drive safety reason for %s, got: %v", wholeDisk, err)
		}
	}

	// OS root & swap partitions MUST be rejected.
	for _, sysPart := range []string{"/dev/nvme0n1p2", "/dev/sda1"} {
		if _, err := ValidatePartitionSelection(sysPart, devs); err == nil {
			t.Fatalf("expected OS/swap partition %s to be rejected", sysPart)
		}
	}

	// Dedicated data partitions MUST be selectable with proper media classification.
	ssdPart, err := ValidatePartitionSelection("/dev/nvme0n1p1", devs)
	if err != nil {
		t.Fatalf("expected /dev/nvme0n1p1 to be selectable: %v", err)
	}
	if ssdPart.MediaClass != "ssd" || ssdPart.MountPoint != "/home/ai_ssd" {
		t.Fatalf("unexpected SSD partition metadata: %+v", ssdPart)
	}

	hddPart, err := ValidatePartitionSelection("/dev/sda3", devs)
	if err != nil {
		t.Fatalf("expected /dev/sda3 to be selectable: %v", err)
	}
	if hddPart.MediaClass != "hdd" || hddPart.MountPoint != "/home/ai_hdd" {
		t.Fatalf("unexpected HDD partition metadata: %+v", hddPart)
	}
}

func TestValidatePlanCoversAllTopologiesAndRejectsWholeDisks(t *testing.T) {
	devs, err := ParseLsblkJSON([]byte(sampleLsblkJSON))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Single SSD default works with zero extra partitions.
	single := ValidatePlan(ProvisionPlan{
		Scope:       "system",
		Topology:    TopologySingleSSD,
		PrimaryRoot: "/var/lib/romycore",
		MemoryTier:  MemoryTierPlan{Enabled: true, Backend: "tmpfs", MountPoint: DefaultWorkingMemoryMount, MaxSizeMB: 4096},
	}, devs, 65536)
	if !single.Valid {
		t.Fatalf("expected single_ssd plan to be valid, errors=%v", single.Errors)
	}
	if single.GeneratedBaseConf == "" || single.GeneratedSnippets["10-storage.conf"] == "" {
		t.Fatalf("expected generated /etc/romycore.conf and 10-storage.conf")
	}

	// 2. Full 3-tier topology (Primary + Dedicated Fast SSD + Deep HDD) with existing mounted partitions.
	full := ValidatePlan(ProvisionPlan{
		Scope:       "system",
		Topology:    TopologySSDFastSSDAndHDD,
		PrimaryRoot: "/var/lib/romycore",
		FastSSD:     &PartitionMountPlan{PartitionDevice: "/dev/nvme0n1p1", MountPoint: "/home/ai_ssd"},
		DeepHDD:     &PartitionMountPlan{PartitionDevice: "/dev/sda3", MountPoint: "/home/ai_hdd"},
		MemoryTier:  MemoryTierPlan{Enabled: true, Backend: "tmpfs", MountPoint: DefaultWorkingMemoryMount, MaxSizeMB: 4096},
	}, devs, 65536)
	if !full.Valid {
		t.Fatalf("expected 3-tier plan to be valid, errors=%v", full.Errors)
	}

	// Verify generated /etc/romycore.conf + snippets parse and merge cleanly via config.LoadConfHierarchy!
	tmp := t.TempDir()
	baseFile := filepath.Join(tmp, "romycore.conf")
	dropInDir := filepath.Join(tmp, "romycore.d")
	if err := os.MkdirAll(dropInDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(baseFile, []byte(full.GeneratedBaseConf), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, body := range full.GeneratedSnippets {
		if err := os.WriteFile(filepath.Join(dropInDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h, err := config.LoadConfHierarchy(baseFile, dropInDir)
	if err != nil {
		t.Fatalf("generated conf hierarchy failed to load: %v", err)
	}
	cfg := config.Config{
		Storage:      config.DefaultStorageSettings(),
		ModelStorage: config.DefaultModelStorageSettings(),
		MemoryTier:   config.DefaultMemoryTierSettings(),
		Runtime:      config.DefaultRuntimeSettings(),
	}
	if _, err := config.ApplyConfHierarchy(&cfg, h); err != nil {
		t.Fatalf("ApplyConfHierarchy on generated files failed: %v", err)
	}
	if cfg.ModelStorage.Root.Path != "/home/ai_ssd/models" {
		t.Fatalf("expected models under /home/ai_ssd/models, got %q", cfg.ModelStorage.Root.Path)
	}
	if !cfg.Storage.AssetArchive.Enabled || cfg.Storage.AssetArchive.Path != "/home/ai_hdd/romy-archive" {
		t.Fatalf("expected deep HDD archive /home/ai_hdd/romy-archive, got %+v", cfg.Storage.AssetArchive)
	}
	if !cfg.MemoryTier.Enabled || cfg.MemoryTier.MaxSizeMB != 4096 {
		t.Fatalf("expected 4096 MiB volatile RAM tier, got %+v", cfg.MemoryTier)
	}

	// 3. Whole disk selection MUST fail validation.
	badWhole := ValidatePlan(ProvisionPlan{
		Scope:       "system",
		Topology:    TopologySSDFastSSD,
		PrimaryRoot: "/var/lib/romycore",
		FastSSD:     &PartitionMountPlan{PartitionDevice: "/dev/nvme0n1", MountPoint: "/mnt/bad"},
	}, devs, 65536)
	if badWhole.Valid {
		t.Fatal("expected plan with whole physical disk /dev/nvme0n1 to be rejected")
	}

	// 4. Unformatted partition without FormatApproved MUST fail validation.
	badUnfmt := ValidatePlan(ProvisionPlan{
		Scope:       "system",
		Topology:    TopologySSDHDD,
		PrimaryRoot: "/var/lib/romycore",
		DeepHDD:     &PartitionMountPlan{PartitionDevice: "/dev/sda4", MountPoint: "/mnt/deep", FormatApproved: false},
	}, devs, 65536)
	if badUnfmt.Valid {
		t.Fatal("expected unformatted partition without FormatApproved to be rejected")
	}
}

func TestSystemdMountUnitNameAndMemoryRecommendation(t *testing.T) {
	if got := SystemdMountUnitName("/home/ai_ssd"); got != "home-ai_ssd.mount" {
		t.Fatalf("unexpected mount unit name: %q", got)
	}
	if got := SystemdMountUnitName("/run/romycore/working-memory"); got != `run-romycore-working\x2dmemory.mount` {
		t.Fatalf("unexpected escaped mount unit name: %q", got)
	}
	if got := RecommendedMemoryTierMB(65536); got != 4096 {
		t.Fatalf("expected 4096 MiB for 64 GiB host, got %d", got)
	}
	if got := RecommendedMemoryTierMB(16384); got != 1536 {
		t.Fatalf("expected 1536 MiB for 16 GiB host, got %d", got)
	}
	if got := RecommendedMemoryTierMB(1024); got != 0 {
		t.Fatalf("expected 0 (disabled recommendation) for 1 GiB host, got %d", got)
	}
}
