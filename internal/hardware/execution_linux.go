//go:build linux

package hardware

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

var trackedOverrides = []string{
	"OLLAMA_IGPU_ENABLE",
	"GGML_VK_VISIBLE_DEVICES",
	"CUDA_VISIBLE_DEVICES",
	"ROCR_VISIBLE_DEVICES",
}

// ObserveBackendExecution correlates a local Ollama listener and its child
// processes with device-level allocation telemetry. It does not treat
// provider-reported aggregate VRAM or visibility environment variables as
// physical-device proof.
func ObserveBackendExecution(ctx context.Context, endpoint string) ExecutionObservation {
	out := ExecutionObservation{
		Status: "unavailable", EnvironmentInspection: "unavailable", Devices: []DeviceActivity{}, Telemetry: []string{},
		Limitations: []string{}, RuntimeIdentity: RuntimeIdentity{CoreUID: uint32(os.Geteuid()), Status: "unknown"},
	}
	if hardwareRuntimeProbesDisabled() {
		out.Status = "not-checked"
		out.Detail = "Live GPU runtime probes were skipped by ROMY_SKIP_HARDWARE_RUNTIME_PROBES"
		out.Limitations = append(out.Limitations, "Process-to-device correlation was skipped for this sandboxed build/test run")
		return out
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Hostname() == "" {
		out.Detail = "Backend endpoint is not a valid URL"
		return out
	}
	host := parsed.Hostname()
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		out.Detail = "Backend endpoint is not localhost; process-to-device correlation is only performed for local endpoints"
		out.Status = "not-local"
		return out
	}
	portText := parsed.Port()
	if portText == "" {
		switch strings.ToLower(parsed.Scheme) {
		case "http":
			portText = "80"
		case "https":
			portText = "443"
		}
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		out.Detail = "Backend endpoint does not contain a valid TCP port"
		return out
	}
	pids, listenerUIDs, permissionDenied, err := listenerPIDsDetailed("/proc", uint16(port))
	out.RuntimeIdentity = identifyRuntimeIdentity(uint32(os.Geteuid()), listenerUIDs)
	if err != nil || len(pids) == 0 {
		out.Detail = listenerDiscoveryDetail(out.RuntimeIdentity, permissionDenied, err)
		switch out.RuntimeIdentity.Status {
		case "different-user", "mixed-users":
			out.Limitations = append(out.Limitations,
				"Romy does not require one operating-system account per provider: use the same login account in single-user mode, or one shared Romy service account in system mode")
		case "same-user":
			out.Limitations = append(out.Limitations,
				"The Core and listener already share an account; inspect procfs visibility or descriptor-access restrictions rather than creating another provider account")
		default:
			if permissionDenied {
				out.Limitations = append(out.Limitations, "Procfs denied access to process descriptors; no additional provider account is required to address this message")
			}
		}
		return out
	}
	if permissionDenied {
		out.Limitations = append(out.Limitations, "Some unrelated /proc process descriptors were not readable; process discovery may be incomplete")
	}
	out.ServerPIDs = append([]int(nil), pids...)
	processIDs, scanErrors := processDescendants("/proc", pids)
	out.ProcessIDs = processIDs
	if len(scanErrors) > 0 {
		out.Limitations = append(out.Limitations, scanErrors...)
	}
	var environmentLimitations []string
	out.EnvironmentOverrides, out.EnvironmentInspection, environmentLimitations = readTrackedEnvironment("/proc", processIDs)
	out.Limitations = append(out.Limitations, environmentLimitations...)
	if len(out.EnvironmentOverrides) > 0 {
		out.Limitations = append(out.Limitations, "Ollama environment overrides are reported as visibility hints only; they do not prove which physical device executed a model")
	}

	devices := pciDisplayDevices()
	vulkanCheck, vulkanDevices := inspectVulkan(ctx)
	if vulkanCheck.Status == "available" {
		out.Telemetry = append(out.Telemetry, "vulkaninfo physical-device type")
		classifyVulkanDevices(devices, vulkanDevices)
	} else {
		out.Limitations = append(out.Limitations, "Vulkan physical-device roles could not be classified: "+vulkanCheck.Detail)
	}

	drmActivities, drmScanned, drmDenied := scanDRMFDInfo("/proc", processIDs, devices)
	out.Devices = append(out.Devices, drmActivities...)
	if drmScanned {
		out.Telemetry = append(out.Telemetry, "Linux DRM per-process fdinfo")
	}
	if drmDenied {
		out.Limitations = append(out.Limitations, "Some provider process fdinfo entries were not readable; DRM telemetry may be incomplete")
	}

	nvidiaActivities, nvidiaAvailable, nvidiaErr := scanNVIDIAProcesses(ctx, processIDs, devices)
	out.Devices = append(out.Devices, nvidiaActivities...)
	if nvidiaAvailable {
		out.Telemetry = append(out.Telemetry, "NVIDIA per-process compute telemetry")
	} else if nvidiaErr != "" {
		out.Limitations = append(out.Limitations, "NVIDIA process telemetry unavailable: "+nvidiaErr)
	}

	out.Devices = deduplicateActivities(out.Devices)
	if len(out.Devices) > 0 {
		out.Status = "observed"
		out.Detail = "GPU allocation or engine activity was attributed to a process belonging to the local backend"
	} else {
		out.Status = "no-device-activity"
		out.Detail = "The local backend process was found, but no device-specific GPU activity was attributed to it"
		out.Limitations = append(out.Limitations, "No device activity is not proof of CPU-only execution; driver telemetry may be unavailable or the model may be idle")
	}
	return out
}

