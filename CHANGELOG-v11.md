# Romy backend foundation v11

## Provider runtime management

- Added versioned runtime settings with `single-user` and `system` modes. Existing v10 configurations migrate to `single-user` and retain every existing backend and model registration.
- Added explicit `managed` versus `external` runtime registration. Existing provider endpoints remain external unless the operator opts in to lifecycle ownership.
- Added a Core-owned process supervisor for explicitly managed local Ollama runtimes: direct executable launch, provider environment overlay, private logs, API-readiness detection, process status, start/stop and shutdown cleanup.
- Added an `auto_start` option for managed providers.
- Added CLI commands for runtime status, mode selection, registration, start, stop and registration removal.
- Added API routes and OpenAPI schemas for runtime settings and provider lifecycle.
- System mode enforces that managed runtimes are launched by Core running as the shared `romy` account. No per-provider Linux accounts are created.
- Existing listeners are never adopted; Romy refuses to start a second managed instance on a responding endpoint. External processes are never signalled.
- Added safeguards against changing/removing a backend while its managed runtime is running.

## Scope boundary

- v11 manages local Ollama child processes only. Other provider process adapters are not yet implemented.
- The installer does not yet provision the locked `romy` account, system service units or GPU device groups. System mode requires those to be provided by the installation before runtime start.
- Romy does not manage distro-owned daemon processes, migrate model stores, change file ownership or reattach to an orphaned process after Core crashes.

## Validation

- `go test ./...`
- `go vet ./...`
- `go test -race ./...`
- Linux builds of `romy-core` and `romyctl`
- OpenAPI YAML parse/schema checks
