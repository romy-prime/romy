# Romy architecture status

## Goal

Romy is a reproducible, hardware-adaptive creative AI and production suite for a wide range of suitable systems. It orchestrates existing applications and runtimes rather than replacing Unreal Engine, Godot, ComfyUI, Ollama, Blender or FFmpeg.

The product components are RomyCore (the local system application and system-services manager/controller), Romy-Face (the browser interface), Romy-Know, Romy-Think, Romy-Learn and Romy-Speak. These component names are distinct from GitHub repository names. The `romy` repository contains application source; `romycore` is the Gentoo packaging repository; `romy-docs` contains project documentation and durable recall. Component integrations remain incomplete where the implementation status below says so.


## Project-wide design authority

All work in this repository follows [the project governance rules](project-governance.md). The documented and explicitly agreed design is authoritative. Missing information must be requested rather than guessed, and any proposed change to the design or direction must be discussed and explicitly agreed with the owner before implementation. These rules apply across all Romy subsystems, not only connector work.

## Accepted resource-management and compatibility design

Romy is self-contained. She owns the complete lifecycle of the resources she
installs or imports into her managed environment, and she interacts with and
uses only resources she owns. Ownership is not merely a connection setting or
permission to call an external interface; it covers installation, configuration,
operation, monitoring, updates, repair, storage and removal.

Romy may passively observe the presence and basic identifying metadata of
resources she does not own. Observation is informational only. She must not
probe, query APIs/HTTP endpoints, run CLIs, call libraries, load models, inspect
private application data/stores/workflows, connect to, use, route through,
assign, monitor operationally, configure, update, repair, start, stop or remove
non-owned resources.

**Discovery creates an opportunity to offer; it does not create permission to
act.** Discovered local models, utilities and applications may be offered for
import in Manage only, never through the conversational Face interface. The
user chooses whether to decline, import and leave the original in place, or
import and remove the original after Romy verifies that the imported copy is
complete and usable. Import establishes Romy's ownership only over the
imported copy; it does not silently transfer ownership of the original.

The selected ecosystem inventory describes resource types Romy may acquire,
install or import and then operate as her own. It does not authorize using
another owner's installation or service. Romy dynamically selects among her
owned resources for the requested pipeline. She checks each model against the
actual requested pipeline and records whether each model/pipeline pairing is
suitable. If a required stage is unsupported or incompatible, that pipeline is
marked unavailable for that model with the specific reason and evidence.

See [the ecosystem API scope](ai-ecosystem-api-scope.md),
[the connector API foundation](connector-api-foundation.md),
[the model manager contract](model-manager.md) and
[the task router contract](task-routing.md).

- Native Manager **Connections & Network Hub** page for inbound `wg-admin` peer/status visibility, managed outbound `romy-wgN` interface operations, the encrypted outbound credential vault, and read-only hub route/forwarding diagnostics. Romy-Face no longer owns network administration controls.
- Core-owned outbound WGPool proxy starts and stops with Romy Core; systemd orders a root-owned `romy-wg-pool.service` reconcile before Core startup/restart, leaving already-active routes undisturbed and never touching `wg-admin`.
- Web absorption jobs can be launched independently from Romy-Face; up to four jobs run concurrently across different hosts, with a process-wide per-host gate enforcing one request at a time and the effective polite delay across all jobs.

## Current foundation

