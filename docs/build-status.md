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
- The external v10 test endpoint 11437 remains outside Romy's ownership and operations. Romy does not query or inspect it. A store shared with that external service is not eligible for Romy-owned whole-store migration, and no store-wide protection claim applies to it.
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

The current provider/Core implementation excludes non-owned registrations
from probing, model inventory, connector execution, routing and assignment by
design. The Manage-only passive-discovery/import workflow remains future work.
The authoritative resource boundary is recorded in
`docs/project-governance.md`, `docs/architecture-status.md`,
`docs/ai-ecosystem-api-scope.md` and `docs/connector-api-foundation.md`.

## Historical connector API / external integration increment — 2026-12-07 (superseded)

> **Historical record:** The external inventory and API-execution behavior
> described in this section was implemented before the owner's 2026-12-08
> full-lifecycle directive. It is not current policy and has been removed from
> the active implementation. See the owner-boundary correction below.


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

## Historical connector API / inference.chat increment — 2026-12-07 (superseded)

> **Historical record:** External chat execution described below has been
> disabled under the owner's 2026-12-08 directive. Current tests assert that
> non-owned endpoints receive no requests.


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
  `a40fc84e30d439674fa09d0a10ef589272f16dbe` (run #7); follow-up run #8
  on the documentation head also passed. Both run the full repository
  `go test ./...` workflow.
- **ZN2 Gentoo validation: PASS** after pulling workbench head
  `23e7018b8876d42beeda5c0c43c97eacf3bf3185`: `gofmt`, `git diff --check`
  and `go test ./...` all completed successfully. Seven local working-tree
  modifications remain from the formatting pass; they were not committed.
- Production `romy` remains at its pre-workbench baseline commit
  `81cd68dbc8dac3c2c9da8a68332a26e0313a0c61`; no production repository was
  changed.

## Owner lifecycle-boundary correction — 2026-12-08

Romy is self-contained and may interact with or use only resources she owns
across their entire lifecycle. Non-owned local resources are observation-only:
presence and basic identifying metadata. Discovery creates an opportunity to
offer; it does not create permission to act. Import offers belong in Manage,
not the conversational Face interface. The user chooses whether to decline,
import and leave the original in place, or import and remove the original
after successful verification of the Romy-owned copy.

Implementation corrections on `feature/connector-api-foundation`:

- `bd1c3a6289cfabf8c1724c28776ec37ce103c1b0`: connector execution, provider
  model inventory and catalogue paths reject non-owned registrations; external
  inventory and inference are not queried.
- `ebe0728c17cf47b9aaf3e8ef220875a56a8f4fab`: runtime startup checks local
  port occupancy without sending a request to an existing listener.
- `94af541a646af585bc38e09d7ca3727134b66e80`: removed system-wide Ollama
  process/environment scanning from store migration. The migration utility
  no longer inspects non-owned processes.
- Tests were rewritten to assert zero requests to external Ollama/llama.cpp
  endpoints and no process inspection in migration.

**Automated validation:** GitHub Actions workflow `Go tests`, run **#13**,
completed successfully on commit `94af541a646af585bc38e09d7ca3727134b66e80`.

## Health observations, passive discovery, pipelines & Romy-Face — 2026-12-10

- Added Core-owned in-memory connector runtime observations (`internal/connectors/observations.go`), optional `HealthCheckAdapter` (`internal/connectors/health.go`), and the `version-response-as-connectivity` response transform (`internal/connectors/translations.go`).
- Exposed `POST /api/v1/connectors/{id}/health` and `romyctl connectors health <id>` strictly for enabled **Romy-managed** runtimes; non-owned external registrations are rejected with `409 Conflict` without outbound requests.
- Added strictly passive local observation (`GET /api/v1/connectors/discover`, reading Linux `/proc/net/tcp` + `/proc/net/tcp6` and installed binaries on `PATH` with zero HTTP probes to non-owned ports), surfaced in RomyCore's native Qt 6 interface (`manager/`) alongside managed connector health checks.
- Added selectable Romy pipelines with live model/connector suitability evaluation and automatic or manual routing across Romy-managed connectors (`GET /api/v1/pipelines`, `POST /api/v1/pipelines/execute`), explicitly marking external registrations, embedding-only models, and unimplemented connectors unavailable with reasons.
- Added modular, TypeScript-ready (`// @ts-check` + `web/tsconfig.json`) **Romy-Face** browser interface under `web/`, embedded into `romy-core` via Go `embed.FS` and served at `/` strictly as a read/execute client of `/api/v1/...` (zero admin/config mutations).
- Consolidated into `romy-prime/romy` `main` with full `go test -count=1 -race ./...`, `go vet ./...`, JS syntax checks, OpenAPI YAML parse, and Qt 6 `manager/` build + `ctest`.

## Live SSE streaming for inference & pipelines — 2026-12-10 (workbench)

- Added connector-neutral streaming contract (`StreamEvent`, `StreamCallback`, `StreamingAdapter`, and `(*ExecutionRegistry).ExecuteStream` in `internal/connectors/streaming.go`).
- Implemented native streaming adapters (`internal/connectors/native/stream_adapters.go`) for Ollama (NDJSON `POST /api/chat` and `POST /api/generate` with `stream: true`) and llama.cpp (OpenAI-compatible SSE `POST /v1/chat/completions` and `POST /v1/completions` with `stream: true`).
- Wired managed-only streaming into Core (`internal/app/streaming.go`: `ExecuteConnectorStream`, `GenerateChatStream`, `GenerateTextStream`, `PreparePipelineStream`), strictly enforcing `requireManagedBackend` with zero outbound requests to external registrations and recording passive `verified` observations on completion.
- Exposed SSE endpoints in Core HTTP API (`internal/httpapi/server.go`) and OpenAPI (`api/openapi.yaml`):
  - `POST /api/v1/connectors/{id}/inference/generate/stream`
  - `POST /api/v1/connectors/{id}/inference/chat/stream`
  - `POST /api/v1/pipelines/execute/stream` (emits `selected`, `delta`, `done`, `error`; pre-stream validation/ownership rejections return JSON errors before SSE headers)
- Updated **Romy-Face** (`web/src/api.js`, `web/src/app.js`, `web/index.html`, `web/styles.css`) with a live `fetch` + `ReadableStream` SSE parser, flicker-free live token streaming into the active assistant message, and a **Stop** button (`AbortController`) that cleanly cancels mid-stream while preserving partial output.
- Validated in `romy-workbench` with `go test -count=1 -race ./...` (all 19 packages), `go vet ./...`, `go build ./cmd/romy`, `node --check web/src/*.js`, `git diff --check`, and `api/openapi.yaml` YAML parse. Live browser smoke test against ZN2 `romy.service` pending consolidation/rebuild.

## Managed `llama.cpp` runtime supervision & GGUF support — 2026-12-10 (workbench)

- Extended Core's runtime supervisor (`internal/runtimes/manager.go`) to supervise explicitly registered Romy-managed `llama.cpp` (`llama-server`) processes alongside Ollama:
  - Enforces loopback-only endpoints, port-occupancy checks without probing external services, `LLAMA_` environment allowlist, and authoritative `--host` / `--port` + `LLAMA_ARG_HOST` / `LLAMA_ARG_PORT` binding (rejecting conflicting overrides).
  - Preflights `-m`/`--model` file and `--models-dir` directory existence before launch and polls `GET /health` through HTTP `503` loading states up to 60s until HTTP `200` ready (with `70s` HTTP timeout on `POST /api/v1/runtime/providers/{id}/start`).
- Added pure-Go GGUF v2/v3 header reader and read-only store scanner (`internal/storage/gguf.go`) extracting model name, architecture, quantization (`general.file_type`), context length, and split-shard launchability (`-00001-of-NNNNN.gguf`) without loading tensor weights.
- Wired managed `llama.cpp` store path resolution (`internal/app/model_store.go`), `suggested_provider_paths["llama.cpp"]`, and read-only `GET /api/v1/settings/model-storage/gguf` (`internal/app/gguf.go`, `internal/httpapi/server.go`, `api/openapi.yaml`), scanning strictly Romy-managed/configured `llama.cpp` directories.
- Extended `romyctl` (`runtime register` with `--model`, `--models-dir`, `--ctx-size`, `--gpu-layers`, `--arg`, provider-aware defaults, and `models gguf`) and `romy-manager` (`manager/src/runtime_page.*` with **Register managed runtime…** and managed GGUF picker).

## ComfyUI connector & image generation pipeline — 2026-12-10 (workbench)

- Added versioned `media.generate` v1 contract (`romy.media.generate.request` / `romy.media.generate.response` in `internal/connectors/media.go` & `inference.go`) supporting common prompt/checkpoint/dimensions/steps/CFG/seed/sampler fields and optional raw ComfyUI workflow overrides.
- Added declarative `comfyui` connector profile (`internal/connectors/profiles/comfyui.json`) and native ComfyUI adapter (`internal/connectors/native/comfyui.go`): `GET /system_stats` health, `GET /object_info/CheckpointLoaderSimple` checkpoint inventory, `POST /prompt` + `/history/{id}` polling + `GET /view` image retrieval + best-effort `POST /interrupt` on cancellation, plus SSE progress streaming.
- Extended Core's runtime supervisor (`internal/runtimes/manager.go`) and `romy-manager` (`manager/src/runtime_page.cpp`) to supervise Romy-managed ComfyUI processes (authoritative `--listen`/`--port` binding, loopback + port-occupancy enforcement, `COMFYUI_`/`PYTORCH_`/`TORCH_`/`HSA_` environment allowlist, and `/system_stats` startup readiness polling).
- Wired `media.image.generate` into Core pipelines (`internal/app/pipelines.go`, `streaming.go`, `connectors.go`), exposed `POST /api/v1/connectors/{id}/media/generate` (`internal/httpapi/server.go`, `api/openapi.yaml`) with managed-only enforcement, and added Studio image-generation controls + inline image gallery with download links in **Romy-Face** (`web/`).

## Manage-only import workflow & verifiable ownership establishment — 2026-12-10 (workbench)

- Added durable ownership ledger and mechanical verification (`internal/ownership/ledger.go`, `internal/ownership/verify.go`), persisted atomically in Core's state directory (`ownership-ledger.json`):
  - Tracks verified `model_artifact`, `model_store`, and `runtime` ownership records with origin provenance (`romy_imported`, `romy_installed`, `romy_store_prepared`, `romy_runtime_registered`, `romy_runtime_attested`), canonical target path, filesystem `dev:inode`, SHA-256 digest, source disposition (`none`, `retained`, `removed_after_verify`), and verification timestamps.
  - Verifies canonical containment inside Romy's configured managed storage roots (rejecting symlinks and root escapes), file size, full SHA-256 re-hash, and safe read-only format headers (GGUF v2/v3 and Safetensors JSON header validation without loading weights).
  - Evaluates per-backend runtime ownership proof (`verified`, `legacy_unattested`, `unowned`, `failed`) and exposes `POST /api/v1/ownership/runtimes/{id}/attest` so pre-existing managed runtimes (e.g., ZN2 Ollama slots) can be mechanically verified and attested without breaking existing configurations; external backends remain `unowned` and are rejected with `409 Conflict`.
- Implemented the Manage-only local model import workflow (`internal/app/imports.go`, `internal/app/ownership.go`, `internal/httpapi/imports.go`, `api/openapi.yaml`):
  - `POST /api/v1/manage/imports/preview` performs read-only source inspection and destination validation inside Romy's managed store without mutating any file.
  - `POST /api/v1/manage/imports` (`approved: true`) runs a cancellable `model.import` job that copies into Romy's managed store without overwriting existing files, independently re-reads and verifies SHA-256 + format header + managed-root containment + distinct inode, records the ownership attestation, and always leaves the original file untouched (`verified_retained`).
  - `POST /api/v1/manage/imports/{id}/remove-source` (`approved: true` + exact `confirm_source_path`) is a separate explicit post-verification step that re-verifies the Romy-owned copy on disk and verifies the original has not changed before removing the original (`verified_source_removed`).
  - `POST /api/v1/manage/imports/decline` and `DELETE /api/v1/manage/imports/decline/{id}` persist and clear explicit user declines for passive discovery and import offers.
  - Added `TestRomyFaceNeverExposesManageImportOrCleanupActions` verifying **Romy-Face** (`web/`) contains zero references to Manage import or source-removal endpoints.
- Extended `romyctl` (`cmd/romyctl/manage_imports.go`: `ownership list|verify|attest`, `import list|preview|model|remove-source|decline|restore`) and Qt 6 `romy-manager` (`manager/src/imports_page.*` **Imports & Ownership** tab + passive discovery **Decline / Restore** actions on Backends).
- **Automated validation PASS:** `go test -count=1 -race ./...` (all 20 packages), `go vet ./...`, `go build ./cmd/romy`, `go build ./cmd/romyctl`, `go build ./cmd/romy-store-migrate`, `api/openapi.yaml` YAML parse (56 paths), and Qt 6 `manager/` Ninja build + `ctest` (1/1). Live ZN2 `emerge` / runtime validation pending consolidation.

## Romy-Face Studio UX, SQLite chat sessions & `chat.general` tuning — 2026-12-11 (workbench)

- Tuned `chat.general` / non-code text pipeline scoring (`internal/app/pipelines.go`, `internal/app/pipelines_test.go`) to prefer general conversational/instruct models over code-specialized models (while keeping `code.assist` preferring coder models and falling back cleanly when only code models are installed), and recognized `cuda`, `rocm`, and `vulkan` execution targets in scoring.
- Added SQLite-backed saved chat session persistence in Core (`internal/sessions/store.go`, `internal/app/sessions.go`, `internal/httpapi/sessions.go`, `api/openapi.yaml`) using `internal/sqlite` (system `libsqlite3`, WAL mode, `sessions.db` alongside `jobs.json`):
  - `GET /api/v1/sessions`, `POST /api/v1/sessions`, `GET /api/v1/sessions/{id}`, `PATCH /api/v1/sessions/{id}`, `DELETE /api/v1/sessions/{id}`, `POST /api/v1/sessions/{id}/messages`.
  - Auto-titles untitled sessions from the first user prompt and cascades deletes cleanly.
- Added safe DOM-only Markdown rendering with syntax-highlighted fenced code blocks and one-click **Copy** buttons (`web/src/markdown.js`) plus a **Saved Sessions** list (New / Load / Rename / Delete) in **Romy-Face** Studio (`web/index.html`, `web/src/api.js`, `web/src/app.js`, `web/styles.css`).
- **Automated validation PASS:** `go test -count=1 -race ./...` (all 21 packages), `go vet ./...`, `go build ./cmd/romy`, `node --check web/src/*.js`, `api/openapi.yaml` YAML parse (59 paths), and Qt 6 `manager/` build + `ctest`.

## Core Hardware-Fit, Coach Advisor & Gated Sources Catalog (Phase 2) — 2026-12-11 (workbench)

- Enriched Linux hardware discovery (`internal/hardware/discover.go`, `internal/hardware/vram.go`) with read-only GPU VRAM total/free detection via NVIDIA `nvidia-smi` and AMD DRM sysfs (`mem_info_vram_total`/`mem_info_vram_used`).
- Registered the `coach.advise` capability (`internal/capabilities/registry.go`) for the compact Coach workload/pipe advisor role.
- Added the hardware-adaptive advisor & gated Sources Catalog engine (`internal/advisor/profile.go`, `catalog.go`, `coach.go`):
  - Profiles any host's actual compute pipes (`CUDA`, `ROCm`, `Vulkan`, `iGPU`, and first-class `CPU-only`) and computes safe context-window sizes (`2k`–`32k`) from weights + KV-cache headroom.
  - Grades starter **Coach** models and the curated **Sources Catalog** (Coach, Chat, Code, Image/ComfyUI, Embeddings, Speech, Runtimes/Tools) against real host hardware: compatible items are `selectable: true` with best pipe & safe context window; incompatible items remain visible with `selectable: false` and explicit plain-English hardware/runtime reasons.
  - Computes live workload-aware Coach recommendations (`POST /api/v1/advisor/recommend`) and the installed-model × pipeline × compute-pipe possibility matrix (`GET /api/v1/advisor/matrix`) strictly over Romy-managed pipes (zero outbound requests to external registrations).
- Exposed `GET /api/v1/advisor/setup`, `GET /api/v1/advisor/catalog`, `GET /api/v1/advisor/matrix`, and `POST /api/v1/advisor/recommend` in `internal/httpapi/advisor.go` and `api/openapi.yaml`.

## User-friendly Qt 6 `romy-manager` rewrite (Phase 3) — 2026-12-11 (workbench)

- Rewrote `manager/src/main_window.*` with a cohesive dark-slate theme matching Romy-Face, left sidebar navigation (`Home & Coach`, `Pipelines & Possibilities`, `Sources & Catalog`, `Imports & Ownership`, `Storage`, and `Advanced`), a quick **Open Romy-Face** browser button, and a compact collapsible Core Connection drawer.
- Added `HomePage` (`manager/src/home_page.*`): hardware-adaptive onboarding card (including CPU-only support), guided 1-click compute pipe creation, starter Coach model selection (incompatible options visible but greyed out/unselectable with reasons), live compute pipe workload table, and interactive **Ask Coach** task advisor.
- Added `PipelinesPage` (`manager/src/pipelines_page.*`): live pipeline readiness table + filterable Installed Model × Pipeline possibility matrix showing both compatible and incompatible pairings with reasons.
- Added `CatalogPage` (`manager/src/catalog_page.*`): hardware-gated Sources Catalog (Coach, Chat, Code, Image, Embeddings, Speech, Runtimes/Tools) where incompatible items remain visible but strictly unselectable with plain-English hardware/runtime reasons, plus direct approved downloads and Ollama Library search.
- Preserved all existing power-user administration (`System Overview`, `Backends & Discovery`, `Models & Jobs`, `Assignments`, `Runtimes`) under the **Advanced** section.
- **Automated validation PASS:** Qt 6 `manager/` Ninja build (19/19) + `ctest` (1/1), `go test -count=1 -race ./...` (all 22 packages), `go vet ./...`, OpenAPI YAML parse (63 paths), `git diff --check`.

## Unified single-root storage & Coach Setup Wizard — 2026-12-11 (workbench)

- Unified top-level Romy storage root (`internal/config/config.go`, `internal/storage/diagnostics.go`, `internal/storage/modelstores.go`): selecting one top-level directory `<root>` (e.g. a dedicated SSD off the OS disk) derives `<root>/models/` (shared `flock-directory-v1`-locked Ollama store across all compute pipes plus `llama.cpp` and `comfyui` stores), `<root>/contexts/`, `<root>/comfyui/`, `<root>/runtimes/`, and `<root>/workspace/` (`projects`, `render-staging`, `document-intake`), with optional `keep_existing_model_root` and separate `asset_archive`.
- Added Core Setup Wizard API (`internal/app/wizard.go`, `internal/httpapi/advisor.go`, `api/openapi.yaml`): read-only `POST /api/v1/advisor/setup/preview` separating **User Choices** from **Handled Automatically**, and approval-gated `POST /api/v1/advisor/setup/apply` (`approved: true`) that prepares unified directories, wires detected compute pipes to the single shared Ollama store, and automatically assigns `coach.advise` (immediately if installed, or automatically on verified pull completion via `InstallModelAndAssign`).
- Added 4-step Qt 6 `SetupWizardDialog` (`manager/src/setup_wizard.*`) and streamlined `HomePage` (`manager/src/home_page.*`) around the guided wizard and **"Things You May Want to Change or Select"** summary.
- **Automated validation PASS:** `go test -count=1 -race ./...` (all 22 packages), `go vet ./...`, OpenAPI YAML parse (65 paths), `git diff --check`, and Qt 6 `manager/` Ninja build (20/20) + `ctest` (1/1).
