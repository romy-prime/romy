# RomyCore system application architecture

## Product boundary

- **RomyCore** is the local system application: Romy's system-services stack,
  manager and controller. Its native C++/Qt 6 interface provides local
  configuration, administration, maintenance and diagnostics. The existing
  Go Core service is the application service layer within RomyCore; it owns
  configuration, persistent state, provider adapters, model/runtime
  operations, storage, jobs, validation and authorization.
- **Romy-Face** is Romy's browser interface for chat, projects, task workflows,
  voice, image and render work. It uses the same versioned Core API and does
  not become a second manager or lifecycle authority.
- **Romy-Know**, **Romy-Think**, **Romy-Learn** and **Romy-Speak** are distinct
  Romy components. Their unfinished integrations must not be described as
  implemented merely because their component boundaries are named.

The native interface, Romy-Face and `romyctl` use the same Core operations.
The API is the boundary between these clients and RomyCore's service layer.

## Non-negotiable implementation rules

1. Keep the existing Go Core. Do not port or rewrite it to match the native-interface
   language.
2. RomyCore's native interface uses Core operations; it must not reproduce provider management,
   model lifecycle, runtime supervision, storage mutation, job execution or
   other Core business logic.
3. The native interface must not directly edit Core-owned configuration, state databases or
   provider model stores, and must not start provider processes itself.
4. When a user-facing operation is missing, extend the versioned API and the
   Go Core service, including validation and tests. Then expose that operation
   through the native interface. Do not create a GUI-only workaround.
5. Keep administrative configuration, model lifecycle operations, maintenance,
   subsystem tests and diagnostic logs in RomyCore's native interface. Romy-Face may display relevant
   availability and job progress, but does not become an administration UI.
6. RomyCore's native interface must not launch a second Core process. It connects to the already
   installed user-mode or system-mode Core service.
7. Do not run the full desktop application as root to obtain individual
   administrative permissions. Privileged operations must be authorized and
   performed by the Core service through narrowly scoped service operations.

## Native interface technology and build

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
`http://127.0.0.1:8092/api/v1`. RomyCore's native interface uses the versioned API contract in
`api/openapi.yaml` and treats Core responses as authoritative.

The initial implementation verifies the Core service identity and displays
the API version, health-check time, hardware summary, backend counts, runtime
registration counts and recent-job counts.

The Backends page is part of Romy's integrated configuration and
management environment. It presents the resources and connector instances
known to Core, their operational protection level, interfaces, capabilities,
runtime observations and lifecycle ownership. The current build exposes only
the subset of those controls implemented by Core; the current external
awareness-only behavior is an implementation limitation, not the target
resource policy.

The Models page presents the resource inventory and model catalogue. Romy's
target behavior is request-driven: Core resolves suitable resources and models
for the requested pipeline from their connector facts and verified compatibility,
rather than requiring the user to choose from a fixed provider/model menu.
Romy marks a pipeline unavailable for a particular model when its required
operations, formats, operators, runtime/device support or resource constraints
are not met, and records why. Romy can use an authorized Level 3 interface
without taking ownership of the external process or store; installation,
updates, removal and other lifecycle operations remain subject to the resource's
protection level and explicit operation authorization.

The current build still limits model inventory, assignment, installation and
deletion to Romy-managed provider runtimes. The dedicated external resource
inventory/use path and per-model import API/UI are not yet implemented. These
are known implementation gaps; they do not redefine the accepted target
architecture. The whole-store migration utility is not a substitute for
connector-based resource access.

The Storage page edits Romy-owned application locations through Core, displays
Core-owned mount/filesystem/capacity/write-access diagnostics, and configures
the managed model-storage root. Provider-store discovery resolves only
Romy-managed runtimes and groups only their store consumers. External backend
records are reported as not inspected. Directory preparation is a separate
approved operation. Saving paths never moves files. The independent Knowledge
Library page documents its separate ownership and does not write the deprecated
Core migration field.

Remaining screens are to be added against real API operations:

- Runtime registrations, lifecycle and service status.
- Python runtime/virtual-environment root configuration when its Core-owned
  manager exists.
- Independent Knowledge Library storage configuration through the Library's
  own service API.
- Subsystem tests and structured diagnostic logs.
- Backup, export, import and restore verification as the relevant Core
  operations become available.

The list describes the intended native-interface surface, not a claim that every
operation is currently implemented. The API coverage and confirmed missing
Core capabilities are recorded in
[`manager-api-map.md`](manager-api-map.md). The existing Core API and service
capabilities must be checked before each screen is built.

## Development sequence

1. Establish the native Qt application shell and a tested connection to the
   existing Core health endpoint.
2. Map current OpenAPI operations to native-interface views and identify actual gaps.
3. Continue Core-backed resource inventory and model catalogue integration,
   preserving the current managed-provider install/removal safeguards while
   extending discovery and authorized use according to the four protection
   levels.
4. Add capability assignment and runtime operations through Core. Determine
   model/pipeline availability from actual connector, model, runtime, device
   and workload compatibility; lifecycle actions remain limited by the
   resource's protection level and operation authorization.
5. Add management actions only where Core already owns the operation and its
   safety/approval rules.
6. Add repeatable subsystem tests and structured logs through Core-owned
   diagnostics and job/event interfaces.
7. Extend the Go Core API when a required operation or safe diagnostic surface
   is missing; update the OpenAPI contract and Go tests alongside it.
8. Add backup, export, import and restore-test workflows only after their Core
   operations and verification semantics exist.
9. Keep Romy-Face focused on its browser-based creative workflows and the capabilities Core
   makes available.