- Go application service and versioned HTTP API, with API-only `romyctl` client.
- RomyCore's native system interface, implemented in C++/Qt 6 under `manager/`; it connects to the Go Core service layer, presents an Overview, manages backend registrations, displays installed models and the unified catalogue, supports approved model install/removal and job progress, and configures application-storage paths plus the single model-storage root. It does not duplicate Core model/provider logic.
- Provider adapter registry and provider-neutral model lifecycle contract; Ollama is the first and currently only implemented adapter.
- Live provider-neutral model catalogue that groups only exact digest+format artifacts and retains every provider/backend/model installation reference. Digestless inventories are kept backend-scoped.
- Configurable top-level model-storage root and provider-specific store registrations, read-only diagnostics, explicitly approved directory preparation and v12.5 read-only endpoint-to-physical-store discovery.
- Shared provider-store resolution and Core-level per-store mutation coordination: installs, deletes and assignment updates serialize across all endpoints mapped to the same store; active duplicate pulls are rejected by physical store identity; install/delete results are verified across consumers. v12.5 adds filesystem device+inode identity, live Ollama process path discovery, provider-lock marker diagnostics and a source-preserving SHA-256 verified legacy-store migration utility. On ZN2, the three production endpoints now run the tested `flock-directory-v1` provider patch; the migration utility acquires the same destination directory-inode lock.
- Initial local tiny-model task router exposed through `POST /api/v1/router/plan` and `romyctl router plan`; proposals are validated by Core against live capabilities, endpoint reachability, modalities and installed model inventory.
- Stable capability registry for model-to-function assignments; recommended providers are suggestions, not a permanent provider allow-list.
- Persistent application configuration and job history, initial Linux hardware inventory and compute-runtime probes.
- Provider runtime ownership and Core-owned Ollama child-process supervision with managed/external registration, explicit runtime modes, process-group lifecycle, readiness, auto-start and orderly shutdown.
- Named storage settings for fast workspace, render staging, projects, document intake and optional asset archive. New installs use XDG defaults; discovered mounts are advisory and never silently selected.
- Legacy configuration import from `~/romy-studio-chunks/studio_settings.json` or `ROMY_LEGACY_SETTINGS`.
- Existing `~/InGest` is preserved as a migration candidate for the independent Knowledge Library's default Document intake location; it is not itself the knowledge store.
- The old `/srv/kb` helper-binary dependency is not part of the new Romy core design.

## Known limitations—not yet production-complete

- Only Ollama is implemented as a model provider. The provider-neutral registry/adapter contract is in place, but additional adapters are not.
- The v12.5 migration utility is implemented and tested in the source, but the actual ZN2 76 GB legacy-store copy has not been executed. It remains a separately approved maintenance operation and never deletes the source. A general snapshot/backup scheduler is not implemented.
- Catalogue artifact deduplication remains digest+format based. Physical shared-store membership is determined separately by configured canonical provider-store paths and per-endpoint mappings.
- Store locks coordinate operations sent through this Core and Core processes that share its state directory. Direct calls to provider APIs and independent Core installations with different state directories bypass the application-level lock; the tested `flock-directory-v1` provider patch adds cross-process locking for direct Ollama API mutations. The ZN2 external v10 test endpoint 11437 remains unverified and is not included in the three-endpoint production lock-validation result.
- Linux local-Ollama probes can now correlate backend process trees with NVIDIA per-process telemetry and DRM fdinfo allocations. Vulkan physical-device type can classify a PCI device when the vendor/device identity is unique. Probes report the Core/listener UID relationship, but process attribution across independently managed service accounts remains unavailable in the current Linux probe. Process/telemetry diagnostics are restricted to Romy-owned runtimes. Non-owned services remain observation-only and are never probed or included in execution candidates. This is the required ownership boundary, not a connector limitation. This is conservative evidence, not full per-model scheduling; CPU-only verification, remote providers, complete PCI correlation for duplicate device IDs, and guided repair remain incomplete.
- Runtime identity policy and the v11 Core-owned process supervisor are implemented for local Ollama: same login account in single-user mode, or one shared `romycore` account in system mode. The v12 systemd package provisions the `romycore` account, Core unit and GPU device supplementary groups. For the ZN2 systemd cutover, the existing three Ollama service wrappers are retired and their backend registrations become managed child processes of this Core. Other applications still need their own adapters in the same Core-managed architecture.
- Legacy endpoint names are imported as unverified preferences. A port number is not evidence that a backend uses CPU, iGPU or a particular discrete GPU.
- Job persistence currently marks in-flight jobs interrupted on restart. It does not yet resume safe operations or provide complete cancellation/pause controls.
- Storage settings and model-store registrations are configurable; provider-store discovery and the safe Ollama copy utility are implemented. Archive staging and general safe cleanup are not yet implemented.
- The task router is proposal-only: it does not execute pipelines, dispatch persistent workflow jobs or provide the final one-window chat UI. It uses the smallest installed local text model it can find (currently <=1B parameter metadata, with a conservative size fallback) and Core validates the proposal. Resource ranking remains an initial heuristic; complete model-specific memory/performance estimates and scheduling are not yet implemented.
- The existing research, studio, media, Unreal, Godot and ComfyUI workflows have not yet been fully adapted to the new core API. Additional provider adapters are required before those endpoints become eligible for routed tasks.
- RomyCore's native interface currently has Overview, Backends, Models and Storage screens. Capability assignments, runtime administration, Core-owned subsystem tests/log views, backup/restore and Knowledge Library settings integration remain incomplete. The latest Models increment still needs target build and interaction validation on ZN2. Romy-Face, the browser interface, is also not complete. The Romy application/meta ebuilds are not present. The separate Ollama/GGML provider packages and virtual interfaces exist in `romycore`, with fresh resolver/build validation still pending.

