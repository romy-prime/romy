# Romy backend foundation v9

## Added

- Added Linux local-Ollama execution observation. Romy resolves the loopback listener for a backend endpoint, identifies its descendant runner processes, and checks device-level activity attributed to that process tree.
- Added NVIDIA per-process compute telemetry via `nvidia-smi`, mapped through PCI bus IDs.
- Added Linux DRM per-process fdinfo parsing for `drm-pdev`, driver, VRAM/GTT/system/shared memory and engine counters. Device activity is attributed to a PCI device, not merely to an aggregate provider VRAM total.
- Added Vulkan physical-device type correlation. A PCI device is classified as `igpu` or `gpu` only when both Vulkan and PCI vendor/device identities are unique.
- Added read/partial/unavailable status for process-environment inspection.
- Added reporting of the four known Ollama visibility overrides (`OLLAMA_IGPU_ENABLE`, `GGML_VK_VISIBLE_DEVICES`, `CUDA_VISIBLE_DEVICES`, `ROCR_VISIBLE_DEVICES`) from the backend process tree. These are hints only and never count as execution proof.
- Added `romyctl backends update` so an existing endpoint can receive an execution preference without removing and re-adding it.
- Extended backend probes with `execution_observation` and `target_assessment`. A configured target is marked verified only when a running model is present and the provider process is attributed to a matching, confidently classified device. Attribution is backend-process-level, not per-model.
- Added conservative tests for Vulkan classification, duplicate-identity ambiguity, target matching, DRM fdinfo attribution, listener PID discovery, process ancestry, PCI bus normalization and environment-variable allowlisting.

## Safety and limitations

- No environment variable, port number, model VRAM total, cumulative DRM engine counter alone or `ollama ps` GPU percentage alone can verify a physical device. NVIDIA process context or a device-specific DRM memory allocation is required.
- CPU-only placement is not marked verified merely because GPU activity was not observed.
- Remote endpoints, non-Linux systems, inaccessible procfs entries, unsupported telemetry and ambiguous device identities remain unverified.
- Mixed integrated/discrete activity does not verify a single-class preference.
- The changes are diagnostic only. They do not alter GPU visibility, Ollama services, models, drivers, device configuration or model scheduling.

## Validation

- `go test ./...`
- `go vet ./...`
- `go test -race ./...`
- Linux builds of `romy-core` and `romyctl`
