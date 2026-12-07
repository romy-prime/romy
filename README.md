# Romy unified application core — v12.5

Release version: `12.5`. See [`CHANGELOG-v12.5.md`](CHANGELOG-v12.5.md) for this release. v12.5 builds on the v12 system installation, the v11.1 Go Core runtime manager and the v12.4 task-router normalization; it preserves configuration schema 4 and the existing ZN2 migration.

This repository is the first isolated backend rebuild of Romy. It is a development foundation, not yet a full replacement for the existing Romy-Face installation. The original source archive is not modified by this project.


## Project design authority

The project-wide rules for following the documented design, handling missing or conflicting information, and obtaining agreement before any change in direction are defined in [docs/project-governance.md](docs/project-governance.md). They apply to every Romy subsystem and repository task.

## Current scope

- Go HTTP service with loopback-only default binding.
- Persistent, versioned configuration under XDG configuration paths.
- Persistent job history under XDG state paths, including user cancellation for active model pulls and per-layer aggregate download progress.
- Provider adapter registry and provider-neutral model lifecycle contract; Ollama is the first implemented adapter.
- Live model catalogue built only from Romy-managed provider inventories; it deduplicates exact artifacts (matching digest and format) while retaining every managed provider/backend installation reference.
- Configurable top-level model-storage root, managed provider-store registrations, read-only diagnostics, filesystem-object store identity, managed-runtime store discovery and explicitly approved directory preparation.
- `romyctl`, an API-only command-line client for providers, model catalogue, model-storage settings, backend lifecycle, runtime management, model lifecycle, capability assignments and jobs.
- Provider runtime ownership and supervision: explicit managed/external registrations, single-user/system modes, local Ollama start/stop/status, readiness checks, auto-start and Core shutdown cleanup.
- User approval required for model downloads and deletion through Romy-managed runtimes only; Core coordinates managed shared-store mutations using a cancellable per-store exclusive lock, persistent advisory locks for Core processes sharing state, duplicate-pull prevention and managed-consumer inventory checks. v12.5 adds managed-store discovery and a hash-verified, resumable whole-store Ollama migration utility that never deletes the source.
- Current task-router proof: proposes pipelines from the live Core capabilities, Romy-managed endpoints, managed model inventories and runtime state. It is proposal-only in this build and does not yet include Level 3 external resources; that is an implementation gap, not the target resource policy.
- Legacy configuration can be imported. In the current v12.5 implementation, external Ollama registrations are recorded but the existing backend-specific probe, model-inventory, routing and assignment paths do not yet use them. This is an implementation gap, not an awareness-only target policy: Romy's agreed connector/resource design inventories resources across the accepted Level 1–4 protection levels and uses available external interfaces when supported, verified and permitted, without taking ownership of their process or storage lifecycle.
- Linux CPU/GPU/runtime inventory, with DRM render nodes mapped individually to PCI devices; probes correlate process activity only for Romy-managed local Ollama runtimes using DRM fdinfo, NVIDIA telemetry and Vulkan device identities.
- Configurable storage locations for fast workspace, render staging, Projects, document intake and optional asset archive. Storage discovery is advisory: new installations use per-user XDG defaults and never silently claim a detected mount.
- Read-only storage diagnostics for path existence, nearest existing parent, write access, mount, filesystem and free space.

## Command-line model manager

Build the core service and CLI:

```sh
go build -o romy-core ./cmd/romy
go build -o romyctl ./cmd/romyctl
go build -o romy-store-migrate ./cmd/romy-store-migrate
```

With Romy Core running, point the CLI at it:

```sh
export ROMY_API_BASE_URL=http://127.0.0.1:18092
romyctl health
romyctl backends list
romyctl runtime status
romyctl models list
romyctl capabilities list
romyctl assignments list
```

Model installation and deletion require explicit `--yes` approval. See [`docs/cli-model-manager.md`](docs/cli-model-manager.md) for model commands and [`docs/runtime-management.md`](docs/runtime-management.md) for provider lifecycle commands and current limitations. RomyCore is Romy's local system application: the system-services stack, manager and controller, with a native C++/Qt 6 interface for configuration, administration, maintenance and diagnostics. The existing Go Core service provides the local operations/API used by that interface and `romyctl`; it is an internal service layer, not a separate product. Romy-Face is the browser interface and uses the same Core operations. Romy-Know, Romy-Think, Romy-Learn and Romy-Speak are distinct Romy components; their integrations and capabilities must be reported according to their actual implementation status. Gentoo systemd installation uses the `romycore:romycore` service identity and the single `romy.service` unit; see [`docs/systemd-installation.md`](docs/systemd-installation.md).

