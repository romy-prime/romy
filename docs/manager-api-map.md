# RomyCore native interface API map and Core gaps

This document records the existing Go Core API surface inspected for the native
RomyCore native interface. It is a mapping of implemented operations, not a proposal to
invent client-side equivalents.

## Existing operations

| Native interface area | Existing Core API | Current behavior and boundaries |
|---|---|---|
| Core overview | `GET /api/v1/health`, `GET /api/v1/runtime`, `GET /api/v1/system/hardware`, `GET /api/v1/backends`, `GET /api/v1/models/catalog`, `GET /api/v1/jobs` | Read-only service, runtime, hardware, backend, catalogue and job snapshots. |
| Hardware | `GET /api/v1/system/hardware` | Returns CPU, memory, devices and compute/runtime observations. Device presence alone is not proof that a backend can execute on that device. |
| Providers and backends | `GET /api/v1/providers`, `GET /api/v1/backends`, `POST /api/v1/backends`, `PUT /api/v1/backends/{id}`, `DELETE /api/v1/backends/{id}`, `GET /api/v1/backends/{id}/probe`, `GET /api/v1/backends/{id}/models` | Backend registrations store connection/configuration and lifecycle-ownership facts; registration does not itself establish ownership. Runtime status distinguishes Romy-managed runtimes from external registrations. In the current implementation, the existing probe and model-inventory endpoints return 409 for external entries. This is an API implementation gap, not a restriction on Romy's target inventory or permitted connector use. Backend CRUD changes Romy's registration only. |
| Model catalogue and lifecycle | `GET /api/v1/models/catalog`, `GET /api/v1/models`, `GET /api/v1/backends/{id}/models`, `POST /api/v1/backends/{id}/models/install`, `POST /api/v1/backends/{id}/models/delete`, `GET /api/v1/catalog/ollama/search` | Inventory/catalogue, install and delete include Romy-managed runtimes only. Per-backend operations reject external registrations with 409. Installs/deletes require `approved: true`; Core coordinates only managed stores. |
| Capability assignments | `GET /api/v1/capabilities`, `GET /api/v1/models/assignments`, `PUT /api/v1/models/assignments/{capability}`, `DELETE /api/v1/models/assignments/{capability}` | Assignments may target managed backends only. Core rejects external targets; a pre-existing external assignment is shown as unavailable until the Romy-side assignment is cleared. |
| Runtime | `GET /api/v1/runtime`, `GET /api/v1/runtime/settings`, `PUT /api/v1/runtime/settings`, `POST /api/v1/runtime/providers`, `DELETE /api/v1/runtime/providers/{id}`, `POST /api/v1/runtime/providers/{id}/start`, `POST /api/v1/runtime/providers/{id}/stop` | Runtime supervision currently supports explicitly managed local Ollama child processes. Existing endpoints are external by default; Core does not adopt or signal external processes. Removing a runtime registration does not stop or delete an external service. |
| Storage | `GET /api/v1/settings/storage`, `PUT /api/v1/settings/storage`, `GET /api/v1/settings/storage/diagnostics`, `GET /api/v1/settings/model-storage`, `PUT /api/v1/settings/model-storage`, `GET /api/v1/settings/model-storage/diagnostics`, `GET /api/v1/settings/model-storage/discovery`, `POST /api/v1/settings/model-storage/prepare`, `DELETE /api/v1/settings/model-storage/stores/{id}` | RomyCore's native interface edits named application paths and the top-level model root, and displays Core-owned diagnostics/discovery. Settings changes do not move files. Model-directory preparation requires `approved: true`; removing a store registration does not delete files. |
| Jobs and routing | `GET /api/v1/jobs`, `GET /api/v1/jobs/{id}`, `POST /api/v1/jobs/{id}/cancel`, `POST /api/v1/router/plan` | Persisted jobs currently represent model lifecycle work; cancellation is currently supported for active model pulls. Router returns a validated proposal and does not execute a workflow. |

## Lifecycle ownership and resource-use policy

This document records what the current RomyCore native-interface/Core implementation does; it
does not narrow Romy's accepted target design.

The accepted resource protection levels are:

- **Level 1 — Directly managed by Romy:** Romy owns installation,
  configuration, lifecycle, state and diagnostics through Core operations.
- **Level 2 — Managed through an adapter:** Romy controls the resource's
  native lifecycle/API through its adapter.
- **Level 3 — Detected and utilized:** Romy discovers the resource and can
  use its available interface, but does not own its installation or lifecycle.
- **Level 4 — Catalogued / unsupported:** Romy records the resource and its
  facts, but cannot currently use or manage it.

