package app

import (
	"path/filepath"
	"testing"

	"romy/internal/advisor"
	"romy/internal/hardware"
	"romy/internal/jobs"
)

func TestDynamicCatalogIncludesDownloadingAndInstalledLibraryModels(t *testing.T) {
	jm, err := jobs.NewManager(filepath.Join(t.TempDir(), "jobs.json"))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	svc := &Service{Jobs: jm}

	hw := hardware.Report{
		OS:     "linux",
		CPU:    hardware.CPU{Architecture: "amd64", Model: "AMD Ryzen 9 9950X", LogicalCPUs: 32},
		Memory: hardware.Memory{TotalBytes: 64 * 1024 * 1024 * 1024, AvailableBytes: 50 * 1024 * 1024 * 1024},
		GPUs: []hardware.Device{
			{ID: "0000:01:00.0", Vendor: "NVIDIA", Role: "gpu", RuntimeName: "NVIDIA GeForce RTX 4060", VRAMTotalBytes: 8 * 1024 * 1024 * 1024, VRAMFreeBytes: 7500 * 1024 * 1024},
		},
		Runtimes: []hardware.RuntimeCheck{
			{Name: "NVIDIA management/driver interface", Status: "available"},
		},
	}
	profile := advisor.BuildHardwareProfile(hw)
	adapters := map[string]bool{"ollama": true}

	// 1. Active Ollama Library download ("dolphin3") not in builtinCatalog must appear as "installing".
	job, err := jm.Create(jobs.Job{
		Type:       "model.install",
		Name:       "Download dolphin3",
		Model:      "dolphin3",
		Status:     "running",
		Progress:   42,
		BytesTotal: 4900 * 1024 * 1024,
		Message:    "pulling layer 42%",
	})
	if err != nil {
		t.Fatalf("Create job: %v", err)
	}

	installedSet := map[string]bool{
		"qwen2.5:3b":              true,
		"nomic-embed-text:latest": true,
	}
	installedMeta := map[string]installedModelInfo{
		"qwen2.5:3b":       {Ref: "qwen2.5:3b", Provider: "ollama", SizeBytes: 2200 * 1024 * 1024},
		"nomic-embed-text": {Ref: "nomic-embed-text:latest", Provider: "ollama", SizeBytes: 280 * 1024 * 1024},
		"gemma2:9b":        {Ref: "gemma2:9b", Provider: "ollama", SizeBytes: 5400 * 1024 * 1024},
	}
	installedSet["gemma2:9b"] = true

	all := advisor.EvaluateCatalog(profile, installedSet, adapters)
	all = svc.appendDynamicCatalogModels(all, profile, installedSet, installedMeta, adapters)
	svc.annotateCatalogInstallStates(all)
	advisor.SortCatalogResults(all)

	var foundDolphin, foundGemma *advisor.CatalogFitResult
	qwenCount := 0
	nomicCount := 0
	for i := range all {
		it := &all[i]
		switch canonicalModelRef(it.Item.InstallRef) {
		case "dolphin3":
			foundDolphin = it
		case "gemma2:9b":
			foundGemma = it
		case "qwen2.5:3b":
			qwenCount++
		case "nomic-embed-text":
			nomicCount++
		}
	}

	if qwenCount != 1 || nomicCount != 1 {
		t.Fatalf("builtin models must not be duplicated: qwen2.5:3b=%d nomic-embed-text=%d", qwenCount, nomicCount)
	}
	if foundDolphin == nil {
		t.Fatalf("expected downloading dolphin3 to appear in catalog")
	}
	if foundDolphin.InstallState != "installing" || foundDolphin.InstallProgress != 42 || foundDolphin.Item.WeightBytes != 4900*1024*1024 {
		t.Fatalf("unexpected downloading dolphin3 state: %+v", *foundDolphin)
	}
	if foundGemma == nil || !foundGemma.AlreadyInstalled || foundGemma.InstallState != "installed" {
		t.Fatalf("expected installed non-builtin gemma2:9b to appear as installed: %+v", foundGemma)
	}

	// 2. Once dolphin3 completes and shows up in live inventory as dolphin3:latest,
	// it must appear exactly once with AlreadyInstalled=true and InstallState="installed".
	_ = jm.Update(job.ID, func(j *jobs.Job) {
		j.Status = "succeeded"
		j.Progress = 100
	})
	installedSet["dolphin3:latest"] = true
	installedMeta["dolphin3"] = installedModelInfo{
		Ref:       "dolphin3:latest",
		Provider:  "ollama",
		SizeBytes: 4683075271,
	}

	all2 := advisor.EvaluateCatalog(profile, installedSet, adapters)
	all2 = svc.appendDynamicCatalogModels(all2, profile, installedSet, installedMeta, adapters)
	svc.annotateCatalogInstallStates(all2)
	advisor.SortCatalogResults(all2)

	dolphinCount := 0
	for i := range all2 {
		if canonicalModelRef(all2[i].Item.InstallRef) == "dolphin3" {
			dolphinCount++
			if !all2[i].AlreadyInstalled || all2[i].InstallState != "installed" {
				t.Fatalf("expected completed dolphin3 to be installed, got %+v", all2[i])
			}
			if all2[i].Item.WeightBytes != 4683075271 {
				t.Fatalf("expected real disk weight bytes for dolphin3, got %d", all2[i].Item.WeightBytes)
			}
		}
	}
	if dolphinCount != 1 {
		t.Fatalf("expected exactly 1 dolphin3 entry after completion, got %d", dolphinCount)
	}
}
