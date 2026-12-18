package hardware

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// enrichGPUVRAM populates read-only VRAM capacity and free memory from Linux
// sysfs DRM attributes (AMD) and nvidia-smi (NVIDIA) when available.
func enrichGPUVRAM(ctx context.Context, devices []Device) {
	if len(devices) == 0 {
		return
	}
	hasNvidia := false
	for i := range devices {
		dev := &devices[i]
		if strings.EqualFold(dev.Vendor, "NVIDIA") {
			hasNvidia = true
		}
		if dev.ID != "" {
			pciDir := filepath.Join("/sys/bus/pci/devices", dev.ID)
			if totalStr := readTrim(filepath.Join(pciDir, "mem_info_vram_total")); totalStr != "" {
				if total, err := strconv.ParseUint(totalStr, 10, 64); err == nil && total > 0 {
					dev.VRAMTotalBytes = total
					dev.VRAMSource = "sysfs-drm"
					if usedStr := readTrim(filepath.Join(pciDir, "mem_info_vram_used")); usedStr != "" {
						if used, uErr := strconv.ParseUint(usedStr, 10, 64); uErr == nil && used <= total {
							dev.VRAMFreeBytes = total - used
						}
					}
				}
			}
		}
	}
	if !hasNvidia || hardwareRuntimeProbesDisabled() {
		return
	}
	path, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return
	}
	queryCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(
		queryCtx,
		path,
		"--query-gpu=pci.bus_id,name,memory.total,memory.free",
		"--format=csv,noheader,nounits",
	).Output()
	if err != nil {
		return
	}
	type nvMem struct {
		name  string
		total uint64
		free  uint64
	}
	byPCI := map[string]nvMem{}
	var fallback []nvMem
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.Split(line, ",")
		if len(parts) < 4 {
			continue
		}
		busID := normalizePCIBusID(parts[0])
		name := strings.TrimSpace(parts[1])
		totalMiB, err1 := strconv.ParseUint(strings.TrimSpace(parts[2]), 10, 64)
		freeMiB, err2 := strconv.ParseUint(strings.TrimSpace(parts[3]), 10, 64)
		if err1 != nil || totalMiB == 0 {
			continue
		}
		entry := nvMem{name: name, total: totalMiB * 1024 * 1024}
		if err2 == nil {
			entry.free = freeMiB * 1024 * 1024
		}
		if busID != "" {
			byPCI[busID] = entry
		}
		fallback = append(fallback, entry)
	}
	for i := range devices {
		dev := &devices[i]
		if !strings.EqualFold(dev.Vendor, "NVIDIA") {
			continue
		}
		if entry, ok := byPCI[normalizePCIBusID(dev.ID)]; ok {
			dev.VRAMTotalBytes = entry.total
			dev.VRAMFreeBytes = entry.free
			dev.VRAMSource = "nvidia-smi"
			if dev.RuntimeName == "" && entry.name != "" {
				dev.RuntimeName = entry.name
			}
			continue
		}
		if len(fallback) == 1 && dev.VRAMTotalBytes == 0 {
			dev.VRAMTotalBytes = fallback[0].total
			dev.VRAMFreeBytes = fallback[0].free
			dev.VRAMSource = "nvidia-smi"
			if dev.RuntimeName == "" && fallback[0].name != "" {
				dev.RuntimeName = fallback[0].name
			}
		}
	}
}

func normalizePCIBusID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	// nvidia-smi outputs 8-hex domain like 00000000:01:00.0; sysfs uses 0000:01:00.0.
	if len(s) > 8 && strings.HasPrefix(s, "0000") && s[8] == ':' {
		return s[4:]
	}
	return s
}
