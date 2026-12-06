# Romy Manager architecture

## Product boundary

Romy has two user-facing applications and one authoritative backend:

- **Romy Manager** is the native desktop application for installation-time
  configuration, backend and model administration, runtime and storage
  management, maintenance, tests and diagnostics.
- **Romy Studio** is the browser-based creative environment for chat, projects,
  task workflows, voice, image and render work. It does not expose Manager's
  administrative lifecycle controls or diagnostic log console.
- **Romy Core** is the existing Go service. It owns configuration, persistent
  state, provider adapters, model and runtime operations, storage, jobs,
  validation and authorization.

The applications are independent clients of the same versioned Core API.
The API is the boundary between the C++ desktop client, the browser client,
the existing Go CLI and the backend service.

## Non-negotiable implementation rules

1. Keep the existing Go Core. Do not port or rewrite it to match the Manager
   language.
2. Manager is a client of Core. It must not reproduce provider management,
   model lifecycle, runtime supervision, storage mutation, job execution or
   other Core business logic.
3. Manager must not directly edit Core-owned configuration, state databases or
   provider model stores, and must not start provider processes itself.
4. When a user-facing operation is missing, extend the versioned API and the
   Go Core service, including validation and tests. Then expose that operation
   through Manager. Do not create a GUI-only workaround.
5. Keep administrative configuration, model lifecycle operations, maintenance,
   subsystem tests and diagnostic logs in Manager. Studio may display relevant
   availability and job progress, but does not become an administration UI.
6. Manager must not launch a second Core process. It connects to the already
   installed user-mode or system-mode Core service.
7. Do not run the full desktop application as root to obtain individual
   administrative permissions. Privileged operations must be authorized and
   performed by the Core service through narrowly scoped service operations.

## Manager technology and build

- Language: C++17.
- UI: Qt 6 Widgets.
- Networking: Qt 6 Network.
- Build: CMake, using the system Qt installation.
- The initial CMake project is isolated under `manager/`; it does not change
  the Go module or Go build targets.
- The application uses the desktop's configured Qt style and palette. It does
  not embed a browser UI or impose a custom widget toolkit.

## Core API integration

The default API base URL is
`http://127.0.0.1:8092/api/v1`. Manager uses the versioned API contract in
`api/openapi.yaml` and treats Core responses as authoritative.

The initial implementation verifies the Core service identity and displays
the API version, health-check time, hardware summary, backend counts, runtime
registration counts and recent-job counts.

The Backends page lists configured endpoints and uses the existing provider,
backend CRUD and probe operations. Provider choices come from the adapters
reported by Core; Manager does not offer adapters that are not installed.
Core remains responsible for validation and refuses unsafe changes, including
removing assigned/running backends or changing a running managed runtime.

The Models page displays installed inventory by backend endpoint and the
unified model catalogue. It can search the existing Ollama Library catalogue,
then submit a model identifier to an enabled backend only after explicit user
approval. Removal also requires explicit approval; Core enforces assignment,
active-job and shared-store protections. Persistent model-install jobs are
shown with progress/history, and active downloads can be cancelled through
Core. The client does not write model files or manage provider-native layout.

The Storage page edits named application locations through Core, displays
Core-owned mount/filesystem/capacity/write-access diagnostics, and configures
the single top-level model-storage root. Provider-native directories are
organized beneath that root. Provider-store discovery reports physical-store
identity and shared consumers. Directory preparation is a separate approved
operation. Saving paths never moves files. The independent Knowledge Library
page documents its separate ownership and does not write the deprecated Core
migration field.

Remaining screens are to be added against real API operations:

- Capability model assignments.
- Runtime registrations, lifecycle and service status.
- Python runtime/virtual-environment root configuration when its Core-owned
  manager exists.
- Independent Knowledge Library storage configuration through the Library's
  own service API.
- Subsystem tests and structured diagnostic logs.
- Backup, export, import and restore verification as the relevant Core
  operations become available.

The list describes the intended Manager surface, not a claim that every
operation is currently implemented. The API coverage and confirmed missing
Core capabilities are recorded in
[`manager-api-map.md`](manager-api-map.md). The existing Core API and service
capabilities must be checked before each screen is built.

## Development sequence

1. Establish the native Qt application shell and a tested connection to the
   existing Core health endpoint.
2. Map current OpenAPI operations to Manager views and identify actual gaps.
3. Add model inventory, unified catalogue, approved install/removal and job
   progress using the current Core operations.
4. Add capability assignments and runtime administration using the current
   Core operations.
5. Add management actions only where Core already owns the operation and its
   safety/approval rules.
6. Add repeatable subsystem tests and structured logs through Core-owned
   diagnostics and job/event interfaces.
7. Extend the Go Core API when a required operation or safe diagnostic surface
   is missing; update the OpenAPI contract and Go tests alongside it.
8. Add backup, export, import and restore-test workflows only after their Core
   operations and verification semantics exist.
9. Keep Romy Studio focused on creative workflows and the capabilities Core
   makes available.