## Active owner-directed work — 2026-12-07

The current owner-directed workstream is the **Connector API Foundation**. Continue
that work using the exact sequence in
[the connector API handoff](connector-api-foundation.md): finish and test the
common connector definition/operation contract; integrate connectors into the
unified resource inventory and Core; then centralize native endpoint mappings,
operation access and translation in the endpoint registry.

This is the active task already in progress, not a replacement architecture or
a permanent deletion/reordering of the broader project queue below. Do not
redirect the current session to the next queued item while this connector
checkpoint remains active. Once this workstream is completed or the owner
explicitly changes priority, resume the broader implementation order below.

## Implementation order

1. Complete RomyCore's native C++/Qt 6 system interface for the operations already exposed by Core: overview, hardware, backends, model inventory/lifecycle, assignments, runtime and storage. Keep every operation behind the existing API.
2. Add Core-owned repeatable diagnostic tests and a structured log-query interface, then expose those real operations through RomyCore's native interface. Do not simulate destructive operations as tests or read provider stores directly from the GUI.
3. Add Core-owned backup, export, import, verification and restore-test operations; expose them in Manager only when the safety and integrity behavior is implemented and tested.
4. Validate the imported `romycore` Ollama provider ebuild and virtual-provider resolver graph with a fresh Portage pretend/build cycle. Stage 3 validation remains the gate for claiming a reproducible Gentoo installation. Any legacy-store copy remains a separate, explicitly approved operation over a Romy-owned store. External endpoint 11437 remains outside Romy's operations: it must not be queried, inspected or treated as a Romy store consumer. Importing from an external source must use the Manage-only, user-selected import flow.
5. Add ComfyUI and additional provider adapters without changing the model-manager and routing contracts.
6. Complete model-specific capability checks, resource estimation and dispatcher ranking from live hardware/runtime data.
7. Connect the task router to the durable workflow engine so approved plans become executable jobs with dependencies, retries, cancellation and output manifests.
8. Define and implement the independent Knowledge Library service and API; keep Romy as a client.
9. Adapt existing Romy capabilities and UE5/Godot/ComfyUI/Blender/FFmpeg integrations to those contracts.
10. Complete end-to-end production tests that produce and validate a finished render.
11. Build Romy-Face as the browser interface around the proven APIs and approved workflow execution.
12. Extend the existing Core runtime manager beyond Ollama to additional applications and utilities; do not add a second supervisor or per-provider accounts.
13. Package Romy and the Knowledge Library independently for Gentoo with documented `IUSE` and dependency relationships.

## Knowledge Library boundary

The Knowledge Library is a separate product/service with its own storage, ingestion jobs, API, CLI, administration interface and Gentoo package. Romy consumes it through its versioned API. See [`knowledge-library-architecture.md`](knowledge-library-architecture.md).

## Preservation rule

The uploaded legacy archive and the separately retained original installation are references for discovery and regression. The new core lives in a separate rebuild workspace. No original files are modified by this foundation work.