func listenerPIDs(procRoot string, port uint16) ([]int, error) {
	pids, _, _, err := listenerPIDsDetailed(procRoot, port)
	return pids, err
}

func listenerPIDsDetailed(procRoot string, port uint16) ([]int, []uint32, bool, error) {
	inodes := make(map[string]uint32)
	for _, table := range []string{"net/tcp", "net/tcp6"} {
		file, err := os.Open(filepath.Join(procRoot, table))
		if err != nil {
			continue
		}
		s := bufio.NewScanner(file)
		for s.Scan() {
			fields := strings.Fields(s.Text())
			if len(fields) < 10 || fields[0] == "sl" || fields[3] != "0A" {
				continue
			}
			_, portText, ok := strings.Cut(fields[1], ":")
			if !ok {
				continue
			}
			value, parseErr := strconv.ParseUint(portText, 16, 16)
			uid, uidErr := strconv.ParseUint(fields[7], 10, 32)
			if parseErr == nil && uidErr == nil && uint16(value) == port {
				inodes[fields[9]] = uint32(uid)
			}
		}
		_ = file.Close()
	}
	if len(inodes) == 0 {
		return nil, nil, false, nil
	}
	uidSet := make(map[uint32]bool)
	for _, uid := range inodes {
		uidSet[uid] = true
	}
	listenerUIDs := make([]uint32, 0, len(uidSet))
	for uid := range uidSet {
		listenerUIDs = append(listenerUIDs, uid)
	}
	sort.Slice(listenerUIDs, func(i, j int) bool { return listenerUIDs[i] < listenerUIDs[j] })
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, listenerUIDs, os.IsPermission(err), err
	}
	found := make(map[int]bool)
	permissionDenied := false
	for _, entry := range entries {
		pid, parseErr := strconv.Atoi(entry.Name())
		if parseErr != nil || !entry.IsDir() {
			continue
		}
		fds, readErr := os.ReadDir(filepath.Join(procRoot, entry.Name(), "fd"))
		if readErr != nil {
			if os.IsPermission(readErr) {
				permissionDenied = true
			}
			continue
		}
		for _, fd := range fds {
			target, linkErr := os.Readlink(filepath.Join(procRoot, entry.Name(), "fd", fd.Name()))
			if linkErr != nil {
				if os.IsPermission(linkErr) {
					permissionDenied = true
				}
				continue
			}
			if !strings.HasPrefix(target, "socket:[") {
				continue
			}
			inode := strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")
			if _, ok := inodes[inode]; ok {
				found[pid] = true
				break
			}
		}
	}
	out := make([]int, 0, len(found))
	for pid := range found {
		out = append(out, pid)
	}
	sort.Ints(out)
	if len(out) == 0 && permissionDenied {
		return nil, listenerUIDs, true, fmt.Errorf("permission denied while inspecting process file descriptors")
	}
	return out, listenerUIDs, permissionDenied, nil
}

