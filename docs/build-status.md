# Romy backend foundation — build status

Current development bundle: v12.5 physical model-store discovery, integrity-checked Ollama migration tooling and Gentoo provider-lock patch, building on v12.4 route normalization and v12.3 resilient tiny-model routing.

Status date: 2026-12-06

## Implemented and checked

- Go application core with loopback-only default binding and a versioned HTTP API.
- XDG-based configuration/state/data defaults and `~/` path expansion.
- Provider adapter registry and provider-neutral model lifecycle contract; Ollama is the only adapter currently implemented.
- Generic backend registration validation requires an adapter registered in this Romy build; a build without Ollama does not implicitly probe or register Ollama endpoints.
- Live provider-neutral model catalogue. Exact digest+format artifacts can be represented across providers while preserving each installation's provider, backend and native model ID. Digestless inventories remain backend-scoped to avoid guessing identity.
- User-configurable model storage root and provider-specific store registrations; provider-native/external paths can be registered separately.
- Read-only model-store diagnostics and directory preparation requiring explicit approval. Settings updates and store-registration removal never move or delete files.
- API-only `romyctl` commands for providers, model catalogue, model-storage settings/diagnostics/preparation, backend lifecycle, provider runtime management, model lifecycle, assignments and jobs.
- Core-owned child-process supervision for explicitly managed local Ollama runtimes: managed/external ownership, single-user/system mode configuration, start/stop/status, API readiness checks, explicit model-store environment, auto-start and orderly Core shutdown. Existing backends remain external by default; managed processes run in a dedicated process group.
- User-approved model pulls and deletion. Shared-store mutations use one cancellable per-store lock (in-process plus persistent advisory lock under Core state), duplicate installs are rejected by physical store identity across backend IDs, install/delete/assignment operations coordinate on that lock, and successful mutations are verified through all configured store consumers.
- Function assignments check provider-advertised modalities and installed model inventory. Assignment writes coordinate with deletion through the same store lock. Recommended provider metadata is advisory rather than a permanent provider allow-list.
- Tiny-model task router: selects an installed small local text model, passes live endpoint/model/runtime/resource candidates to it, requests a closed JSON Schema response, retries malformed explicit-task plans with a compact endpoint/model prompt, and transparently falls back to deterministic resource ranking only for explicit supported capabilities. Every step is still validated against registered capabilities, reachable endpoints, provider modalities and installed models. Exposed via HTTP and `romyctl router plan`; proposal-only, no workflow execution yet.
- XDG defaults are used for new installs. Detected mounts are advisory and are never silently assigned to a storage role.
- Persistent configuration and job history, plus Linux hardware discovery with per-device DRM render-node mapping through sysfs. Local Ollama probes additionally attempt process-to-PCI-device correlation using NVIDIA per-process telemetry and Linux DRM fdinfo; Vulkan device type is used for conservative integrated/discrete classification.

## Romy Manager foundation and administration screens (2026-12-06)

- Added a separate C++17/Qt 6 Widgets + Network CMake application under `manager/`; the existing Go Core and Go module remain unchanged.
- The client persists its API base URL, verifies the `romy-core` service identity and displays API version and check time.
- The Overview fetches hardware inventory, backend registrations, runtime status and recent jobs.
- The Backends page uses the existing Core API to list, add, edit, remove and probe registered endpoints. Provider choices are driven by the adapters Core reports as available.
- The Storage page edits named application paths and shows Core-owned mount, filesystem, capacity, available-space and write-access diagnostics.
- The Model storage page retains one configurable top-level model root and displays provider-store registrations/suggestions and physical-store discovery beneath that root. Directory preparation requires explicit confirmation.
- The Assignments page lists Core capabilities and current assignments, selects installed models from enabled backends, and assigns or clears models through the existing Core validation API.
- The Models page displays installed inventory by backend and the unified provider-neutral catalogue, searches the existing Ollama Library endpoint, and submits explicitly approved installs/removals through Core.
- Model installation jobs show persisted status, progress, transfer amounts and messages; active pulls can be cancelled through Core. Shared-store coordination and assigned-model protection remain Core-owned.
- The independent Knowledge Library page documents the separate storage/API owner; it does not write the deprecated Core migration path. Python runtime-root configuration remains unavailable until Runtime Manager exposes that setting.
- Extended the API client for encoded query parameters and added a query-encoding unit test. The unit-test target remains optional.
- No Go Core endpoint changes were needed; Manager uses operations already present in the versioned API.
- The initial Manager foundation and first administration screens were built and tested on ZN2 Gentoo. The Models screen still requires a fresh build and interaction check on ZN2 Gentoo.
- GitHub Actions Qt 6 workflow passed configure, build and CTest on Ubuntu 24.04 at Manager commit `3b69ca4`.