## API contract

The versioned HTTP API is defined in [`api/openapi.yaml`](api/openapi.yaml). RomyCore's native interface and Romy-Face must use this contract rather than invent route names, capability IDs or request fields.

The agreed ecosystem/resource model and request-time compatibility rules are documented in [`docs/ai-ecosystem-api-scope.md`](docs/ai-ecosystem-api-scope.md), [`docs/connector-api-foundation.md`](docs/connector-api-foundation.md) and [`docs/model-manager.md`](docs/model-manager.md). The single project rulebook is [`docs/project-governance.md`](docs/project-governance.md); the project's current work order is the Implementation order in [`docs/architecture-status.md`](docs/architecture-status.md).

## RomyCore native interface

The native C++/Qt 6 system interface is implemented as a separate CMake project under [`manager/`](manager/). It is the local system-application interface for RomyCore, not a separate product or competing backend. It uses the Go Core service operations for configuration, resource/backend administration, maintenance and diagnostics. The current screens expose only operations actually implemented by Core. See [`manager/README.md`](manager/README.md), [`docs/manager-architecture.md`](docs/manager-architecture.md) and [`docs/manager-api-map.md`](docs/manager-api-map.md). Romy-Face is the browser interface.

## Build

Requires Go 1.23 or newer:

```sh
go test ./...
go vet ./...
go build -o romy-core ./cmd/romy
```

## Run locally

```sh
./romy-core
```

The default listener is `127.0.0.1:8092`. It deliberately refuses a non-loopback bind unless `ROMY_ALLOW_REMOTE=1` is explicitly set.

Useful environment overrides:

- `ROMY_CONFIG_DIR`: configuration directory (default `$XDG_CONFIG_HOME/romy` or `~/.config/romy`).
- `ROMY_CONFIG_FILE`: complete configuration filename override.
- `ROMY_STATE_DIR`: state directory (default `$XDG_STATE_HOME/romy` or `~/.local/state/romy`).
- `ROMY_JOBS_FILE`: complete job-history filename override.
- `ROMY_DATA_DIR`: data directory used for default app/project paths (default `$XDG_DATA_HOME/romy` or `~/.local/share/romy`).
- `ROMY_MODEL_STORAGE_ROOT`: explicit initial model-storage root override; otherwise `$XDG_DATA_HOME/romy/models` or `~/.local/share/romy/models` is used.
- `ROMY_FAST_STORAGE_ROOT`: explicit fast-storage root override; otherwise the portable XDG workspace default is used. Discovering a mount does not automatically assign it.
- `ROMY_KNOWLEDGE_BASE_DIR`: explicit legacy/migration Knowledge Library path suggestion; the independent Knowledge Library will own its data root.
- `ROMY_ASSET_ARCHIVE_DIR`: optional archive path suggestion; remains disabled until the user enables it.
- `ROMY_LISTEN_ADDR`: listen address (default `127.0.0.1:8092`).
- `ROMY_LEGACY_SETTINGS`: explicit path to the old `studio_settings.json` to import once when no backends are configured.
- `ROMY_LEGACY_KB_BASES_DIR`: optional explicit legacy Knowledge Library migration-discovery candidate; Romy does not own that store.

The application resolves `~/` using the account running the service. Storage settings are persisted as absolute paths after normalization. Romy-managed providers run under the Core identity. See [`docs/runtime-service-identity.md`](docs/runtime-service-identity.md) and [`docs/runtime-management.md`](docs/runtime-management.md) for the lifecycle and single-user/system mode contract.

## Knowledge Library boundary

The Knowledge Library is designed as a separate, independently installable local service with its own database, source ingestion, persistent jobs, search indexes, API, CLI and administration UI. Romy will be an API client, and other AI applications will be able to use the same library. See [`docs/knowledge-library-architecture.md`](docs/knowledge-library-architecture.md).

## Storage APIs

- `GET /api/v1/settings/storage`
- `PUT /api/v1/settings/storage`
- `GET /api/v1/settings/storage/diagnostics`
- `GET /api/v1/settings/model-storage`
- `PUT /api/v1/settings/model-storage`
- `GET /api/v1/settings/model-storage/diagnostics`
- `GET /api/v1/settings/model-storage/discovery` (read-only endpoint-to-physical-store mapping and Gentoo provider-lock status)
- `POST /api/v1/settings/model-storage/prepare` (`approved: true` required)
- `DELETE /api/v1/settings/model-storage/stores/{id}` (removes registration only; never deletes files)

