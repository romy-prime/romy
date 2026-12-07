# Backend and model manager contract

## Principles

- A backend is a configured provider endpoint, not a presumed hardware device.
- An external backend is an awareness record only. Romy does not probe it,
  inventory its models, inspect its process or store, route to it, assign
  capabilities to it, or perform installs/deletes through it.
- Provider lifecycle belongs to Romy only when the backend has an explicit
  `management: managed` runtime registration. Missing registration and
  `management: external` both mean Romy does not own that service.
- The only permitted external model interaction is a separate, explicitly
  approved model import into Romy's managed store. It must not change the
  source service, models, or workflows; this import API/UI is not yet exposed.
- CPU/iGPU/GPU labels from legacy port conventions are imported only as unverified legacy preferences.
- Runtime hardware detection, compute-runtime visibility, and actual backend execution support are separate facts.
- Model downloads and deletions require explicit user approval.
- A model assignment is keyed by a stable Romy capability ID and names the backend and installed model.
- Assignment is rejected unless the model is confirmed in a Romy-managed
  backend's inventory. External backends are never assignment targets.
- A model cannot be deleted while assigned to a Romy capability or while its own pull is active.
- Provider adapters define model-ID normalization when a provider has equivalent
  identifiers. Ollama IDs without an explicit tag are canonicalized to
  `:latest`, so `model` and `model:latest` refer to the same installation for
  duplicate checks, assignments, runtime residency, deletion and pull verification.
- A backend cannot be removed while it has active jobs.
- Ollama owns its model-store location and native file layout; Romy asks a
  selected Romy-managed Ollama endpoint to pull/delete models rather than
  manipulating its blob files. External services are never normal model
  operation targets.
- Romy-managed endpoints that resolve to the same managed provider store are
  consumers of one physical store. External backend records are never store
  consumers. Core coordinates install, delete and assignment operations by
  managed store identity, not endpoint identity.

## Model lifecycle

1. Discover or configure a backend.
2. For a Romy-managed backend, probe provider reachability and version.
   External backend records remain awareness-only and are not probed.
3. Read installed model inventory only from Romy-managed backends.
4. The user selects a model and target backend.
5. Romy displays the target backend, shared store and download intent and requires approval.
6. A persistent `model.install` job enters the store's exclusive queue. Other installs/deletes for that store wait, regardless of their selected backend. Duplicate model pulls for that store are rejected.
7. The selected provider endpoint performs the pull. Progress is persisted at a bounded rate to avoid frequent disk writes during large downloads.
8. Romy verifies the completed model is visible through every Romy-managed
   consumer of that store before marking the job successful.
9. The model becomes eligible for function assignment. Assignment updates use the same store lock so they cannot race a deletion.
10. Deletion also uses that lock and checks active pulls, assignments and
    running-model residency across every Romy-managed consumer before
    requesting provider deletion.

## Shared-store mutation coordination

The model manager resolves only Romy-managed backends to a configured
provider store using the live managed listener's effective `OLLAMA_MODELS`
(or `HOME/.ollama/models`) while running, the managed runtime environment
when stopped or not inspectable, an explicit managed backend `storage_path`,
or the single unambiguous enabled store for that provider. The resulting
canonical provider + path identifies the managed physical store. Ambiguous
multi-store mappings are rejected rather than guessed. External registrations
are not path-resolved or process-inspected.

A per-store cancellable exclusive lock covers managed model pulls, deletes and
assignments. Romy also uses a persistent advisory lock file under the Core
state directory so separate Core processes sharing that state directory
coordinate. This means the caller selects the Romy-managed execution endpoint;
the manager, not the user, queues conflicting mutations for the managed store.
External services are not queried or coordinated as consumers. The current
lock is application-level: direct Ollama API calls and other Core installations
with different state directories do not participate. The provider remains
responsible for its native store layout and data files.

## Internal task routing

`romyctl router plan --task "..."` and `POST /api/v1/router/plan` ask a small installed local text model to propose a minimal pipeline using the live capability registry, reachable endpoints, installed models, runtime state and resource telemetry. Core validates every capability, backend, modality and model against its own inventory. Unsupported integrations are reported as missing; the router cannot create a provider or capability by inventing one.

The planner is read-only in this build: it proposes a route and requires
approval, but does not execute the pipeline or create workflow jobs. It is the
API foundation for the future single-window chat dispatcher, not the finished
chat UI or workflow engine. Routing candidates, inventories and assignments
are limited to Romy-managed runtimes; external services are never queried or
considered as execution targets. The dispatcher prefers a small installed
model and ranks a configured CPU runtime first to preserve the larger execution
resources; runtime environment labels remain hints, not proof of hardware
placement.

## Hardware placement

The API stores an execution preference and whether that preference is verified. A backend endpoint name or TCP port is not proof of hardware placement.

On Linux, probes for Romy-managed local Ollama endpoints attempt conservative
process-to-device correlation. External processes are not inspected:

- Romy identifies the listener process for its managed endpoint and includes
  its child runner processes. The probe reports the Core UID and listener
  socket UID(s); when they differ and process descriptors are not visible, it
  explains the identity boundary rather than presenting a generic
  process-discovery failure.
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

- Model pulls through Romy-managed runtimes are durable jobs with streamed
  progress and post-download inventory verification across all managed
  consumers of the resolved store.
- Duplicate pulls for the same model in the same managed store are prevented
  atomically across managed backend IDs; store mutations share one cancellable
  exclusive lock.
- Users can request cancellation through `POST /api/v1/jobs/{id}/cancel`; the job remains `cancelling` until the provider request stops, then becomes `cancelled`.
- A Romy-managed backend cannot be removed while one of its jobs is active,
  and a managed model cannot be deleted while its own pull is active.
- Cancellation is currently implemented for model pulls only. The generic workflow engine will extend the same job contract to other worker types later.

## Provider-neutral catalogue

The provider registry exposes a provider-neutral lifecycle contract. The first
implemented adapter is Ollama. The live catalogue includes inventory from
Romy-managed runtimes only, merges only exact digest+format artifacts and
retains a provider/backend/model reference for each managed installation. It
does not imply that different providers share physical files. Capabilities
expose recommended providers as suggestions, not a hard-coded allow-list;
assignments also check the selected managed adapter's advertised modalities.

## Current limitations

The initial build has only the Ollama adapter implemented. The library search
integration is a best-effort HTML parser because model pull is performed
through a Romy-managed backend's API. The dedicated source-preserving
per-model import operation for external model sources is a separate
model-management capability and is not yet exposed in the current API/Manager
build. The whole-store migration utility is not a substitute. Additional
providers (ComfyUI, TTS, image/audio/video services and remote APIs) must
implement explicit adapters and be registered as Romy-managed runtimes before
their models can appear in normal Romy workflows.