func identifyRuntimeIdentity(coreUID uint32, listenerUIDs []uint32) RuntimeIdentity {
	identity := RuntimeIdentity{CoreUID: coreUID, ListenerUIDs: append([]uint32(nil), listenerUIDs...), Status: "unknown"}
	if len(listenerUIDs) == 0 {
		return identity
	}
	same, different := false, false
	for _, uid := range listenerUIDs {
		if uid == coreUID {
			same = true
		} else {
			different = true
		}
	}
	switch {
	case same && different:
		identity.Status = "mixed-users"
	case different:
		identity.Status = "different-user"
	default:
		identity.Status = "same-user"
	}
	return identity
}

func listenerDiscoveryDetail(identity RuntimeIdentity, permissionDenied bool, discoveryErr error) string {
	if identity.Status == "different-user" || identity.Status == "mixed-users" {
		return fmt.Sprintf("The backend listener socket belongs to Linux UID(s) %s, while Romy Core runs as UID %d; process descriptor access is not available across this identity boundary", formatUIDs(identity.ListenerUIDs), identity.CoreUID)
	}
	if identity.Status == "same-user" {
		return fmt.Sprintf("The backend listener socket belongs to the same Linux UID as Romy Core (%d), but its process ID could not be resolved; procfs visibility or socket descriptor inspection may be restricted", identity.CoreUID)
	}
	if permissionDenied || os.IsPermission(discoveryErr) {
		return "Permission was denied while resolving the backend listener process through procfs"
	}
	if discoveryErr != nil {
		return "Could not inspect procfs to resolve the backend listener process: " + discoveryErr.Error()
	}
	return "Could not identify the process listening on the configured backend port; the listener may be outside this process namespace"
}

func formatUIDs(uids []uint32) string {
	values := make([]string, 0, len(uids))
	for _, uid := range uids {
		values = append(values, strconv.FormatUint(uint64(uid), 10))
	}
	return strings.Join(values, ", ")
}

func processDescendants(procRoot string, roots []int) ([]int, []string) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return append([]int(nil), roots...), []string{"Could not enumerate procfs to identify provider runner processes"}
	}
	parents := make(map[int]int)
	var limitations []string
	unreadableStats := 0
	for _, entry := range entries {
		pid, parseErr := strconv.Atoi(entry.Name())
		if parseErr != nil || !entry.IsDir() {
			continue
		}
		ppid, statErr := processParentPID(filepath.Join(procRoot, entry.Name(), "stat"))
		if statErr == nil {
			parents[pid] = ppid
		} else if os.IsPermission(statErr) {
			unreadableStats++
		}
	}
	known := make(map[int]bool)
	for _, root := range roots {
		known[root] = true
	}
	changed := true
	for changed {
		changed = false
		for pid, ppid := range parents {
			if !known[pid] && known[ppid] {
				known[pid] = true
				changed = true
			}
		}
	}
	out := make([]int, 0, len(known))
	for pid := range known {
		out = append(out, pid)
	}
	sort.Ints(out)
	if len(out) == len(roots) {
		limitations = append(limitations, "No child runner process was visible beneath the backend listener")
	}
	if unreadableStats > 0 {
		limitations = append(limitations, fmt.Sprintf("Process ancestry may be incomplete; %d /proc stat entries were not readable", unreadableStats))
	}
	return out, limitations
}