These levels classify permitted management authority; they do not filter the
ecosystem inventory and do not create a fixed menu of tools or models. Romy
owns the unified inventory, connector/endpoint facts, compatibility decisions
and request-time pipeline selection. On a user request, Romy determines which
models, applications, runtimes, utilities and assets are suitable and operates
them through Core, subject to their protection level and operation-specific
authorization.

External means Romy does not own the service's process lifecycle. It does not,
by itself, mean that the service is invisible, cannot be inventoried, or may
never be used. An explicitly configured or safely discovered external
interface can be probed, inventoried and utilized when its connector contract,
available permissions and verified capabilities allow it. Romy must not
silently adopt, stop, alter or take ownership of an external process, its
database, model store or workflow.

**Current implementation gap:** this branch's existing RomyCore native-interface/Core API
behavior is narrower than the target. The backend-registration endpoints
record connection/configuration and ownership facts, but the current
backend-specific probe/model-inventory paths and model assignments reject
external registrations; the initial connector execution path also requires
managed ownership. These are limitations of the currently implemented
operations, not a policy that external resources are merely for awareness or
excluded from Romy's unified inventory. The target is to inventory resources
at all four protection levels and use an external resource through its
available connector interface when that operation is supported, verified and
permitted, without taking over its lifecycle. The whole-store
`romy-store-migrate` utility is a separate verified data copy and does not
grant ongoing API or lifecycle ownership.

## Storage ownership boundaries

RomyCore's native interface can currently configure the Core-owned fast workspace, render staging,
Projects, document intake, optional asset archive and top-level model root.
Provider-native stores are derived from or registered beneath that model root;
the active adapter owns its native layout. A model-root change updates path
references only and is not a data migration.

The independent Knowledge Library owns its collections, source files, context
data, indexes and ingestion workspace. Its active data root must be configured
through the Library service, not through the deprecated Core
`knowledge_base` migration field. The Core API does not yet expose the
Library's storage settings to RomyCore's native interface.

The Python runtime/virtual-environment root is likewise a Runtime Manager
setting, not a model-store path. The current Core API exposes provider runtime
registrations and lifecycle but not a general Python environment-root manager.
Backup/export destinations also need their own Core-owned configuration and
integrity workflow.

## Confirmed gaps

### Repeatable diagnostic tests

Core currently exposes read-only hardware diagnostics, managed-backend
probes and managed-backend model inventory. The existing backend-specific
probe and inventory endpoints reject external registrations; connector-based
external discovery/inventory and permitted interface use are not yet wired
through the common contract in this build. This is an implementation gap, not
an exclusion from Romy's unified resource inventory. Storage diagnostics
inspect Romy-owned locations; model-store discovery currently groups
Romy-managed provider stores only.
The API does not yet expose a first-class diagnostic test registry, test-run
operation or persisted test report.

The native interface must not pretend that a destructive operation is a test. A real test
framework should be owned by Core and return structured evidence such as test
identity, subsystem, target, status, start/end time, duration, result details,
warnings and errors. Tests requiring filesystem or process access must run
inside Core, not inside the desktop process.

### Structured logs

Core currently writes structured `slog` records to standard output and
records HTTP request method, path and duration. There is no log-query API.
The native interface should not depend on direct journal access or parse provider log files
as a substitute for Core logs. A Core-owned log interface needs defined
retention, subsystem/backend filtering, pagination or streaming, timestamps,
severity, and secret/path redaction appropriate to the selected audience.

### Backup, export and restore

There is no general Core API for model-store snapshots, application backup,
backup manifests, export/import, integrity verification or restore testing.
The separate `romy-store-migrate` utility performs a specific source-preserving
Ollama store copy; it is not a general backup/restore system.

## RomyCore native-interface implementation order

1. Validate the implemented Overview, Backends, Models and Storage screens on
   the Gentoo target.
2. Add capability assignments and provider runtime administration using the
   current Core operations.
3. Design the independent Knowledge Library storage-settings API and the
   Runtime Manager's Python environment-root API before exposing those paths.
4. Design Core-owned test execution and structured result reporting; then
   connect RomyCore's per-subsystem Tests views.
5. Design Core-owned structured log access and redaction; then connect the
   RomyCore's per-subsystem Logs views.
6. Add backup and restore UI only after Core owns the actual snapshot, manifest,
   verification and restore-test operations.

Every new endpoint must be implemented in the Go Core, described in
`api/openapi.yaml`, and covered by Core tests before RomyCore's native interface depends on it.
