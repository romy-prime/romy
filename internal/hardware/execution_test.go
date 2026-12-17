package hardware

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseVulkanSummaryAndClassifyPCIByUniqueVendorDevice(t *testing.T) {
	summary := `GPU0:
    vendorID = 0x1002
    deviceID = 0x13c0
    deviceType = PHYSICAL_DEVICE_TYPE_INTEGRATED_GPU
    deviceName = AMD Radeon Graphics
GPU1:
    vendorID = 0x10de
    deviceID = 0x2882
    deviceType = PHYSICAL_DEVICE_TYPE_DISCRETE_GPU
    deviceName = NVIDIA GeForce RTX 4060
`
	runtimeDevices := parseVulkanSummary(summary)
	if len(runtimeDevices) != 2 {
		t.Fatalf("parsed %d Vulkan devices, want 2: %#v", len(runtimeDevices), runtimeDevices)
	}
	pciDevices := []Device{
		{ID: "0000:17:00.0", VendorID: "0x1002", DeviceID: "0x13c0", Role: "unclassified"},
		{ID: "0000:01:00.0", VendorID: "0x10de", DeviceID: "0x2882", Role: "unclassified"},
	}
	classifyVulkanDevices(pciDevices, runtimeDevices)
	if pciDevices[0].Role != "igpu" || pciDevices[1].Role != "gpu" {
		t.Fatalf("classified roles = %q, %q; want igpu, gpu", pciDevices[0].Role, pciDevices[1].Role)
	}
	if pciDevices[0].RoleSource != "vulkan-physical-device-type" || pciDevices[1].RuntimeName != "NVIDIA GeForce RTX 4060" {
		t.Fatalf("classification metadata missing: %#v", pciDevices)
	}
}

func TestClassifyVulkanLeavesDuplicatePCIIdentityUnclassified(t *testing.T) {
	pciDevices := []Device{
		{ID: "0000:17:00.0", VendorID: "0x1002", DeviceID: "0x13c0", Role: "unclassified"},
		{ID: "0000:18:00.0", VendorID: "0x1002", DeviceID: "0x13c0", Role: "unclassified"},
	}
	runtimeDevices := []vulkanDevice{{VendorID: "1002", DeviceID: "13c0", DeviceType: "PHYSICAL_DEVICE_TYPE_INTEGRATED_GPU"}}
	classifyVulkanDevices(pciDevices, runtimeDevices)
	for _, device := range pciDevices {
		if device.Role != "unclassified" {
			t.Fatalf("ambiguous device %s incorrectly classified as %q", device.ID, device.Role)
		}
	}
}

func TestAssessExecutionTargetRequiresDeviceRoleMatch(t *testing.T) {
	observation := ExecutionObservation{Status: "observed", Devices: []DeviceActivity{{DeviceID: "0000:17:00.0", Role: "igpu", Source: "drm-fdinfo", MemoryBytes: 1024}}}
	got := AssessExecutionTarget("igpu", observation)
	if !got.Verified || got.Status != "verified" || !reflect.DeepEqual(got.DeviceIDs, []string{"0000:17:00.0"}) {
		t.Fatalf("iGPU assessment = %#v, want verified", got)
	}
	got = AssessExecutionTarget("gpu", observation)
	if got.Verified || got.Status != "mismatch" {
		t.Fatalf("discrete-GPU assessment = %#v, want mismatch", got)
	}
	observation.Devices = append(observation.Devices, DeviceActivity{DeviceID: "0000:01:00.0", Role: "unclassified"})
	got = AssessExecutionTarget("igpu", observation)
	if got.Verified || got.Status != "unverified" {
		t.Fatalf("ambiguous mixed-device assessment = %#v, want unverified", got)
	}
}