func processParentPID(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	text := string(data)
	end := strings.LastIndex(text, ")")
	if end < 0 || end+1 >= len(text) {
		return 0, fmt.Errorf("malformed proc stat")
	}
	fields := strings.Fields(text[end+1:])
	if len(fields) < 2 {
		return 0, fmt.Errorf("malformed proc stat fields")
	}
	return strconv.Atoi(fields[1]) // state is field 3; ppid is field 4
}

func readTrackedEnvironment(procRoot string, pids []int) (map[string]string, string, []string) {
	allowed := make(map[string]bool, len(trackedOverrides))
	for _, key := range trackedOverrides {
		allowed[key] = true
	}
	out := make(map[string]string)
	readable, denied := 0, 0
	for _, pid := range pids {
		data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "environ"))
		if err != nil {
			if os.IsPermission(err) {
				denied++
			}
			continue
		}
		readable++
		for _, entry := range strings.Split(string(data), "\x00") {
			key, value, ok := strings.Cut(entry, "=")
			if ok && allowed[key] && value != "" {
				out[key] = value
			}
		}
	}
	if readable == 0 {
		return out, "unavailable", []string{"Ollama process environment could not be read; configured device-visibility overrides may not be visible to Romy"}
	}
	if denied > 0 {
		return out, "partial", []string{fmt.Sprintf("Environment inspection was permission-limited for %d provider process(es)", denied)}
	}
	return out, "read", nil
}

func scanDRMFDInfo(procRoot string, pids []int, devices []Device) ([]DeviceActivity, bool, bool) {
	byID := make(map[string]Device, len(devices))
	for _, device := range devices {
		byID[strings.ToLower(device.ID)] = device
	}
	var out []DeviceActivity
	scanned, denied := false, false
	for _, pid := range pids {
		fdDir := filepath.Join(procRoot, strconv.Itoa(pid), "fdinfo")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			if os.IsPermission(err) {
				denied = true
			}
			continue
		}
		for _, fd := range fds {
			data, err := os.ReadFile(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				if os.IsPermission(err) {
					denied = true
				}
				continue
			}
			fields := parseDRMFDInfo(string(data))
			pciID := strings.ToLower(fields["drm-pdev"])
			if pciID == "" {
				continue
			}
			scanned = true
			device, ok := byID[pciID]
			if !ok {
				continue
			}
			memory := parseMemoryKiB(fields["drm-memory-vram"]) + parseMemoryKiB(fields["drm-memory-gtt"]) + parseMemoryKiB(fields["drm-memory-system"]) + parseMemoryKiB(fields["drm-memory-shared"])
			var engines []string
			for key, value := range fields {
				if strings.HasPrefix(key, "drm-engine-") && metricNonZero(value) {
					engines = append(engines, strings.TrimPrefix(key, "drm-engine-"))
				}
			}
			if memory == 0 && len(engines) == 0 {
				continue
			}
			sort.Strings(engines)
			out = append(out, DeviceActivity{
				DeviceID: device.ID, Vendor: device.Vendor, Driver: firstNonEmpty(fields["drm-driver"], device.Driver),
				Name: device.RuntimeName, Role: device.Role, RoleSource: device.RoleSource, ProcessID: pid, Source: "drm-fdinfo", MemoryBytes: memory, Engines: engines,
			})
		}
	}
	return out, scanned, denied
}

func parseDRMFDInfo(content string) map[string]string {
	out := make(map[string]string)
	s := bufio.NewScanner(strings.NewReader(content))
	for s.Scan() {
		key, value, ok := strings.Cut(strings.TrimSpace(s.Text()), ":")
		if ok {
			out[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return out
}

func parseMemoryKiB(value string) uint64 {
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return 0
	}
	n, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return 0
	}
	if len(fields) > 1 && strings.EqualFold(fields[1], "KiB") {
		return n * 1024
	}
	if len(fields) > 1 && strings.EqualFold(fields[1], "MiB") {
		return n * 1024 * 1024
	}
	return n // Linux DRM fdinfo defaults to bytes when no unit is printed
}

func metricNonZero(value string) bool {
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return false
	}
	n, err := strconv.ParseUint(fields[0], 10, 64)
	return err == nil && n > 0
}

