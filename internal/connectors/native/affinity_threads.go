package native

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

var (
	allowedPhysicalCoresOnce sync.Once
	cachedPhysicalCores      int
)

// AllowedPhysicalCores returns the number of distinct physical CPU cores
// available to this process inside its current Linux CPU affinity / systemd
// AllowedCPUs cgroup mask.
//
// Ollama's llama-server auto-detects host-wide physical cores instead of
// sched_getaffinity(), which causes 2x thread oversubscription (e.g. 16 threads
// fighting over 8 cores when pinned to CCD1 AllowedCPUs=8-15). Passing this
// value via Ollama's options.num_thread locks compute threads 1:1 to allowed
// physical cores with zero SMT or cross-core thrashing.
func AllowedPhysicalCores() int {
	allowedPhysicalCoresOnce.Do(func() {
		cachedPhysicalCores = detectAllowedPhysicalCores("/proc/self/status", "/sys/devices/system/cpu")
	})
	return cachedPhysicalCores
}

func detectAllowedPhysicalCores(procStatusPath, sysCPUPath string) int {
	raw, err := os.ReadFile(procStatusPath)
	if err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "Cpus_allowed_list:") {
				listStr := strings.TrimSpace(strings.TrimPrefix(line, "Cpus_allowed_list:"))
				cpus := parseCPUList(listStr)
				if len(cpus) > 0 {
					return countUniquePhysicalCores(cpus, sysCPUPath)
				}
			}
		}
	}
	if n := runtime.NumCPU(); n > 0 {
		return n
	}
	return 1
}

// parseCPUList parses Linux kernel cpulist syntax such as "8-15", "8-15,24-31",
// or "0,2,4-7" into individual logical CPU indices.
func parseCPUList(spec string) []int {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil
	}
	var out []int
	seen := make(map[int]struct{})
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if dash := strings.IndexByte(part, '-'); dash >= 0 {
			lo, err1 := strconv.Atoi(strings.TrimSpace(part[:dash]))
			hi, err2 := strconv.Atoi(strings.TrimSpace(part[dash+1:]))
			if err1 != nil || err2 != nil || lo < 0 || hi < lo || hi-lo > 4096 {
				continue
			}
			for id := lo; id <= hi; id++ {
				if _, ok := seen[id]; !ok {
					seen[id] = struct{}{}
					out = append(out, id)
				}
			}
		} else {
			id, err := strconv.Atoi(part)
			if err != nil || id < 0 {
				continue
			}
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				out = append(out, id)
			}
		}
	}
	return out
}

// countUniquePhysicalCores counts distinct (physical_package_id, core_id)
// pairs across the given logical CPUs so SMT siblings never double-count.
// Falls back to len(cpus) if sysfs topology files are unavailable.
func countUniquePhysicalCores(cpus []int, sysCPUPath string) int {
	if len(cpus) == 0 {
		return 0
	}
	cores := make(map[string]struct{}, len(cpus))
	resolved := 0
	for _, id := range cpus {
		topoDir := filepath.Join(sysCPUPath, fmt.Sprintf("cpu%d", id), "topology")
		coreRaw, err1 := os.ReadFile(filepath.Join(topoDir, "core_id"))
		if err1 != nil {
			continue
		}
		pkgRaw, err2 := os.ReadFile(filepath.Join(topoDir, "physical_package_id"))
		pkgID := "0"
		if err2 == nil {
			pkgID = strings.TrimSpace(string(pkgRaw))
		}
		key := pkgID + ":" + strings.TrimSpace(string(coreRaw))
		cores[key] = struct{}{}
		resolved++
	}
	if resolved == len(cpus) && len(cores) > 0 {
		return len(cores)
	}
	return len(cpus)
}

// injectOllamaAffinityThreads ensures Ollama /api/chat and /api/generate JSON
// payloads specify options.num_thread equal to AllowedPhysicalCores() unless
// the caller explicitly set num_thread already.
func injectOllamaAffinityThreads(raw []byte) ([]byte, error) {
	return injectOllamaRuntimeOptions(raw, false)
}

// injectOllamaRuntimeOptions sets options.num_thread to AllowedPhysicalCores()
// and, for CPU-isolated backends (cpuOnly=true), enforces options.num_gpu=0 so
// a CPU pipe can never silently claim discrete GPU VRAM from CUDA workloads.
func injectOllamaRuntimeOptions(raw []byte, cpuOnly bool) ([]byte, error) {
	threads := AllowedPhysicalCores()
	if (threads <= 0 && !cpuOnly) || len(raw) == 0 {
		return raw, nil
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return raw, err
	}
	opts, _ := payload["options"].(map[string]any)
	if opts == nil {
		opts = make(map[string]any)
	}
	if threads > 0 {
		if _, exists := opts["num_thread"]; !exists {
			opts["num_thread"] = threads
		}
	}
	if cpuOnly {
		if _, exists := opts["num_gpu"]; !exists {
			opts["num_gpu"] = 0
		}
	}
	payload["options"] = opts
	return json.Marshal(payload)
}
