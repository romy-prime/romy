# v12.1 — shared model-store coordination and internal task routing

Romy v12.1 is an additive update to the v12 system installation. It retains the v12 configuration schema (schema version 4), the single `romy.service`, the `romycore:romycore` identity, and the existing v11.1 Core runtime manager. It does not create a second supervisor or alter the three ZN2 runtime registrations.

## Added

- **Shared physical model-store identity.** Enabled provider endpoints are resolved to configured provider stores using canonical paths. Endpoints mapped to the same store are treated as consumers of one artifact store, independent of their execution target or port. Ambiguous mappings are rejected instead of guessed.
- **Exclusive store mutation coordination.** Installs, deletions and model assignment updates use one cancellable exclusive lock per physical provider store. Persistent advisory lock files coordinate Core processes sharing the same state directory.
- **Cross-endpoint duplicate protection.** Active pulls are rejected by store identity plus model, not only by backend ID. A queued download rechecks all consumer inventories after acquiring the lock before it invokes the provider.
- **Cross-consumer verification and delete safety.** Successful installs and deletes are verified through every configured consumer. Deletion checks active downloads, capability assignments and runtime residency across all consumers. Assignment updates use the same lock to prevent assignment/deletion races.
- **Initial tiny-model task dispatcher.** Core discovers reachable endpoints, installed model inventories, provider modalities, runtime state and resource telemetry; selects a small installed local text model; and asks it to propose a minimal pipeline. Core validates every proposed capability, endpoint, modality and installed model.
- **Router API and CLI.** Adds `POST /api/v1/router/plan` and `romyctl router plan --task ...`. Plans are read-only and approval-gated; this release does not execute workflows.
- **Bounded concurrent endpoint discovery.** Candidate inventories are probed concurrently with a bounded worker pool rather than serially.
- Regression tests for cross-endpoint store serialization, persistent lock coordination, duplicate pulls, install/delete verification, assignment safety, router validation and concurrent endpoint discovery.

## ZN2 deployment behavior

The established model-storage arrangement remains one Ollama store at `/srv/models/providers/ollama/models`, consumed by the CUDA, AMD Vulkan and CPU endpoints. A selected endpoint executes a provider pull; Core coordinates mutations for that shared store. Model files are not copied or duplicated by this update. The existing model inventory and runtime registrations remain in place.

## Boundaries

- Ollama is still the only implemented provider adapter. ComfyUI, TTS, image/audio/video, llama.cpp and other integrations remain future adapters within the same Core architecture.
- The router is an internal planner, not yet the final one-window chat UI or workflow executor. Unsupported integrations are reported rather than invented.
- Store locks cover operations submitted through this Romy Core, and other Core processes sharing its state directory. Direct provider API calls or independent Core installations with a different state directory can bypass the application lock. Provider-level locking in the Gentoo Ollama/GGML stack remains separate hardening for non-Romy clients.
- v12.1 does not move, copy or delete model files, modify live systemd services, or modify Gentoo ebuilds.

## Compatibility

- Existing v12 schema version 4 configurations remain valid; no configuration migration is required.
- Existing backend IDs, runtime registrations, auto-start settings, provider model store registrations and historical jobs are retained. New job store metadata fields are optional and backward-compatible with previous job records.
