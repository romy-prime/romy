# Romy backend foundation v7

## Fixed

- Corrected model-download progress accounting for providers that report multiple transfer layers (such as Ollama).
- Job-level byte totals now aggregate each layer by digest. Repeated progress events update the same layer rather than overwriting the full model total or double-counting bytes.
- Status-only events preserve the already observed transfer totals.
- A provider success event finalizes known aggregate byte progress at 100%.

## Tests

- Added tests for aggregation across distinct model layers.
- Added tests proving repeated events for the same digest are not double-counted.
- Added tests proving status-only events preserve known byte totals.
- Verified `go test ./...`, `go vet ./...`, `go test -race ./...`, and Linux builds for `romy-core` and `romyctl`.

## Preserved behavior

- Provider-owned model installation and storage remain unchanged.
- The Ollama adapter remains the only implemented provider adapter.
- No existing provider service, model directory, or configured storage path is modified by this release.