func scanNVIDIAProcesses(ctx context.Context, pids []int, devices []Device) ([]DeviceActivity, bool, string) {
	path, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return nil, false, "nvidia-smi was not found in PATH"
	}
	gpuCtx, cancelGPU := context.WithTimeout(ctx, 2500*time.Millisecond)
	gpuOutput, err := exec.CommandContext(gpuCtx, path, "--query-gpu=uuid,pci.bus_id,name", "--format=csv,noheader,nounits").CombinedOutput()
	cancelGPU()
	if err != nil {
		return nil, false, strings.TrimSpace(string(gpuOutput))
	}
	byUUID := make(map[string]struct {
		device Device
		name   string
	})
	for _, line := range strings.Split(string(gpuOutput), "\n") {
		fields := splitCSVLine(line)
		if len(fields) < 3 {
			continue
		}
		pciID := canonicalPCIID(fields[1])
		for _, device := range devices {
			if strings.EqualFold(device.ID, pciID) {
				byUUID[fields[0]] = struct {
					device Device
					name   string
				}{device: device, name: fields[2]}
			}
		}
	}
	appsCtx, cancelApps := context.WithTimeout(ctx, 2500*time.Millisecond)
	appsOutput, err := exec.CommandContext(appsCtx, path, "--query-compute-apps=pid,gpu_uuid,used_memory", "--format=csv,noheader,nounits").CombinedOutput()
	cancelApps()
	if err != nil {
		return nil, false, strings.TrimSpace(string(appsOutput))
	}
	allowedPIDs := make(map[int]bool, len(pids))
	for _, pid := range pids {
		allowedPIDs[pid] = true
	}
	var out []DeviceActivity
	for _, line := range strings.Split(string(appsOutput), "\n") {
		fields := splitCSVLine(line)
		if len(fields) < 3 {
			continue
		}
		pid, parseErr := strconv.Atoi(fields[0])
		if parseErr != nil || !allowedPIDs[pid] {
			continue
		}
		gpu, ok := byUUID[fields[1]]
		if !ok {
			continue
		}
		memory := parseMemoryKiB(fields[2])
		out = append(out, DeviceActivity{
			DeviceID: gpu.device.ID, Vendor: gpu.device.Vendor, Driver: gpu.device.Driver,
			Name: gpu.name, Role: gpu.device.Role, RoleSource: gpu.device.RoleSource, ProcessID: pid, Source: "nvidia-smi", MemoryBytes: memory,
		})
	}
	return out, true, ""
}

func splitCSVLine(line string) []string {
	if strings.TrimSpace(line) == "" || strings.Contains(line, "No running processes found") {
		return nil
	}
	parts := strings.Split(line, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func canonicalPCIID(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	parts := strings.Split(value, ":")
	if len(parts) != 3 {
		return value
	}
	domain := parts[0]
	if len(domain) > 4 {
		domain = domain[len(domain)-4:]
	} else if len(domain) < 4 {
		domain = strings.Repeat("0", 4-len(domain)) + domain
	}
	return fmt.Sprintf("%s:%s:%s", domain, parts[1], parts[2])
}

func deduplicateActivities(in []DeviceActivity) []DeviceActivity {
	seen := make(map[string]bool)
	out := make([]DeviceActivity, 0, len(in))
	for _, item := range in {
		key := fmt.Sprintf("%s/%d/%s", item.DeviceID, item.ProcessID, item.Source)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DeviceID == out[j].DeviceID {
			if out[i].ProcessID == out[j].ProcessID {
				return out[i].Source < out[j].Source
			}
			return out[i].ProcessID < out[j].ProcessID
		}
		return out[i].DeviceID < out[j].DeviceID
	})
	return out
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
