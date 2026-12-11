package advisor

import (
	"fmt"
	"strings"

	"romy/internal/hardware"
)

const (
	giB = 1024 * 1024 * 1024
	miB = 1024 * 1024
)

// DetectedComputePipe describes one hardware compute tier detected on this host
// (discrete GPU, integrated GPU, or CPU) and the memory budget safely usable
// for local AI models + KV-cache context windows.
type DetectedComputePipe struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	ComputeClass    string `json:"compute_class"` // cuda, rocm, vulkan, gpu, igpu, cpu
	DeviceName      string `json:"device_name"`
	VRAMTotalBytes  uint64 `json:"vram_total_bytes,omitempty"`
	VRAMFreeBytes   uint64 `json:"vram_free_bytes,omitempty"`
	UsableMemBytes  uint64 `json:"usable_memory_bytes"`
	MemoryBasis     string `json:"memory_basis"` // dedicated_vram, shared_system_ram, system_ram
	RecommendedPort int    `json:"recommended_port"`
	DefaultProvider string `json:"default_provider"`
	Primary         bool   `json:"primary"`
	Summary         string `json:"summary"`
}

// HardwareProfile summarizes the host's detected compute pipes without assuming
// any specific machine. CPU-only systems are treated as first-class setups.
type HardwareProfile struct {
	CPUModel          string                `json:"cpu_model"`
	LogicalCPUs       int                   `json:"logical_cpus"`
	SystemRAMBytes    uint64                `json:"system_ram_bytes"`
	AvailableRAMBytes uint64                `json:"available_ram_bytes"`
	HasDiscreteGPU    bool                  `json:"has_discrete_gpu"`
	HasIntegratedGPU  bool                  `json:"has_integrated_gpu"`
	CPUOnly           bool                  `json:"cpu_only"`
	TierLabel         string                `json:"tier_label"`
	Summary           string                `json:"summary"`
	DetectedPipes     []DetectedComputePipe `json:"detected_pipes"`
}

