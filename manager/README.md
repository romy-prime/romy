# RomyCore native system interface

This C++/Qt 6 application is the native system interface belonging to
RomyCore, Romy's local system application and system-services manager/controller.
It communicates with the Go Core service layer through its versioned HTTP API.
It is not a separate product or a competing backend.

The interface must not duplicate Core business logic, directly edit
Core-owned configuration or model-store files, or start provider processes
independently.

## Current implementation

- A native Qt Widgets application with a configurable Core API base URL.
- A Home page with setup guidance, a live readiness summary and direct paths
  into the main user tasks.
- A Backends page that lists configured endpoints, loads provider options from
  Core, and supports add, edit, remove and probe operations through the API.
- One System area that groups Connections and Storage as everyday tabs, with
  overview, backends, Models & Jobs, Assignments and Runtimes available in the
  same place. Provider and runtime internals stay behind Expert Mode.
- An Assignments page that displays Core capabilities and current assignments, and assigns or clears installed models through Core validation.
- A Models page with installed inventory by backend, a unified provider-neutral
  catalogue, Ollama Library search, explicitly approved model installation and
  removal, and persisted download-job progress/history with active-pull
  cancellation. All model lifecycle actions go through Core.
- A Model storage page for the single configurable top-level model root,
  provider-native directories organized beneath that root, provider-store
  discovery and diagnostics. Directory preparation is a separate action with
  explicit confirmation.
- A separate Knowledge Library information page that explains its storage
  ownership boundary. It does not write the deprecated Core migration field.

Saving a path changes configuration only; it does not move data or create
directories. Model-directory preparation requires explicit approval from the
user. Provider-native model layouts remain owned by their Core adapters.

The independent Knowledge Library data root and Python runtime/virtual-
environment root still need their owning services and Core/API contracts before
Manager can configure them. They remain separate from the model-storage root.

See [the Manager architecture](../docs/manager-architecture.md) for the
product boundary and [the API map](../docs/manager-api-map.md) for the
implemented operations and confirmed Core gaps.

The default API base URL is:

http://127.0.0.1:8092/api/v1

RomyCore's native interface does not start a second Core service. The Go
Core service remains part of RomyCore's system-services stack and is managed
through the system service lifecycle.

## Build

Requirements:

- CMake 3.21 or newer.
- A C++17 compiler.
- Qt 6.4 or newer with the Core, Gui, Network and Widgets components.

Build with the system Qt installation:

```sh
cmake -S manager -B build/manager -DCMAKE_BUILD_TYPE=Release
cmake --build build/manager --parallel
```

Run:

```sh
./build/manager/romy-manager
```

## Tests

Qt Test is needed only when building the optional unit-test target:

```sh
cmake -S manager -B build/manager-tests \
  -DCMAKE_BUILD_TYPE=Debug \
  -DROMY_MANAGER_BUILD_TESTS=ON
cmake --build build/manager-tests --parallel
ctest --test-dir build/manager-tests --output-on-failure
```

The application uses a consistent charcoal, gunmetal and dark-violet palette.
Home, Create, Knowledge and Projects remain the primary destinations. Network,
storage and system administration are grouped together under System.
