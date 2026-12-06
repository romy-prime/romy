package hardware

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type vulkanDevice struct {
	VendorID   string
	DeviceID   string
	DeviceType string
	Name       string
}

func inspectVulkan(ctx context.Context) (RuntimeCheck, []vulkanDevice) {
	path, err := exec.LookPath("vulkaninfo")
	if err != nil {
		return RuntimeCheck{Name: "Vulkan loader and ICD", Status: "unavailable", Detail: "vulkaninfo was not found in PATH"}, nil
	}
	checkCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, path, "--summary")
	output, runErr := cmd.CombinedOutput()
	detail := strings.TrimSpace(string(output))
	if len(detail) > 600 {
		detail = detail[:600] + "…"
	}
	if runErr != nil {
		status := "error"
		if checkCtx.Err() == context.DeadlineExceeded {
			status = "unavailable"
			detail = "Timed out while checking Vulkan physical devices"
		}
		return RuntimeCheck{Name: "Vulkan loader and ICD", Status: status, Detail: fmt.Sprintf("%v: %s", runErr, detail)}, nil
	}
	if detail == "" {
		detail = "Vulkan physical-device summary returned no text"
	}
	return RuntimeCheck{Name: "Vulkan loader and ICD", Status: "available", Version: path, Detail: detail}, parseVulkanSummary(string(output))
}

func parseVulkanSummary(output string) []vulkanDevice {
	var devices []vulkanDevice
	var current *vulkanDevice
	flush := func() {
		if current != nil {
			devices = append(devices, *current)
			current = nil
		}
	}
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "GPU") && strings.HasSuffix(line, ":") {
			flush()
			current = &vulkanDevice{}
			continue
		}
		if current == nil {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "vendorID":
			current.VendorID = normalizeHexID(value)
		case "deviceID":
			current.DeviceID = normalizeHexID(value)
		case "deviceType":
			current.DeviceType = value
		case "deviceName":
			current.Name = strings.Trim(value, "\"")
		}
	}
	flush()
	return devices
}

func normalizeHexID(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	value = strings.TrimPrefix(value, "0x")
	if len(value) == 1 {
		value = "000" + value
	} else if len(value) == 2 {
		value = "00" + value
	} else if len(value) == 3 {
		value = "0" + value
	}
	return value
}

// classifyVulkanDevices only classifies a PCI device when exactly one Vulkan
// physical device and exactly one PCI device share the vendor/device pair.
// Ambiguous matches deliberately remain unclassified.
func classifyVulkanDevices(pciDevices []Device, runtimeDevices []vulkanDevice) {
	for i := range pciDevices {
		matches := 0
		role := "unclassified"
		for _, runtimeDevice := range runtimeDevices {
			if normalizeHexID(pciDevices[i].VendorID) != runtimeDevice.VendorID || normalizeHexID(pciDevices[i].DeviceID) != runtimeDevice.DeviceID {
				continue
			}
			matches++
			switch {
			case strings.Contains(runtimeDevice.DeviceType, "INTEGRATED_GPU"):
				role = "igpu"
			case strings.Contains(runtimeDevice.DeviceType, "DISCRETE_GPU"):
				role = "gpu"
			default:
				role = "unclassified"
			}
		}
		pciMatches := 0
		for _, candidate := range pciDevices {
			if normalizeHexID(candidate.VendorID) == normalizeHexID(pciDevices[i].VendorID) && normalizeHexID(candidate.DeviceID) == normalizeHexID(pciDevices[i].DeviceID) {
				pciMatches++
			}
		}
		if matches == 1 && pciMatches == 1 && role != "unclassified" {
			pciDevices[i].Role = role
			pciDevices[i].RoleSource = "vulkan-physical-device-type"
			for _, runtimeDevice := range runtimeDevices {
				if normalizeHexID(pciDevices[i].VendorID) == runtimeDevice.VendorID && normalizeHexID(pciDevices[i].DeviceID) == runtimeDevice.DeviceID {
					if runtimeDevice.Name != "" {
						pciDevices[i].RuntimeName = runtimeDevice.Name
					}
				}
			}
		}
	}
}
