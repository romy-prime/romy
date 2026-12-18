package hardware

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

type CPU struct {
	Architecture string `json:"architecture"`
	Model        string `json:"model,omitempty"`
	LogicalCPUs  int    `json:"logical_cpus"`
}

type Memory struct {
	TotalBytes     uint64 `json:"total_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
}

type Device struct {
	ID             string   `json:"id"`
	VendorID       string   `json:"vendor_id,omitempty"`
	DeviceID       string   `json:"device_id,omitempty"`
	Vendor         string   `json:"vendor,omitempty"`
	Driver         string   `json:"driver,omitempty"`
	BootVGA        *bool    `json:"boot_vga,omitempty"`
	Role           string   `json:"role"` // intentionally unclassified unless evidence is strong
	RoleSource     string   `json:"role_source,omitempty"`
	RuntimeName    string   `json:"runtime_name,omitempty"`
	RenderNodes    []string `json:"render_nodes,omitempty"`
	VRAMTotalBytes uint64   `json:"vram_total_bytes,omitempty"`
	VRAMFreeBytes  uint64   `json:"vram_free_bytes,omitempty"`
	VRAMSource     string   `json:"vram_source,omitempty"`
}

type RuntimeCheck struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // available, unavailable, error, not_checked
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

type Report struct {
	ScannedAt   time.Time      `json:"scanned_at"`
	OS          string         `json:"os"`
	CPU         CPU            `json:"cpu"`
	Memory      Memory         `json:"memory"`
	GPUs        []Device       `json:"gpus"`
	Runtimes    []RuntimeCheck `json:"runtimes"`
	Limitations []string       `json:"limitations"`
}

func Discover(ctx context.Context) Report {
	r := Report{ScannedAt: time.Now().UTC(), OS: runtime.GOOS, CPU: CPU{Architecture: runtime.GOARCH, LogicalCPUs: runtime.NumCPU()}, GPUs: []Device{}, Runtimes: []RuntimeCheck{}, Limitations: []string{}}
	r.CPU.Model = cpuModel()
	r.Memory = memoryInfo()
	r.GPUs = pciDisplayDevices()
	nodesByPCI, renderNodeCount, unmappedRenderNodes := renderNodesByPCI("/sys/class/drm", "/dev/dri")
	for i := range r.GPUs {
		r.GPUs[i].RenderNodes = append([]string(nil), nodesByPCI[r.GPUs[i].ID]...)
	}
	if renderNodeCount > 0 && len(r.GPUs) == 0 {
		r.Limitations = append(r.Limitations, "DRM render nodes exist, but no PCI display controller could be confidently enumerated")
	} else if unmappedRenderNodes > 0 {
		r.Limitations = append(r.Limitations, fmt.Sprintf("%d DRM render node(s) could not be mapped to a PCI device through sysfs", unmappedRenderNodes))
	}
	// PCI/DRM sysfs inventory is passive. Vendor runtime utilities are not
	// launched during package tests or other explicitly sandboxed runs.
	enrichGPUVRAM(ctx, r.GPUs)
	if hardwareRuntimeProbesDisabled() {
		r.Runtimes = append(r.Runtimes,
			runtimeProbeSkipped("NVIDIA management/driver interface"),
			runtimeProbeSkipped("AMD ROCm compute runtime"),
			runtimeProbeSkipped("Vulkan loader and ICD"),
			runtimeProbeSkipped("OpenCL platform enumeration"),
		)
		r.Limitations = append(r.Limitations, "Live GPU runtime probes were skipped by ROMY_SKIP_HARDWARE_RUNTIME_PROBES; PCI and DRM inventory from sysfs is still available")
	} else {
		vulkanCheck, vulkanDevices := inspectVulkan(ctx)
		classifyVulkanDevices(r.GPUs, vulkanDevices)
		r.Runtimes = append(r.Runtimes,
			checkCommand(ctx, "NVIDIA management/driver interface", "nvidia-smi", "-L"),
			checkCommand(ctx, "AMD ROCm compute runtime", "rocminfo"),
			vulkanCheck,
			checkCommand(ctx, "OpenCL platform enumeration", "clinfo", "-l"),
		)
	}
	if len(r.GPUs) == 0 {
		r.Limitations = append(r.Limitations, "No PCI display-class devices were enumerated from sysfs; CPU execution remains available")
	}
	r.Limitations = append(r.Limitations,
		"Device presence, driver binding and compute-runtime visibility are reported separately. The hardware inventory alone does not prove that a provider model is executing on a device; local Ollama probes may add process-to-device evidence.",
		"GPU role (integrated versus discrete) is classified only when Vulkan physical-device type can be mapped to one unambiguous PCI vendor/device identity; otherwise it remains unclassified.",
	)
	return r
}

// hardwareRuntimeProbesDisabled prevents test/build-time discovery from
// launching vendor utilities that may open accelerator device nodes.
// Normal installed runtime discovery remains enabled by default.
func hardwareRuntimeProbesDisabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ROMY_SKIP_HARDWARE_RUNTIME_PROBES"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func runtimeProbeSkipped(name string) RuntimeCheck {
	return RuntimeCheck{
		Name:   name,
		Status: "not_checked",
		Detail: "Skipped by ROMY_SKIP_HARDWARE_RUNTIME_PROBES",
	}
}

func cpuModel() string {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := s.Text()
		if strings.HasPrefix(line, "model name") || strings.HasPrefix(line, "Hardware") {
			if i := strings.Index(line, ":"); i >= 0 {
				return strings.TrimSpace(line[i+1:])
			}
		}
	}
	return ""
}

func memoryInfo() Memory {
	var m Memory
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return m
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		parts := strings.Fields(s.Text())
		if len(parts) < 2 {
			continue
		}
		v, err := strconv.ParseUint(parts[1], 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSuffix(parts[0], ":") {
		case "MemTotal":
			m.TotalBytes = v * 1024
		case "MemAvailable":
			m.AvailableBytes = v * 1024
		}
	}
	return m
}

func pciDisplayDevices() []Device {
	paths, _ := filepath.Glob("/sys/bus/pci/devices/*")
	out := make([]Device, 0)
	for _, p := range paths {
		classBytes, err := os.ReadFile(filepath.Join(p, "class"))
		if err != nil {
			continue
		}
		class := strings.TrimSpace(string(classBytes))
		if !strings.HasPrefix(strings.ToLower(class), "0x03") {
			continue
		}
		id := filepath.Base(p)
		vendor := readTrim(filepath.Join(p, "vendor"))
		device := readTrim(filepath.Join(p, "device"))
		driver := ""
		if target, err := os.Readlink(filepath.Join(p, "driver")); err == nil {
			driver = filepath.Base(target)
		}
		var boot *bool
		if raw, err := os.ReadFile(filepath.Join(p, "boot_vga")); err == nil {
			v := strings.TrimSpace(string(raw)) == "1"
			boot = &v
		}
		out = append(out, Device{ID: id, VendorID: vendor, DeviceID: device, Vendor: vendorName(vendor), Driver: driver, BootVGA: boot, Role: "unclassified"})
	}
	return out
}

// renderNodesByPCI maps each DRM render node to its owning PCI device using
// the device symlink exposed by sysfs. It deliberately does not assign every
// render node to every detected GPU: that would make device-to-backend
// diagnostics ambiguous on multi-GPU systems.
func renderNodesByPCI(drmClassDir, drmDeviceDir string) (map[string][]string, int, int) {
	nodes, _ := filepath.Glob(filepath.Join(drmClassDir, "renderD*"))
	byPCI := make(map[string][]string)
	unmapped := 0
	for _, nodePath := range nodes {
		devicePath, err := filepath.EvalSymlinks(filepath.Join(nodePath, "device"))
		if err != nil {
			unmapped++
			continue
		}
		pciID := filepath.Base(devicePath)
		if pciID == "." || pciID == string(filepath.Separator) || pciID == "" {
			unmapped++
			continue
		}
		byPCI[pciID] = append(byPCI[pciID], filepath.Join(drmDeviceDir, filepath.Base(nodePath)))
	}
	for pciID := range byPCI {
		sort.Strings(byPCI[pciID])
	}
	return byPCI, len(nodes), unmapped
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func vendorName(id string) string {
	switch strings.ToLower(id) {
	case "0x10de":
		return "NVIDIA"
	case "0x1002":
		return "AMD"
	case "0x8086":
		return "Intel"
	case "0x1022":
		return "AMD"
	default:
		return "Unknown"
	}
}

func checkCommand(parent context.Context, label, command string, args ...string) RuntimeCheck {
	path, err := exec.LookPath(command)
	if err != nil {
		return RuntimeCheck{Name: label, Status: "unavailable", Detail: command + " was not found in PATH"}
	}
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	output, runErr := cmd.CombinedOutput()
	detail := strings.TrimSpace(string(output))
	if len(detail) > 600 {
		detail = detail[:600] + "…"
	}
	if runErr != nil {
		status := "error"
		if ctx.Err() == context.DeadlineExceeded {
			status = "unavailable"
			detail = "Timed out while checking runtime"
		}
		return RuntimeCheck{Name: label, Status: status, Detail: fmt.Sprintf("%v: %s", runErr, detail)}
	}
	if detail == "" {
		detail = "Command completed successfully"
	}
	return RuntimeCheck{Name: label, Status: "available", Version: path, Detail: detail}
}
