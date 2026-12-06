# Romy Manager

Romy Manager is the native desktop administration and maintenance client for
Romy Core. It is a separate C++/Qt 6 application and communicates with the
existing Go Core through its versioned HTTP API.

Manager is a client, not another backend. It must not duplicate Core business
logic, directly edit Core-owned configuration or model-store files, or start
provider processes independently.

## Current implementation

The initial application foundation provides:

- A native Qt Widgets application.
- A configurable Core API base URL, persisted with Qt application settings.
- A read-only connection check using `GET /api/v1/health`.
- Display of the Core service identity, API version and health-check time.
- A read-only Overview populated from Core hardware, backend, runtime and recent-job endpoints.
- A small unit test for versioned API URL construction.

The current Overview uses read-only Core requests for hardware inventory,
backend registrations, runtime status and recent jobs. Administrative
configuration pages, model lifecycle controls, subsystem tests, structured
logs and backup/restore workflows are not implemented yet. They will be
added against existing Core API operations. Where a required user workflow
has no corresponding Core operation, the API and Go service will be extended
before the Manager UI exposes it.

See [`docs/manager-architecture.md`](../docs/manager-architecture.md) for
the product boundary and [`docs/manager-api-map.md`](../docs/manager-api-map.md)
for the inspected API surface and confirmed Core gaps.

The default API base URL is:

`http://127.0.0.1:8092/api/v1`

Manager does not start Core automatically. Core remains an independently
managed service.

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

The application uses the desktop's configured Qt style and palette. It does
not bundle Qt or impose a separate visual theme.
