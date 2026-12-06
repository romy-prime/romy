//go:build !linux

package hardware

import "context"

// ObserveBackendExecution is currently implemented on Linux, where procfs,
// DRM fdinfo and NVIDIA process telemetry can be correlated safely.
func ObserveBackendExecution(context.Context, string) ExecutionObservation {
	return ExecutionObservation{
		Status:                "unavailable",
		EnvironmentInspection: "unavailable",
		Detail:                "Process-to-device execution correlation is currently implemented on Linux only",
		Devices:               []DeviceActivity{},
		Telemetry:             []string{},
		Limitations:           []string{"No platform-specific process-to-device telemetry adapter is available"},
		RuntimeIdentity:       RuntimeIdentity{Status: "unknown"},
	}
}
