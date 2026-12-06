# Backend and model manager contract

## Principles

- A backend is a configured provider endpoint, not a presumed hardware device.
- CPU/iGPU/GPU labels from legacy port conventions are imported only as unverified legacy preferences.
- Runtime hardware detection, compute-runtime visibility, and actual backend execution support are separate facts.
- Model downloads and deletions require explicit user approval.
- A model assignment is keyed by a stable Romy capability ID and names the backend and installed model.
- Assignment is rejected unless the model is confirmed in the selected backend's inventory.
- A model cannot be deleted while assigned to a Romy capability or while its own pull is active.
- A backend cannot be removed while it has active jobs.
- Ollama owns its model-store location and native file layout; Romy asks the selected Ollama endpoint to pull/delete models rather than manipulating its blob files.
- Endpoints that resolve to the same configured provider store are consumers of one physical store. Core coordinates install, delete and assignment operations by store identity, not endpoint identity.

## Model lifecycle

1. Discover or configure a backend.
2. Probe provider reachability and version.
3. Read the installed model inventory.
4. The user selects a model and target backend.
5. Romy displays the target backend, shared store and download intent and requires approval.
6. A persistent `model.install` job enters the store's exclusive queue. Other installs/deletes for that store wait, regardless of their selected backend. Duplicate model pulls for that store are rejected.
7. The selected provider endpoint performs the pull. Progress is persisted at a bounded rate to avoid frequent disk writes during large downloads.
8. Romy verifies the completed model is visible through every configured consumer of that store before marking the job successful.
9. The model becomes eligible for function assignment. Assignment updates use the same store lock so they cannot race a deletion.
10. Deletion also uses that lock and checks active pulls, assignments and running-model residency across every consumer before requesting provider deletion.

## Shared-store mutation coordination

The model manager resolves each backend to a configured provider store using its explicit `storage_path` or the single unambiguous enabled store for that provider. The resulting canonical provider + path identifies the physical store. Ambiguous multi-store mappings are rejected rather than guessed.

A per-store cancellable exclusive lock covers model pulls, deletes and assignments. Romy also uses a persistent advisory lock file under the Core state directory so separate Core processes sharing that state directory coordinate. This means the caller selects the execution endpoint; the manager, not the user, queues conflicting mutations for the shared store. The current lock is application-level: direct Ollama API calls and other Core installations with different state directories do not participate. The provider remains responsible for its native store layout and data files.

## Internal task routing

`romyctl router plan --task "..."` and `POST /api/v1/router/plan` ask a small installed local text model to propose a minimal pipeline using the live capability registry, reachable endpoints, installed models, runtime state and resource telemetry. Core validates every capability, backend, modality and model against its own inventory. Unsupported integrations are reported as missing; the router cannot create a provider or capability by inventing one.

The planner is read-only in this build: it proposes a route and requires approval, but does not execute the pipeline or create workflow jobs. It is the API foundation for the future single-window chat dispatcher, not the finished chat UI or workflow engine. The dispatcher prefers a small installed model and ranks a configured CPU runtime first to preserve the larger execution resources; runtime environment labels remain hints, not proof of hardware placement.

## Hardware placement

The API stores an execution preference and whether that preference is verified. A backend endpoint name or TCP port is not proof of hardware placement.

On Linux, backend probes now attempt conservative process-to-device correlation for local Ollama endpoints:

- Romy identifies the process listening on the configured loopback TCP port and includes its child runner processes. The probe reports the Core UID and listener socket UID(s); when they differ and process descriptors are not visible, it explains the identity boundary rather than presenting a generic process-discovery failure.
- NVIDIA CUDA activity is attributed through `nvidia-smi` per-process compute telemetry and PCI bus IDs.
- AMD/other DRM activity is attributed through per-process `/proc/<pid>/fdinfo` records, including the DRM PCI device ID, memory allocation and engine counters.
- Vulkan physical-device type is matched to a PCI device only when the vendor/device identity is unique. This is the evidence used to distinguish `igpu` from `gpu`.
- Known Ollama visibility overrides are reported as environment hints. They are never accepted as proof of physical execution.

`target_verified` becomes true only when a running model exists and provider-process activity is attributed to a PCI device whose Vulkan device type matches the configured target. Ambiguous identities, missing permissions, missing telemetry, mixed device classes, remote endpoints and unsupported providers remain unverified. CPU-only placement is not inferred from the absence of GPU telemetry. Ollama exposes running models and aggregate process state, but this release does not map each model name to an individual runner PID; device attribution is therefore backend-process-level, not per-model. These checks are diagnostics, not a scheduler or a guarantee that every token of a multi-device workload ran on one device.

### Runtime identity

Romy does not require one Linux account per provider. In single-user mode, Romy Core and Romy-managed provider runtimes are intended to run under the same login account. A system-mode installation is intended to provision one shared `romycore` service account for Core and all Romy-managed provider runtimes, with the required device-group access. Distro-managed provider services keep their package-defined identity unless Romy explicitly integrates their service management. See [`runtime-service-identity.md`](runtime-service-identity.md).

New backends default to `execution_target=unverified`; that means no hardware preference has been selected. A user who wants verification must explicitly configure `auto`, `igpu` or `gpu`. A successful process-discovery check alone does not verify a target.

## Registry evolution

The capability registry is an API contract. Names and IDs must not be inferred from UI text or guessed by modules. Any renamed legacy capability needs an explicit migration alias so saved assignments remain understandable. The current registry includes legacy Studio slots; those need a deliberate consolidation pass before the frontend is frozen.

## Jobs and cancellation

- Model pulls are durable jobs with streamed progress and post-download inventory verification across all configured consumers of the resolved store.
- Duplicate pulls for the same model in the same resolved store are prevented atomically across backend IDs; store mutations share one cancellable exclusive lock.
- Users can request cancellation through `POST /api/v1/jobs/{id}/cancel`; the job remains `cancelling` until the provider request stops, then becomes `cancelled`.
- A backend cannot be removed while one of its jobs is active, and a model cannot be deleted while its own pull is active.
- Cancellation is currently implemented for model pulls only. The generic workflow engine will extend the same job contract to other worker types later.

## Provider-neutral catalogue

The provider registry exposes a provider-neutral lifecycle contract. The first implemented adapter is Ollama. The live catalogue merges only exact digest+format artifacts and retains a provider/backend/model reference for each installation. It does not imply that different providers share physical files. Capabilities expose recommended providers as suggestions, not a hard-coded allow-list; assignments also check the selected adapter's advertised modalities.

## Current limitations

The initial build has only the Ollama adapter implemented. The library search integration is a best-effort HTML parser because model pull is performed through the selected backend's API. Additional providers (ComfyUI, TTS, image/audio/video services and remote APIs) must implement explicit adapters before their models can appear in the same manager.