Saving path settings does not move existing content or create directories. Model-store diagnostics and endpoint discovery are read-only; directory preparation requires explicit approval. The standalone `romy-store-migrate` command provides a read-only plan and an explicitly approved, hash-verified copy operation; it never deletes the source store.

## Runtime management API

- `GET /api/v1/runtime`
- `GET /api/v1/runtime/settings`
- `PUT /api/v1/runtime/settings`
- `POST /api/v1/runtime/providers`
- `POST /api/v1/runtime/providers/{id}/start`
- `POST /api/v1/runtime/providers/{id}/stop`
- `DELETE /api/v1/runtime/providers/{id}`

Existing provider runtime registrations are external by default as a **process-lifecycle ownership** setting. In the current v12.5 provider implementation, external registrations are not probed, inventoried, routed or assigned; Romy-managed local Ollama instances are the only provider lifecycle targets. That is a current implementation limitation, not the wider connector design. Romy's accepted target uses four protection levels: Level 1 directly managed; Level 2 managed through an adapter; Level 3 detected and utilized without lifecycle ownership; Level 4 catalogued/unsupported. An external lifecycle owner does not automatically prohibit use of an available, authorized connector interface. See [`docs/runtime-management.md`](docs/runtime-management.md), [`docs/ai-ecosystem-api-scope.md`](docs/ai-ecosystem-api-scope.md) and [`docs/connector-api-foundation.md`](docs/connector-api-foundation.md).

## Model/provider API

- `GET /api/v1/providers`
- `GET /api/v1/models/catalog` (provider-neutral inventory snapshot; exact digest+format matches are grouped, provider-specific installation references are retained)
- `POST /api/v1/router/plan` (small local model proposes a pipeline; Core validates the proposal; no execution is started)
- `GET /api/v1/backends`
- `POST /api/v1/backends`
- `PUT /api/v1/backends/{id}`
- `DELETE /api/v1/backends/{id}`
- `GET /api/v1/backends/{id}/probe` (managed runtimes only; external returns 409)
- `GET /api/v1/backends/{id}/models` (managed runtimes only; external returns 409)
- `POST /api/v1/backends/{id}/models/install` (`approved: true` required)
- `POST /api/v1/backends/{id}/models/delete` (`approved: true` required)
- `GET /api/v1/models/assignments`
- `PUT /api/v1/models/assignments/{capability}`
- `DELETE /api/v1/models/assignments/{capability}`
- `GET /api/v1/jobs`
- `GET /api/v1/jobs/{id}`
- `POST /api/v1/jobs/{id}/cancel` (currently supported for active model pulls)

Provider adapters own provider-specific model installation and native store layout. The current provider/model APIs resolve and mutate only stores used by explicitly managed runtimes; external backend services are not queried or treated as store consumers in this build. The wider target is for Romy to inventory and use authorized connector interfaces across the accepted protection levels while keeping process/store lifecycle ownership separate. Romy selects models and resources dynamically for the requested pipeline and marks a pipeline unavailable for a model when verified compatibility requirements are not met. The current adapter set contains Ollama only; other provider/resource adapters are not yet implemented. Shared-store coordination protects mutations submitted through this Core. v12.5 includes the tested Ollama 0.40.18 directory-inode provider patch, which is active on the three production ZN2 endpoints and is packaged in the Romy-maintained `sci-ml/romy-ollama` ebuild in the separate `romycore` repository. Fresh Portage resolution/build validation of the renamed provider package and virtual dependencies remains pending. The internal router is proposal-only and the single-window chat UI/workflow executor remain future work.

## Current limitations

For the Gentoo systemd deployment identity and unit, see [`docs/systemd-installation.md`](docs/systemd-installation.md). See [`docs/architecture-status.md`](docs/architecture-status.md), [`docs/storage-and-installation.md`](docs/storage-and-installation.md), [`docs/model-storage-architecture.md`](docs/model-storage-architecture.md), and [`docs/build-status.md`](docs/build-status.md). In particular, the TypeScript interface, non-Ollama runtime/process adapters and package-managed application integration, additional provider adapters, ComfyUI/TTS integration, end-to-end media orchestration, advanced hardware remediation, safe archive staging, independent Knowledge Library, and Gentoo ebuild are not complete.
