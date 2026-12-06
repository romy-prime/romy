# Romy Manager API map and Core gaps

This document records the existing Go Core API surface inspected for the native
Romy Manager. It is a mapping of implemented operations, not a proposal to
invent client-side equivalents.

## Existing operations

| Manager area | Existing Core API | Current behavior and boundaries |
|---|---|---|
| Core overview | `GET /api/v1/health`, `GET /api/v1/runtime`, `GET /api/v1/system/hardware`, `GET /api/v1/backends`, `GET /api/v1/models/catalog`, `GET /api/v1/jobs` | Read-only service, runtime, hardware, backend, catalogue and job snapshots. |
| Hardware | `GET /api/v1/system/hardware` | Returns CPU, memory, devices and compute/runtime observations. Device presence alone is not proof that a backend can execute on that device. |
| Providers and backends | `GET /api/v1/providers`, `GET /api/v1/backends`, `POST /api/v1/backends`, `PUT /api/v1/backends/{id}`, `DELETE /api/v1/backends/{id}`, `GET /api/v1/backends/{id}/probe`, `GET /api/v1/backends/{id}/models` | Provider list reflects adapters compiled into this Core build. Ollama is currently the only implemented adapter. Probe and model-list operations are Core-owned provider calls. |
| Model catalogue and lifecycle | `GET /api/v1/models/catalog`, `GET /api/v1/models`, `GET /api/v1/backends/{id}/models`, `POST /api/v1/backends/{id}/models/install`, `POST /api/v1/backends/{id}/models/delete`, `GET /api/v1/catalog/ollama/search` | Install and delete require `approved: true`; Core owns the provider operation and shared-store coordination. Ollama Library search is best-effort HTML parsing, not a stable catalog API. |
| Capability assignments | `GET /api/v1/capabilities`, `GET /api/v1/models/assignments`, `PUT /api/v1/models/assignments/{capability}`, `DELETE /api/v1/models/assignments/{capability}` | Manager Assignments page displays capabilities/current assignments and submits assignment/clear operations; Core validates provider/model compatibility and coordinates writes with model deletion. |
| Runtime | `GET /api/v1/runtime`, `GET /api/v1/runtime/settings`, `PUT /api/v1/runtime/settings`, `POST /api/v1/runtime/providers`, `DELETE /api/v1/runtime/providers/{id}`, `POST /api/v1/runtime/providers/{id}/start`, `POST /api/v1/runtime/providers/{id}/stop` | Runtime supervision currently supports explicitly managed local Ollama child processes. Existing endpoints are external by default; Core does not adopt or signal external processes. Removing a runtime registration does not stop or delete an external service. |
| Storage | `GET /api/v1/settings/storage`, `PUT /api/v1/settings/storage`, `GET /api/v1/settings/storage/diagnostics`, `GET /api/v1/settings/model-storage`, `PUT /api/v1/settings/model-storage`, `GET /api/v1/settings/model-storage/diagnostics`, `GET /api/v1/settings/model-storage/discovery`, `POST /api/v1/settings/model-storage/prepare`, `DELETE /api/v1/settings/model-storage/stores/{id}` | Manager edits named application paths and the top-level model root, and displays Core-owned diagnostics/discovery. Settings changes do not move files. Model-directory preparation requires `approved: true`; removing a store registration does not delete files. |
| Jobs and routing | `GET /api/v1/jobs`, `GET /api/v1/jobs/{id}`, `POST /api/v1/jobs/{id}/cancel`, `POST /api/v1/router/plan` | Persisted jobs currently represent model lifecycle work; cancellation is currently supported for active model pulls. Router returns a validated proposal and does not execute a workflow. |

## Storage ownership boundaries

The current Manager can configure the Core-owned fast workspace, render staging,
Projects, document intake, optional asset archive and top-level model root.
Provider-native stores are derived from or registered beneath that model root;
the active adapter owns its native layout. A model-root change updates path
references only and is not a data migration.

The independent Knowledge Library owns its collections, source files, context
data, indexes and ingestion workspace. Its active data root must be configured
through the Library service, not through the deprecated Core
`knowledge_base` migration field. The Core API does not yet expose the
Library's storage settings to Manager.

The Python runtime/virtual-environment root is likewise a Runtime Manager
setting, not a model-store path. The current Core API exposes provider runtime
registrations and lifecycle but not a general Python environment-root manager.
Backup/export destinations also need their own Core-owned configuration and
integrity workflow.

## Confirmed gaps

### Repeatable diagnostic tests

Core already exposes useful read-only diagnostics and probes, including
hardware inventory, backend probes, backend model inventory, storage
diagnostics and model-store discovery. It does not expose a first-class
diagnostic test registry, test-run operation or persisted test report.

Manager must not pretend that a destructive operation is a test. A real test
framework should be owned by Core and return structured evidence such as test
identity, subsystem, target, status, start/end time, duration, result details,
warnings and errors. Tests requiring filesystem or process access must run
inside Core, not inside the desktop process.

### Structured logs

Core currently writes structured `slog` records to standard output and
records HTTP request method, path and duration. There is no log-query API.
Manager should not depend on direct journal access or parse provider log files
as a substitute for Core logs. A Core-owned log interface needs defined
retention, subsystem/backend filtering, pagination or streaming, timestamps,
severity, and secret/path redaction appropriate to the selected audience.

### Backup, export and restore

There is no general Core API for model-store snapshots, application backup,
backup manifests, export/import, integrity verification or restore testing.
The separate `romy-store-migrate` utility performs a specific source-preserving
Ollama store copy; it is not a general backup/restore system.

## Manager implementation order

1. Validate the implemented Overview, Backends, Models and Storage screens on
   the Gentoo target.
2. Add capability assignments and provider runtime administration using the
   current Core operations.
3. Design the independent Knowledge Library storage-settings API and the
   Runtime Manager's Python environment-root API before exposing those paths.
4. Design Core-owned test execution and structured result reporting; then
   connect the Manager's per-subsystem Tests views.
5. Design Core-owned structured log access and redaction; then connect the
   Manager's per-subsystem Logs views.
6. Add backup and restore UI only after Core owns the actual snapshot, manifest,
   verification and restore-test operations.

Every new endpoint must be implemented in the Go Core, described in
`api/openapi.yaml`, and covered by Core tests before Manager depends on it.