## Automated validation completed

Commands run successfully in the development build environment for v12.5:

```sh
gofmt -w $(find . -name '*.go' -type f)
go test ./...
go vet ./...
go test -race ./...
go build -o romy-core ./cmd/romy
go build -o romyctl ./cmd/romyctl
go build -o romy-store-migrate ./cmd/romy-store-migrate
```

The OpenAPI 3.1 YAML parses successfully and includes the model-storage, provider, unified catalogue, provider-runtime lifecycle, task-routing and runtime-identity endpoints. Automated tests exercise shared-store serialization across backend IDs, persistent locks across Core coordinator instances sharing a state directory, duplicate pull prevention by store, cross-consumer verification, assignment/deletion coordination, structured Ollama router output, malformed-output recovery, explicit-intent fallback and tiny-model route proposal validation. Existing runtime tests continue to cover process readiness, stop, external-process non-adoption, API ownership defaults and unsafe environment rejection.

## ZN2 provider-lock validation (2026-12-06)

- The tested Ollama 0.40.18 directory-inode patch was installed first as a Portage user patch under `/etc/portage/patches/sci-ml/ollama-0.40.18/`, built with `--buildpkgonly`, and installed from the resulting binary package. The exact patch is now included in `romycore/sci-ml/romy-ollama`; the renamed ebuild has not yet had a fresh Portage build validation from the imported repository.
- The production endpoints 11434, 11435 and 11436 are managed by the single `romy.service` under `romycore:romycore`. All three resolve to `/srv/models/providers/ollama/models` with filesystem device 43 and inode 261, and all three advertise `flock-directory-v1`.
- A held external directory-inode `flock` blocked `/api/pull` on all three endpoints (3/3). A second test covered `/api/push`, `/api/create`, `/api/blobs/<digest>`, `/api/copy` and `/api/delete` on each endpoint (15/15). Test requests intentionally used invalid/incomplete payloads and returned HTTP 400 after lock release; no model changes were made. These tests validate middleware acquisition/serialization, not successful mutations or startup-maintenance contention.
- The external v10 test endpoint 11437 remains external by design. Its lock was not verified by v12.5 discovery; because it maps to the same store, it remains an unverified external writer and a blocker for any claim of store-wide protection or migration execution while active.
- Romy discovery was updated to recognize `flock-directory-v1` while retaining recognition of the older `flock-v1` marker. The current migration utility locks the destination directory inode; the older lock-file protocol is a distinct lock object and must not be mixed with the directory-inode protocol on one shared store.

## Explicitly not complete

- Romy Manager now has Overview, Backends and Storage screens. The Backends page performs CRUD/probe operations through Core; Storage edits application paths and the model root and displays Core diagnostics/discovery. Model-inventory lifecycle, capability assignment, runtime administration, repeatable subsystem tests, structured logs, backup/restore and the independent Knowledge Library settings integration remain incomplete. The new administration screens still need a fresh build and interaction check on the ZN2 Gentoo host. Romy Studio's browser-based creative interface is also not implemented.
- No general workflow engine for research/media/UE5/Godot/ComfyUI/Blender/FFmpeg jobs.
- Execution verification is conservative and Linux/local-Ollama only. It requires visible provider process ancestry, device telemetry and an unambiguous Vulkan-to-PCI identity match. Attribution is backend-process-level rather than per-model. CPU-only verification, remote endpoints, other providers, full Vulkan PCI-bus correlation, scheduling and guided BIOS/kernel remediation remain incomplete. It has passed local automated tests but still requires validation on the target workstation.
- The existing runtime supervisor supports explicitly managed local Ollama child processes only. v12 provisions the `romycore:romycore` identity and one Core systemd unit; reattaching to provider processes after an unclean Core crash and runtime adapters beyond Ollama remain unimplemented. The three ZN2 Ollama backends are migrated as managed registrations in that Core, not as separate systemd units.
- v12.5 discovers live local Ollama listener environments and groups endpoints by filesystem identity. Where procfs access is restricted, it reports configured mappings as assumptions instead of treating them as verified.
- Core-level locks cover Romy-managed jobs. The Gentoo Ollama 0.40.18 directory-inode provider-lock patch is active on the three ZN2 production endpoints through the tested Portage user-patch build; all three advertise `X-Romy-Model-Store-Lock: flock-directory-v1` and discovery reports `verified`. The exact patch and checksum are recorded in `packaging/gentoo/OLLAMA-MODEL-STORE-LOCK.md` and the patch is included in the `romycore` `sci-ml/romy-ollama` ebuild. Fresh Portage resolution/build validation of the renamed atom remains pending.
- No ComfyUI, llama.cpp, vLLM, LocalAI, InvokeAI, Diffusers, TTS or other non-Ollama adapter implementation. The router reports those as missing integrations instead of inventing an executable route.
- No end-to-end chat workflow execution yet. Router plans are read-only proposals, require approval and do not create workflow jobs; the final single chat interface and durable pipeline engine are still required.
- The source includes a read-only Ollama migration planner and an explicit SHA-256 verified copy command. The migration utility now locks the destination directory inode, matching the current `flock-directory-v1` provider implementation; `go test ./internal/storage -count=1` passed, including the directory-lock interoperability test, and the updated standalone utility built successfully on ZN2. The actual ZN2 legacy-store copy has not been executed; the tool requires a clean preflight and no live Ollama process using either store. It preserves the source and supports resuming partial copies. General scheduled backup/snapshot management is not implemented.
- No safe archive staging/copy/cleanup executor yet.
- The Ollama Library search adapter is best-effort HTML parsing, not a stable catalog API.
- No generic credential-vault adapter has been added.
- The independent Knowledge Library and portable Knowledge Intake applications are architecture-defined but not yet implemented.
- Reproducible Gentoo packaging remains incomplete: validate the imported `romycore` provider/virtual ebuilds with Portage, then build the future `romy-9999` application ebuild and `romy-meta-9999` aggregate package after the full source import. The application and meta ebuilds are not yet present.

