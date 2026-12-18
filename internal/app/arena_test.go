package app

import (
	"testing"
	"time"

	"romy/internal/advisor"
	"romy/internal/config"
	"romy/internal/hardware"
	"romy/internal/modelcatalog"
	"romy/internal/providers"
	"romy/internal/runtimes"
)

func testArenaSnapshot() ArenaSnapshot {
	return ArenaSnapshot{
		SchemaVersion: arenaSnapshotSchemaVersion,
		SnapshotID: "hive-test",
		CapturedAt: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC),
		Hardware: hardware.Report{
			OS: "linux",
			CPU: hardware.CPU{Architecture: "amd64", Model: "Test CPU", LogicalCPUs: 16},
			Memory: hardware.Memory{TotalBytes: 64 << 30},
			GPUs: []hardware.Device{{
				ID: "0000:01:00.0", Vendor: "NVIDIA", DeviceID: "2204",
				Driver: "test-driver", Role: "gpu", VRAMTotalBytes: 24 << 30,
			}},
			Runtimes: []hardware.RuntimeCheck{{Name: "cuda", Status: "available", Version: "12.8"}},
		},
		Pipes: []advisor.LivePipe{{
			BackendID: "gpu", Provider: "ollama", ComputeTag: "CUDA",
			State: "running", Managed: true, Enabled: true,
			InstalledModels: []string{"test-model"},
		}},
		Runtime: runtimes.Snapshot{
			Mode: "system",
			Providers: []runtimes.ProviderStatus{{
				BackendID: "gpu", Provider: "ollama", Management: "managed",
				State: "running", AutoStart: true,
			}},
		},
		Backends: []ArenaBackendStatus{{
			ID: "gpu", Name: "GPU", Provider: "ollama", Enabled: true,
			Managed: true, ExecutionTarget: "gpu", TargetVerified: true,
			ComputeTag: "CUDA", State: "running", RuntimeVersion: "0.14.0",
		}},
		InstalledModels: modelcatalog.Snapshot{
			Entries: []modelcatalog.Entry{{
				ID: "model-entry", Name: "test-model",
				Artifacts: []modelcatalog.Artifact{{
					Digest: "sha256:artifact", Format: "gguf", SizeBytes: 1024,
					Providers: []string{"ollama"},
					Installations: []modelcatalog.Installation{{
						Provider: "ollama", BackendID: "gpu", ModelID: "test-model",
					}},
				}},
			}},
		},
		Providers: []providers.Info{{
			ID: "ollama", Status: "available",
			Operations: []string{"inference.chat"},
			Modalities: []string{"text"},
			ModelFormats: []string{"gguf"},
		}},
		Assignments: map[string]config.Assignment{
			"coach.advise": {BackendID: "gpu", Model: "test-model"},
		},
	}
}

func TestArenaSnapshotFingerprintIsDeterministic(t *testing.T) {
	snapshot := testArenaSnapshot()
	first, err := arenaSnapshotFingerprint(snapshot)
	if err != nil { t.Fatal(err) }
	second, err := arenaSnapshotFingerprint(snapshot)
	if err != nil { t.Fatal(err) }
	if first != second { t.Fatalf("same hive state produced different fingerprints: %q != %q", first, second) }
}

func TestArenaSnapshotFingerprintTracksConfigurationChanges(t *testing.T) {
	base := testArenaSnapshot()
	fingerprint, err := arenaSnapshotFingerprint(base)
	if err != nil { t.Fatal(err) }

	tests := []struct {
		name string
		mutate func(*ArenaSnapshot)
	}{
		{
			name: "additional GPU",
			mutate: func(s *ArenaSnapshot) {
				s.Hardware.GPUs = append(s.Hardware.GPUs, hardware.Device{
					ID: "0000:02:00.0", Vendor: "NVIDIA", DeviceID: "2204",
					Driver: "test-driver", Role: "gpu", VRAMTotalBytes: 24 << 30,
				})
			},
		},
		{
			name: "vendor runtime version",
			mutate: func(s *ArenaSnapshot) {
				s.Hardware.Runtimes[0].Version = "13.0"
			},
		},
		{
			name: "provider runtime version",
			mutate: func(s *ArenaSnapshot) {
				s.Backends[0].RuntimeVersion = "0.15.0"
			},
		},
		{
			name: "provider adapter operations",
			mutate: func(s *ArenaSnapshot) {
				s.Providers[0].Operations = append(s.Providers[0].Operations, "inference.generate")
			},
		},
		{
			name: "pipe availability",
			mutate: func(s *ArenaSnapshot) {
				s.Pipes = append(s.Pipes, advisor.LivePipe{
					BackendID: "cpu", Provider: "ollama", ComputeTag: "CPU",
					State: "running", Managed: true, Enabled: true,
				})
			},
		},
		{
			name: "model artifact",
			mutate: func(s *ArenaSnapshot) {
				s.InstalledModels.Entries[0].Artifacts[0].Digest = "sha256:changed"
			},
		},
		{
			name: "capability assignment",
			mutate: func(s *ArenaSnapshot) {
				s.Assignments["coach.advise"] = config.Assignment{BackendID: "cpu", Model: "other-model"}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			changed := testArenaSnapshot()
			test.mutate(&changed)
			got, err := arenaSnapshotFingerprint(changed)
			if err != nil { t.Fatal(err) }
			if got == fingerprint { t.Fatalf("%s did not invalidate the hive snapshot fingerprint", test.name) }
		})
	}
}

func TestArenaRunDigestChangesWithEvidence(t *testing.T) {
	report := ArenaRunReport{
		SchemaVersion: arenaSnapshotSchemaVersion,
		Run: ArenaRun{
			ID: "run-1", Role: "coach",
			StartedAt: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC),
			FinishedAt: time.Date(2026, 12, 18, 12, 1, 0, 0, time.UTC),
			Results: []ArenaRunResult{{PromptID: "p1", Response: "first response", OK: true}},
		},
	}
	first, err := arenaRunDigest(report)
	if err != nil { t.Fatal(err) }
	report.Run.Results[0].Response = "changed response"
	second, err := arenaRunDigest(report)
	if err != nil { t.Fatal(err) }
	if first == second { t.Fatal("changing the reviewed model response did not change the evidence digest") }
}
