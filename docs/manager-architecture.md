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

The initial implementation performs read-only requests to
`GET /api/v1/health`, `GET /api/v1/system/hardware`,
`GET /api/v1/backends`, `GET /api/v1/runtime` and `GET /api/v1/jobs`.
It verifies the returned Core service identity and displays the API version,
health-check time, hardware summary, backend counts, runtime registration
counts and recent-job counts. It does not attempt to start, repair or
reconfigure Core when the service is unavailable.

Future screens are to be added against the real API operations:

- Overview and Core health.
- Hardware inventory and capability diagnostics.
- Providers and backend endpoint configuration.
- Model catalogue, installation, removal and capability assignments.
- Runtime registrations, lifecycle and service status.
- Model storage and named application storage.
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
3. Add read-only overview, hardware, provider, model, runtime and storage views
   using the current Core operations.
4. Add management actions only where Core already owns the operation and its
   safety/approval rules.
5. Add repeatable subsystem tests and structured logs through Core-owned
   diagnostics and job/event interfaces.
6. Extend the Go Core API when a required operation or safe diagnostic surface
   is missing; update the OpenAPI contract and Go tests alongside it.
7. Add backup, export, import and restore-test workflows only after their Core
   operations and verification semantics exist.
8. Keep Romy Studio focused on creative workflows and the capabilities Core
   makes available.