func TestParseDRMFDInfoAndScanMapsMemoryToPCI(t *testing.T) {
	root := t.TempDir()
	fdInfoDir := filepath.Join(root, "123", "fdinfo")
	if err := os.MkdirAll(fdInfoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "pos: 0\nflags: 02000002\ndrm-driver: amdgpu\ndrm-pdev: 0000:17:00.0\ndrm-memory-vram: 32 KiB\ndrm-memory-gtt: 96 KiB\ndrm-engine-gfx: 123456 ns\n"
	if err := os.WriteFile(filepath.Join(fdInfoDir, "7"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	devices := []Device{{ID: "0000:17:00.0", Vendor: "AMD", Driver: "amdgpu", RuntimeName: "AMD Radeon Graphics", Role: "igpu", RoleSource: "vulkan-physical-device-type"}}
	activities, scanned, denied := scanDRMFDInfo(root, []int{123}, devices)
	if !scanned || denied || len(activities) != 1 {
		t.Fatalf("scan result = %#v, scanned=%v denied=%v", activities, scanned, denied)
	}
	got := activities[0]
	if got.MemoryBytes != 128*1024 || got.ProcessID != 123 || got.Role != "igpu" || !reflect.DeepEqual(got.Engines, []string{"gfx"}) {
		t.Fatalf("device activity = %#v", got)
	}
}

func TestListenerPIDsMapsTCPListenerInodeToProcess(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "321", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	tcp := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0100007F:2CAD 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 424242\n"
	if err := os.WriteFile(filepath.Join(root, "net", "tcp"), []byte(tcp), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[424242]", filepath.Join(root, "321", "fd", "9")); err != nil {
		t.Fatal(err)
	}
	got, err := listenerPIDs(root, 11437)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []int{321}) {
		t.Fatalf("listener PIDs = %#v, want [321]", got)
	}
	_, uids, _, err := listenerPIDsDetailed(root, 11437)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(uids, []uint32{1000}) {
		t.Fatalf("listener UIDs = %#v, want [1000]", uids)
	}
}

func TestListenerPIDsDetailedFindsCurrentProcessAndUID(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("could not create a loopback test listener: %v", err)
	}
	defer listener.Close()
	port := uint16(listener.Addr().(*net.TCPAddr).Port)

	pids, uids, denied, err := listenerPIDsDetailed("/proc", port)
	if err != nil {
		t.Fatalf("listener discovery failed: %v", err)
	}
	_ = denied // Unrelated processes may be hidden; the listener itself must still be found.
	found := false
	for _, pid := range pids {
		if pid == os.Getpid() {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("current process %d not found among listener PIDs %v", os.Getpid(), pids)
	}
	if !reflect.DeepEqual(uids, []uint32{uint32(os.Geteuid())}) {
		t.Fatalf("listener UIDs = %v, want effective UID %d", uids, os.Geteuid())
	}
}

func TestRuntimeIdentityReportsDifferentServiceAccount(t *testing.T) {
	identity := identifyRuntimeIdentity(1000, []uint32{994})
	if identity.Status != "different-user" || identity.CoreUID != 1000 || !reflect.DeepEqual(identity.ListenerUIDs, []uint32{994}) {
		t.Fatalf("runtime identity = %#v, want core UID 1000 and listener UID 994", identity)
	}
	detail := listenerDiscoveryDetail(identity, true, os.ErrPermission)
	if !strings.Contains(detail, "UID(s) 994") || !strings.Contains(detail, "UID 1000") {
		t.Fatalf("identity detail does not explain account boundary: %q", detail)
	}
}

func TestRuntimeIdentityReportsSharedAccount(t *testing.T) {
	identity := identifyRuntimeIdentity(1000, []uint32{1000})
	if identity.Status != "same-user" {
		t.Fatalf("runtime identity status = %q, want same-user", identity.Status)
	}
	detail := listenerDiscoveryDetail(identity, true, os.ErrPermission)
	if !strings.Contains(detail, "same Linux UID") {
		t.Fatalf("same-user detail = %q", detail)
	}
}

func TestProcessDescendantsIncludesBackendRunnerChildren(t *testing.T) {
	root := t.TempDir()
	for _, item := range []struct{ pid, stat string }{
		{"100", "100 (ollama) S 1 1 1 0 0 0 0 0 0 0 0 0 0 0 0 20 0 1 0 0"},
		{"101", "101 (ollama runner) S 100 100 100 0 0 0 0 0 0 0 0 0 0 0 0 20 0 1 0 0"},
		{"102", "102 (unrelated) S 1 1 1 0 0 0 0 0 0 0 0 0 0 0 0 20 0 1 0 0"},
	} {
		dir := filepath.Join(root, item.pid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(item.stat), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := processDescendants(root, []int{100})
	if !reflect.DeepEqual(got, []int{100, 101}) {
		t.Fatalf("process tree = %#v, want [100 101]", got)
	}
}

func TestReadTrackedEnvironmentDoesNotExposeUnrelatedVariables(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "555")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	environ := "OLLAMA_IGPU_ENABLE=1\x00GGML_VK_VISIBLE_DEVICES=1\x00API_TOKEN=do-not-return\x00"
	if err := os.WriteFile(filepath.Join(dir, "environ"), []byte(environ), 0o600); err != nil {
		t.Fatal(err)
	}
	got, status, limitations := readTrackedEnvironment(root, []int{555})
	want := map[string]string{"OLLAMA_IGPU_ENABLE": "1", "GGML_VK_VISIBLE_DEVICES": "1"}
	if !reflect.DeepEqual(got, want) || status != "read" || len(limitations) != 0 {
		t.Fatalf("tracked environment = %#v, status=%q limitations=%#v; want %#v, read, none", got, status, limitations, want)
	}
}

func TestCanonicalPCIIDNormalizesNVIDIABusID(t *testing.T) {
	got := canonicalPCIID("00000000:01:00.0")
	if got != "0000:01:00.0" {
		t.Fatalf("canonical PCI ID = %q, want 0000:01:00.0", got)
	}
}

func TestCPUPreferenceIsNeverVerifiedByAbsenceOfGPUEvidence(t *testing.T) {
	got := AssessExecutionTarget("cpu", ExecutionObservation{Status: "no-device-activity"})
	if got.Verified || got.Status != "unverified" {
		t.Fatalf("CPU assessment = %#v, want unverified", got)
	}
}

func TestVisibilityOverridesAndEngineCountersAloneCannotVerifyTarget(t *testing.T) {
	observation := ExecutionObservation{
		Status:               "observed",
		EnvironmentOverrides: map[string]string{"GGML_VK_VISIBLE_DEVICES": "1", "OLLAMA_IGPU_ENABLE": "1"},
		Devices:              []DeviceActivity{{DeviceID: "0000:17:00.0", Role: "igpu", Source: "drm-fdinfo", Engines: []string{"gfx"}}},
	}
	got := AssessExecutionTarget("igpu", observation)
	if got.Verified || got.Status != "unverified" {
		t.Fatalf("visibility/engine-only assessment = %#v, want unverified", got)
	}
	observation.Devices[0].MemoryBytes = 1024
	got = AssessExecutionTarget("igpu", observation)
	if !got.Verified || got.Status != "verified" {
		t.Fatalf("device-specific allocation assessment = %#v, want verified", got)
	}
}


func TestObserveBackendExecutionSkipsVendorRuntimeCommandsWhenRequested(t *testing.T) {
	root := t.TempDir()
	probeLog := filepath.Join(root, "probes.log")
	for _, name := range []string{"vulkaninfo", "nvidia-smi"} {
		script := "#!/bin/sh\\nprintf '%s\\\\n' \\"" + name + "\\" >> \\"$ROMY_HARDWARE_PROBE_TEST_LOG\\"\\n"
		if err := os.WriteFile(filepath.Join(root, name), []byte(script), 0o755); err != nil {
			t.Fatalf("write fake %s: %v", name, err)
		}
	}
	t.Setenv("PATH", root)
	t.Setenv("ROMY_HARDWARE_PROBE_TEST_LOG", probeLog)
	t.Setenv("ROMY_SKIP_HARDWARE_RUNTIME_PROBES", "1")

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("could not create loopback test listener: %v", err)
	}
	defer listener.Close()

	observation := ObserveBackendExecution(context.Background(), "http://"+listener.Addr().String())
	if len(observation.ServerPIDs) == 0 {
		t.Fatalf("expected the current test process to be discovered as the local listener; observation=%+v", observation)
	}
	if !strings.Contains(strings.Join(observation.Limitations, "\\n"), "Vulkan device classification and NVIDIA process telemetry were skipped") {
		t.Fatalf("expected explicit skipped-probe limitation, got: %#v", observation.Limitations)
	}
	if _, err := os.Stat(probeLog); !os.IsNotExist(err) {
		t.Fatalf("a vendor runtime command was executed despite the skip setting; probe log stat error=%v", err)
	}
}
