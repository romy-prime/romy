package hardware

import "strings"

// DeviceActivity ties an observed GPU allocation to a process belonging to the
// local provider server. It is deliberately separate from Ollama's aggregate
// size_vram field, which does not identify a physical device.
type DeviceActivity struct {
	DeviceID    string   `json:"device_id"`
	Vendor      string   `json:"vendor,omitempty"`
	Driver      string   `json:"driver,omitempty"`
	Name        string   `json:"name,omitempty"`
	Role        string   `json:"role"`
	RoleSource  string   `json:"role_source,omitempty"`
	ProcessID   int      `json:"process_id"`
	Source      string   `json:"source"`
	MemoryBytes uint64   `json:"memory_bytes,omitempty"`
	Engines     []string `json:"engines,omitempty"`
}

// ExecutionObservation reports process-to-device evidence for a local
// provider endpoint. Environment overrides are hints only; they never prove
// which device executed a model.
type RuntimeIdentity struct {
	CoreUID      uint32   `json:"core_uid"`
	ListenerUIDs []uint32 `json:"listener_uids,omitempty"`
	Status       string   `json:"status"` // same-user, different-user, mixed-users, unknown
}

type ExecutionObservation struct {
	Status                string            `json:"status"` // observed, no-device-activity, unavailable, not-local
	Detail                string            `json:"detail,omitempty"`
	RuntimeIdentity       RuntimeIdentity   `json:"runtime_identity"`
	ServerPIDs            []int             `json:"server_pids,omitempty"`
	ProcessIDs            []int             `json:"process_ids,omitempty"`
	EnvironmentOverrides  map[string]string `json:"environment_overrides,omitempty"`
	EnvironmentInspection string            `json:"environment_inspection,omitempty"`
	Devices               []DeviceActivity  `json:"devices,omitempty"`
	Telemetry             []string          `json:"telemetry,omitempty"`
	Limitations           []string          `json:"limitations,omitempty"`
}

// TargetAssessment is positive only when a live provider process is tied to a
// PCI device whose integrated/discrete role has been identified by Vulkan.
type TargetAssessment struct {
	Preference string   `json:"preference"`
	Status     string   `json:"status"` // verified, mismatch, unverified
	Verified   bool     `json:"verified"`
	DeviceIDs  []string `json:"device_ids,omitempty"`
	Reason     string   `json:"reason"`
}

func assessTarget(preference string, observation ExecutionObservation) TargetAssessment {
	preference = strings.ToLower(strings.TrimSpace(preference))
	out := TargetAssessment{Preference: preference, Status: "unverified", DeviceIDs: []string{}}
	if preference == "" {
		preference = "unverified"
		out.Preference = preference
	}
	if preference == "unverified" {
		out.Reason = "No execution target preference is configured"
		return out
	}
	if preference == "cpu" {
		for _, device := range observation.Devices {
			if hasStrongDeviceEvidence(device) {
				out.Status = "mismatch"
				out.Reason = "A provider process has a device-specific GPU allocation or compute context; CPU-only placement is not verified"
				return out
			}
		}
		out.Reason = "CPU placement cannot be positively verified from GPU telemetry alone"
		return out
	}
	if preference != "auto" && preference != "gpu" && preference != "igpu" && preference != "cuda" && preference != "rocm" && preference != "vulkan" {
		out.Reason = "Unsupported execution target preference"
		return out
	}
	if observation.Status != "observed" {
		out.Reason = "No device-specific GPU activity was attributed to the provider process"
		return out
	}

	unknown := false
	opposite := false
	seenIDs := make(map[string]bool)
	for _, device := range observation.Devices {
		if !hasStrongDeviceEvidence(device) || device.Role == "unclassified" || device.Role == "" {
			unknown = true
			continue
		}
		matched := false
		switch preference {
		case "auto", "vulkan":
			matched = device.Role == "gpu" || device.Role == "igpu"
		case "cuda":
			matched = device.Role == "gpu" && (device.Source == "nvidia-smi" || strings.Contains(strings.ToLower(device.Vendor+device.Driver+device.Name), "nvidia"))
		case "rocm":
			matched = strings.Contains(strings.ToLower(device.Vendor+device.Driver+device.Name), "amd") || strings.Contains(strings.ToLower(device.Vendor+device.Driver+device.Name), "radeon")
		default:
			matched = device.Role == preference
		}
		if matched {
			if !seenIDs[device.DeviceID] {
				out.DeviceIDs = append(out.DeviceIDs, device.DeviceID)
				seenIDs[device.DeviceID] = true
			}
		} else {
			opposite = true
		}
	}
	if opposite {
		out.Status = "mismatch"
		out.Reason = "Observed GPU activity includes a device class different from the configured preference"
		return out
	}
	if unknown {
		out.Reason = "GPU activity is observed, but device allocation or physical-device role evidence is insufficient for verification"
		return out
	}
	if len(out.DeviceIDs) > 0 {
		out.Status = "verified"
		out.Verified = true
		out.Reason = "Live provider-process GPU activity is attributed to the requested device class"
		return out
	}
	out.Status = "mismatch"
	out.Reason = "Observed GPU activity is on a different device class than the configured preference"
	return out
}

// NVIDIA process telemetry proves a process has a compute context on that
// device. DRM fdinfo memory fields prove a device-specific allocation; engine
// counters alone are cumulative and are diagnostic-only, not verification.
func hasStrongDeviceEvidence(device DeviceActivity) bool {
	return device.Source == "nvidia-smi" || device.MemoryBytes > 0
}

// AssessExecutionTarget exposes the conservative target assessment to callers.
func AssessExecutionTarget(preference string, observation ExecutionObservation) TargetAssessment {
	return assessTarget(preference, observation)
}