// BuildHardwareProfile turns a live hardware.Report into actionable compute
// pipe profiles for any user's system (CPU-only, iGPU, discrete GPU, or hybrid).
func BuildHardwareProfile(report hardware.Report) HardwareProfile {
	prof := HardwareProfile{
		CPUModel:          strings.TrimSpace(report.CPU.Model),
		LogicalCPUs:       report.CPU.LogicalCPUs,
		SystemRAMBytes:    report.Memory.TotalBytes,
		AvailableRAMBytes: report.Memory.AvailableBytes,
		DetectedPipes:     make([]DetectedComputePipe, 0, 4),
	}
	if prof.CPUModel == "" {
		prof.CPUModel = fmt.Sprintf("%s CPU (%d threads)", report.CPU.Architecture, report.CPU.LogicalCPUs)
	}

	nvidiaReady := runtimeAvailable(report, "nvidia")
	vulkanReady := runtimeAvailable(report, "vulkan")
	rocmReady := runtimeAvailable(report, "rocm")

	nextPort := 11434
	for idx, gpu := range report.GPUs {
		vendorLower := strings.ToLower(gpu.Vendor)
		isDiscrete := gpu.Role == "gpu" || (gpu.Role == "unclassified" && vendorLower == "nvidia")
		isIntegrated := gpu.Role == "igpu"

		if isDiscrete {
			prof.HasDiscreteGPU = true
			computeClass := "gpu"
			if vendorLower == "nvidia" && nvidiaReady {
				computeClass = "cuda"
			} else if vendorLower == "amd" && vulkanReady {
				computeClass = "vulkan"
			} else if vendorLower == "amd" && rocmReady {
				computeClass = "rocm"
			} else if vulkanReady {
				computeClass = "vulkan"
			}

			usable := gpu.VRAMTotalBytes
			basis := "dedicated_vram"
			if usable > 512*miB {
				// Reserve ~512 MiB for desktop compositor / runtime overhead.
				usable -= 512 * miB
			} else if usable == 0 {
				// Conservative fallback if VRAM could not be read from driver/sysfs.
				usable = 4 * giB
				basis = "estimated_vram"
			}
			devName := gpu.RuntimeName
			if devName == "" {
				devName = strings.TrimSpace(gpu.Vendor + " Discrete GPU")
			}
			prof.DetectedPipes = append(prof.DetectedPipes, DetectedComputePipe{
				ID:              fmt.Sprintf("pipe-%s-%d", computeClass, idx),
				Label:           fmt.Sprintf("%s (%s)", devName, strings.ToUpper(computeClass)),
				ComputeClass:    computeClass,
				DeviceName:      devName,
				VRAMTotalBytes:  gpu.VRAMTotalBytes,
				VRAMFreeBytes:   gpu.VRAMFreeBytes,
				UsableMemBytes:  usable,
				MemoryBasis:     basis,
				RecommendedPort: nextPort,
				DefaultProvider: "ollama",
				Primary:         len(prof.DetectedPipes) == 0,
				Summary:         fmt.Sprintf("Dedicated %s GPU (~%s usable VRAM)", strings.ToUpper(computeClass), formatGiB(usable)),
			})
			nextPort++
			continue
		}

		if isIntegrated || (vendorLower == "amd" && vulkanReady) || (vendorLower == "intel" && vulkanReady) {
			prof.HasIntegratedGPU = true
			computeClass := "igpu"
			if vulkanReady {
				computeClass = "vulkan"
			}
			// Integrated GPU shares system memory; budget up to 45% of total RAM safely.
			usable := gpu.VRAMTotalBytes
			basis := "shared_system_ram"
			sharedBudget := uint64(float64(report.Memory.TotalBytes) * 0.45)
			if sharedBudget > usable {
				usable = sharedBudget
			}
			if usable == 0 {
				usable = 2 * giB
			}
			devName := gpu.RuntimeName
			if devName == "" {
				devName = strings.TrimSpace(gpu.Vendor + " Integrated GPU")
			}
			prof.DetectedPipes = append(prof.DetectedPipes, DetectedComputePipe{
				ID:              fmt.Sprintf("pipe-igpu-%d", idx),
				Label:           fmt.Sprintf("%s (iGPU/%s)", devName, strings.ToUpper(computeClass)),
				ComputeClass:    computeClass,
				DeviceName:      devName,
				VRAMTotalBytes:  gpu.VRAMTotalBytes,
				VRAMFreeBytes:   gpu.VRAMFreeBytes,
				UsableMemBytes:  usable,
				MemoryBasis:     basis,
				RecommendedPort: nextPort,
				DefaultProvider: "ollama",
				Primary:         len(prof.DetectedPipes) == 0,
				Summary:         fmt.Sprintf("Integrated GPU using %s (~%s shared memory budget)", strings.ToUpper(computeClass), formatGiB(usable)),
			})
			nextPort++
		}
	}

	// Always include a CPU pipe so CPU-only machines work seamlessly and multi-GPU
	// hosts can offload lightweight or Coach workloads to CPU.
	cpuBudget := uint64(float64(report.Memory.TotalBytes) * 0.55)
	if report.Memory.TotalBytes > 0 && report.Memory.TotalBytes <= 8*giB {
		// On 8 GB machines leave extra headroom for OS + browser.
		cpuBudget = uint64(float64(report.Memory.TotalBytes) * 0.45)
	}
	if cpuBudget == 0 {
		cpuBudget = 2 * giB
	}
	prof.CPUOnly = !prof.HasDiscreteGPU && !prof.HasIntegratedGPU
	prof.DetectedPipes = append(prof.DetectedPipes, DetectedComputePipe{
		ID:              "pipe-cpu",
		Label:           fmt.Sprintf("%s (CPU)", prof.CPUModel),
		ComputeClass:    "cpu",
		DeviceName:      prof.CPUModel,
		UsableMemBytes:  cpuBudget,
		MemoryBasis:     "system_ram",
		RecommendedPort: nextPort,
		DefaultProvider: "ollama",
		Primary:         prof.CPUOnly,
		Summary:         fmt.Sprintf("CPU compute (%d threads, ~%s safe RAM budget)", prof.LogicalCPUs, formatGiB(cpuBudget)),
	})

	switch {
	case prof.HasDiscreteGPU && prof.HasIntegratedGPU:
		prof.TierLabel = "Multi-Tier (Discrete GPU + iGPU + CPU)"
		prof.Summary = fmt.Sprintf("Detected discrete GPU, integrated GPU, and %d-thread CPU (%s RAM). Romy can split heavy, medium, and Coach tasks across pipes.", prof.LogicalCPUs, formatGiB(prof.SystemRAMBytes))
	case prof.HasDiscreteGPU:
		prof.TierLabel = "Discrete GPU + CPU"
		prof.Summary = fmt.Sprintf("Detected discrete GPU and %d-thread CPU (%s RAM).", prof.LogicalCPUs, formatGiB(prof.SystemRAMBytes))
	case prof.HasIntegratedGPU:
		prof.TierLabel = "Integrated GPU + CPU"
		prof.Summary = fmt.Sprintf("Detected integrated GPU (shared memory) and %d-thread CPU (%s RAM).", prof.LogicalCPUs, formatGiB(prof.SystemRAMBytes))
	default:
		prof.TierLabel = "CPU-Only"
		prof.Summary = fmt.Sprintf("No supported GPU accelerator detected; configuring CPU-only pipe on %d threads (%s RAM) with lightweight, fast models.", prof.LogicalCPUs, formatGiB(prof.SystemRAMBytes))
	}

	return prof
}

// SafeContextWindow estimates the largest practical context window that fits
// within usableBytes after reserving weightBytes + KV-cache growth.
func SafeContextWindow(weightBytes, usableBytes uint64, maxSupported int) int {
	if maxSupported <= 0 {
		maxSupported = 32768
	}
	if usableBytes <= weightBytes {
		return 0
	}
	headroom := usableBytes - weightBytes
	// Rough conservative KV-cache + activation estimate (~48–160 MiB per 1k ctx depending on model size).
	bytesPer1kCtx := uint64(64 * miB)
	if weightBytes >= 4*giB {
		bytesPer1kCtx = 140 * miB
	} else if weightBytes >= 2*giB {
		bytesPer1kCtx = 96 * miB
	}
	candidates := []int{32768, 16384, 8192, 4096, 2048}
	for _, ctxLen := range candidates {
		if ctxLen > maxSupported {
			continue
		}
		needed := uint64(ctxLen/1024) * bytesPer1kCtx
		if headroom >= needed {
			return ctxLen
		}
	}
	return 2048
}

func runtimeAvailable(report hardware.Report, needle string) bool {
	needle = strings.ToLower(needle)
	for _, rt := range report.Runtimes {
		if strings.EqualFold(rt.Status, "available") && strings.Contains(strings.ToLower(rt.Name), needle) {
			return true
		}
	}
	return false
}

func formatGiB(bytes uint64) string {
	if bytes == 0 {
		return "0 GiB"
	}
	gb := float64(bytes) / float64(giB)
	if gb < 1.0 {
		return fmt.Sprintf("%d MiB", bytes/miB)
	}
	return fmt.Sprintf("%.1f GiB", gb)
}
