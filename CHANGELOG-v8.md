# Romy backend foundation v8

## Fixed

- Corrected multi-GPU DRM render-node reporting. Each `/sys/class/drm/renderD*/device` sysfs link is resolved to its owning PCI device, and only that device receives the corresponding `/dev/dri/renderD*` path.
- Removed the previous behavior that copied every detected render node onto every detected GPU, which made the device inventory ambiguous on multi-GPU systems.
- Added an explicit hardware-report limitation when a render node exists but cannot be mapped to a PCI device through sysfs.

## Tests

- Added tests proving that render nodes for two different PCI devices are mapped independently.
- Added a test for render nodes whose sysfs device link cannot be resolved.
- Verified `go test ./...`, `go vet ./...`, `go test -race ./...`, and Linux builds for `romy-core` and `romyctl`.

## Preserved behavior

- GPU roles remain unclassified unless stronger evidence is available.
- PCI presence, driver binding, compute-runtime visibility, and actual workload execution remain separate facts.
- No GPU driver, service, model, or storage configuration is changed by this release.
- The Ollama adapter remains the only implemented model provider.