## v12.5 store-integrity commands

Read-only discovery:

```sh
romyctl --api http://127.0.0.1:8092 model-storage discover
```

Dry-run comparison of the old 76 GB store and authoritative SSD store (root is needed to inspect every service process and source manifest):

```sh
sudo ./romy-store-migrate plan \
  --source /var/lib/ollama/.ollama/models \
  --destination /srv/models/providers/ollama/models
```

The copy operation requires a separate explicit maintenance decision and `--execute`; it refuses to run while any Ollama server uses either store. It does not stop or remove any service and never deletes the source. See [`ollama-store-migration.md`](ollama-store-migration.md).

## Preservation

This document records the v12.5 development baseline and the ZN2 validation state as of 2026-12-06. The repository import is a separate source-control migration: the application source belongs in `romy`, Gentoo package definitions belong in `romycore`, and machine-specific runtime facts remain validation context rather than portable defaults. The existing Ollama services and model store are not modified by the source import.


## Design clarification — resource ownership and request-time operation (2026-12-07)

This file is a factual snapshot of the v12.5 implementation as of 2026-12-06.
Its managed-only external-backend restrictions describe that implementation;
they are not the accepted final design for Romy's resource inventory.

Romy's accepted design uses four protection levels: Level 1 directly managed
by Romy; Level 2 managed through an adapter; Level 3 detected and utilized
without Romy owning installation/lifecycle; Level 4 catalogued/unsupported.
The inventory includes resources at all levels. An external process owner does
not automatically prohibit safe inventory or use through an authorized API,
CLI or library interface.

Romy is the full backend manager for the selected AI ecosystem. On request she
selects and operates suitable models, applications, runtimes, utilities and
assets through Core rather than relying on a fixed provider/model menu. She
validates each model against the actual pipeline requirements and marks a
pipeline unavailable for that model when a required stage is incompatible,
recording the reason and evidence. Lifecycle mutations remain constrained by
the resource's protection level and operation-specific authorization.

The current provider/Core implementation still excludes external registrations
from normal probing, model inventory, routing and assignment, and the current
router is proposal-only. Those are outstanding implementation gaps, not
design rules. The authoritative design is recorded in
`docs/project-governance.md`, `docs/architecture-status.md`,
`docs/ai-ecosystem-api-scope.md` and `docs/connector-api-foundation.md`.

## Connector API / Level 3 Core increment — 2026-12-07

- The common `inference.generate` v1 request/response contract is versioned,
  registered against its operation ID and validated at connector dispatch.
- Configured, enabled external Ollama and llama.cpp endpoints support
  read-only model inventory through the existing provider or connector
  inventory interface. Their results enter the existing unified catalogue.
- Configured, enabled external endpoints can execute the implemented typed
  `inference.generate` operation through Core without Romy taking lifecycle
  ownership.
- External process/device diagnostics, model-store/process discovery,
  install/delete, assignments and the legacy internal task-router candidate
  path remain owner-gated. The endpoint registry and broader connector-backed
  routing are still pending.
- `gofmt`, `git diff --check` and `go test ./...` passed on the isolated
  `feature/connector-api-foundation` worktree. The full suite reported
  18 package results. No commit or push was performed.

## Connector API / inference.chat increment — 2026-12-07

- Added the versioned `inference.chat` v1 common request/response contract.
  The contract is synchronous and text-only, with ordered `system`, `user`
  and `assistant` messages plus the shared sampling fields.
