# RomyCore native interface API map and Core gaps

This document records the existing Go Core API surface inspected for the native
RomyCore native interface. It is a mapping of implemented operations, not a proposal to
invent client-side equivalents.

## Existing operations

| Native interface area | Existing Core API | Current behavior and boundaries |
|---|---|---|
| Core overview | `GET /api/v1/health`, `GET /api/v1/runtime`, `GET /api/v1/system/hardware`, `GET /api/v1/backends`, `GET /api/v1/models/catalog`, `GET /api/v1/jobs` | Read-only service, runtime, hardware, backend, catalogue and job snapshots. |
| Hardware | `GET /api/v1/system/hardware` | Returns CPU, memory, devices and compute/runtime observations. Device presence alone is not proof that a backend can execute on that device. |
| Providers and backends | `GET /api/v1/providers`, `GET /api/v1/backends`, `POST /api/v1/backends`, `PUT /api/v1/backends/{id}`, `DELETE /api/v1/backends/{id}`, `GET /api/v1/backends/{id}/probe`, `GET /api/v1/backends/{id}/models` | Backend registrations store identifying/configuration metadata; registration alone does not establish ownership. Only resources Romy has installed or explicitly imported into her managed environment are eligible for operations. External registrations are passive metadata; probe/model-inventory endpoints return 409 for them by design. Backend CRUD changes Romy's registration only. |
| Model catalogue and lifecycle | `GET /api/v1/models/catalog`, `GET /api/v1/models`, `GET /api/v1/backends/{id}/models`, `POST /api/v1/backends/{id}/models/install`, `POST /api/v1/backends/{id}/models/delete`, `GET /api/v1/catalog/ollama/search` | Inventory/catalogue, install and delete include Romy-managed runtimes only. Per-backend operations reject external registrations with 409. Installs/deletes require `approved: true`; Core coordinates only managed stores. |
| Capability assignments | `GET /api/v1/capabilities`, `GET /api/v1/models/assignments`, `PUT /api/v1/models/assignments/{capability}`, `DELETE /api/v1/models/assignments/{capability}` | Assignments may target managed backends only. Core rejects external targets; a pre-existing external assignment is shown as unavailable until the Romy-side assignment is cleared. |
| Runtime | `GET /api/v1/runtime`, `GET /api/v1/runtime/settings`, `PUT /api/v1/runtime/settings`, `POST /api/v1/runtime/providers`, `DELETE /api/v1/runtime/providers/{id}`, `POST /api/v1/runtime/providers/{id}/start`, `POST /api/v1/runtime/providers/{id}/stop` | Runtime supervision currently supports explicitly managed local Ollama child processes. Existing endpoints are external by default; Core does not adopt or signal external processes. Removing a runtime registration does not stop or delete an external service. |
| Storage | `GET /api/v1/settings/storage`, `PUT /api/v1/settings/storage`, `GET /api/v1/settings/storage/diagnostics`, `GET /api/v1/settings/model-storage`, `PUT /api/v1/settings/model-storage`, `GET /api/v1/settings/model-storage/diagnostics`, `GET /api/v1/settings/model-storage/discovery`, `POST /api/v1/settings/model-storage/prepare`, `DELETE /api/v1/settings/model-storage/stores/{id}` | RomyCore's native interface edits named application paths and the top-level model root, and displays Core-owned diagnostics/discovery. Settings changes do not move files. Model-directory preparation requires `approved: true`; removing a store registration does not delete files. |
| Jobs and routing | `GET /api/v1/jobs`, `GET /api/v1/jobs/{id}`, `POST /api/v1/jobs/{id}/cancel`, `POST /api/v1/router/plan` | Persisted jobs currently represent model lifecycle work; cancellation is currently supported for active model pulls. Router returns a validated proposal and does not execute a workflow. |

## Network Connections and Hub

The native Manager's **Connections** page owns network administration. It
consumes `GET /api/v1/network/wireguard`, `GET /api/v1/network/hub`, and
the existing credential-vault and staged WireGuard operations. The inbound
`wg-admin` tunnel is shown separately from the outbound pool. The status
API returns public keys and peer health only; private keys are never returned.

Only `romy-wg[0-9]{1,2}` interfaces are eligible outbound pool members.
The Core's HTTP/CONNECT proxy is created with the Core service and uses
per-connection round-robin routing across active managed routes, failing
closed when no route is available. The systemd pre-Core pool reconciler
applies staged changes and ensures installed routes are up without bouncing
already healthy interfaces. This path never manages `wg-admin`.

## Lifecycle ownership and resource-use policy

Romy is self-contained. She owns the complete lifecycle of resources she
installs or explicitly imports into her managed environment. She may interact
with and use only resources she owns; ownership covers installation,
configuration, operation, monitoring, updates, repair, storage and removal.

Non-owned local resources may be passively observed by presence and basic
identifying metadata only. Romy does not probe, query, connect to, use, route
through, assign, operationally monitor, configure, update, repair, start, stop
or remove them. A configured endpoint, executable, port, connector definition
or registration is not permission or ownership.

**Discovery creates an opportunity to offer; it does not create permission to
act.** Manage is the only place where Romy offers to import discovered local
models, utilities or applications. The user may decline, import and leave the
original in place, or import and request removal of the original after Romy
verifies that the imported copy is complete and usable. The conversational
Face interface does not initiate import or cleanup. Import establishes
ownership only over the imported copy; it does not silently transfer ownership
of the original.

The selected ecosystem describes resource types Romy may acquire, install or
import and then operate as her own. It does not authorize use of external
instances. There is no Level 1–4 authority model or equivalent permission tier.

**Current implementation boundary:** external registrations are recorded as
passive metadata. Probe, model inventory, connector execution, routing and
assignment must reject non-owned instances. The Manage import workflow and
passive local-resource discovery UI are not yet implemented in this API slice.
The whole-store migration utility is a separate verified copy operation and
does not grant ongoing ownership of an external service.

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
probes and managed-backend model inventory. Backend-specific probes and model inventory reject external registrations by
design. The remaining gap is passive local-resource discovery and the
Manage-only import workflow; external interface use is not permitted. Storage diagnostics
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