- Registered the Ollama `POST /api/chat` mapping and llama.cpp
  `POST /v1/chat/completions` mapping in the existing endpoint translation
  registry. Both adapters send `stream: false` and return one normalized
  assistant message with completion state and optional token usage.
- Exposed `POST /api/v1/connectors/{id}/inference/chat` through Core and
  `romyctl connectors chat` through that same Core API. The OpenAPI contract
  and connector handoff document were updated.
- Enabled, configured external Ollama and llama.cpp instances are covered by
  Core REST tests and can execute this implemented operation without Romy
  taking process, model-store or lifecycle ownership.
- The v1 contract intentionally excludes streaming, tool calls and tool-role
  messages, image/audio content, structured output and native extension fields.
- Automated coverage includes common schema validation, both request/response
  translations, native adapter execution, external Level 3 HTTP API execution
  and the CLI request path.
- **GitHub Actions Go tests: PASS** on workbench commit
  `a40fc84e30d439674fa09d0a10ef589272f16dbe` (run #7). This is the full
  repository `go test ./...` workflow. ZN2/Gentoo-local validation of this
  new chat increment remains pending.
- Production `romy` remains at its pre-workbench baseline commit
  `81cd68dbc8dac3c2c9da8a68332a26e0313a0c61`; no production repository was
  changed.

## Connector API / health & capability observation increment — 2026-12-10

- Added Core-owned in-memory connector runtime observations (`internal/connectors/observations.go`), optional `HealthCheckAdapter` (`internal/connectors/health.go`), and the `version-response-as-connectivity` response transform (`internal/connectors/translations.go`).
- Implemented safe read-only health/version checks for Ollama (`GET /api/version`, reporting `readiness: "not_reported"` and `connector.health: detected`) and llama.cpp (`GET /health`, distinguishing `ready`, `loading`, and `unreachable`).
- Exposed `POST /api/v1/connectors/{id}/health` and `romyctl connectors health <id>` for enabled managed and external (Level 3) connectors without transferring lifecycle ownership.
- Updated passive `GET /api/v1/connectors`, `GET /api/v1/connectors/{id}`, and `GET /api/v1/connectors/{id}/capabilities` views to surface recorded observations without triggering outbound probes, and cleared stale observations on backend update/removal.
- Recorded passive `verified` capability evidence on successful `inference.generate`, `inference.chat`, and `resource.models.list` operations.
- Local workbench validation: `gofmt` (clean on all touched files), `git diff --check`, `go test -count=1 -race ./...` (all 18 packages pass), `go vet ./...`, Go binary builds (`romy-core`, `romyctl`, `romy-store-migrate`), `api/openapi.yaml` YAML parse, and C++/Qt 6 `manager/` build + `ctest` (1/1 passed). Live ZN2 endpoint smoke testing and production `romy` consolidation remain pending.

## Romy-Face browser interface foundation — 2026-12-10

- Added modular, TypeScript-ready (`// @ts-check` JSDoc + `web/tsconfig.json`) Romy-Face browser UI under `web/` (`embed.go`, `index.html`, `styles.css`, `favicon.svg`, `src/{types,api,ui,app}.js`), embedded directly into `romy-core` via Go `embed.FS` and served at `http://127.0.0.1:8092/` without requiring npm builds during Gentoo installation.
- Strictly an API client of `/api/v1/...` (zero duplicate Core logic, zero native provider URLs; unknown `/api/...` routes continue returning JSON 404).
- Exposes five read/execute views wired to Core APIs: Studio (selectable pipelines + auto/manual model routing), Available Models (read-only unified catalogue with Studio handoff), Availability (read-only configured connectors + declared vs. observed capability matrix), Task Router preview (`POST /api/v1/router/plan`), and Activity (read-only hardware/runtime/job status). Zero configuration or admin mutations live in Romy-Face.
- Moved local service discovery (`GET /api/v1/connectors/discover`), one-click External L3 connection, and Connector Health checks (`POST /api/v1/connectors/{id}/health`) into Romy-Manager's Backends tab (`manager/src/main_window.{h,cpp}`), preserving the strict boundary between Romy-Manager (configuration/admin) and Romy-Face (user-facing Studio).
- Added selectable Romy pipelines with live model/connector suitability evaluation and automatic or manual routing (`GET /api/v1/pipelines`, `POST /api/v1/pipelines/execute`), marking embedding-only models and unimplemented connectors (image/speech/embeddings) unavailable with explicit reasons.
- Local workbench validation: `go test -count=1 -race ./...` (all 19 packages pass), `go vet ./...`, Go binary builds, `api/openapi.yaml` YAML parse, `node --check web/src/*.js`, and C++/Qt 6 `manager/` build + `ctest` (1/1 passed). Live interaction against ZN2 Ollama/llama.cpp endpoints remains ready for owner testing.
