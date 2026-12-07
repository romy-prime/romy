# Backend and model manager contract

## Principles

- Romy is the full backend manager for the AI ecosystem: she owns the unified
  resource inventory, connector facts, compatibility decisions, endpoint
  resolution, model/pipeline selection and Core-mediated operation.
- The inventory covers models and model sources, inference engines, runtimes,
  applications, media tools, speech tools, libraries, conversion utilities,
  formats and other selected assets. Resource types remain distinct; a
  ComfyUI application is not represented as a model, and a model is not
  represented as an inference runtime.
- Resource discovery and inventory are not restricted to Romy-managed
  processes. The four accepted protection levels classify what Romy may do:
  Level 1 directly managed by Romy; Level 2 managed through an adapter;
  Level 3 detected and utilized without lifecycle ownership; Level 4
  catalogued/unsupported.
- External means Romy does not own the process lifecycle. It does not
  automatically prohibit inventory, a safe probe, API/CLI/library use or
  request-time routing through an explicitly available and authorized
  interface. Romy must not silently adopt or modify an external process,
  its database, model store or workflow.
- Romy acquires, installs, configures, starts, invokes, monitors, updates and
  removes tools/assets on request, where the protection level and the
  operation-specific ownership/authorization allow it. Discovery alone does
  not cause installation or mutation. Acquisition and destructive mutations
  retain the explicit user-request/approval protections of the Core
  operations.
- Resource selection is dynamic and request-driven. A fixed menu of allowed
  providers, models or tools is not the authority for deciding what Romy can
  use.
- Model-to-capability assignment and pipeline selection are based on actual
  model, application, runtime, device and workload compatibility—not merely
  on a provider name, model label, file extension or detected device.
- Romy records declared support separately from detected, available and
  verified runtime facts. Installed does not mean available; available does
  not mean usable; usable does not mean suitable.
- When a model cannot meet a required pipeline stage, Romy marks that
  pipeline unavailable for that model and records the specific unsupported
  operation, format, operator, dependency, device or resource constraint.
  This does not automatically make the same pipeline unavailable for other
  models.
- A model cannot be deleted while it is assigned to an active Romy capability
  or while its own pull is active.
- Provider adapters preserve native model identifiers and storage layouts.
  Ollama IDs without an explicit tag are canonicalized to `:latest`, so
  `model` and `model:latest` refer to the same installation for duplicate
  checks, assignments, runtime residency, deletion and pull verification.
- A backend/resource cannot be removed while it has active jobs.
- Romy uses the owning provider's supported API/adapter to mutate its model
  store; she does not manipulate provider-owned blob files or application
  databases directly. Shared-store coordination applies to Romy-managed
  consumers of the same physical store.

## Request-driven model and pipeline operation

1. Romy maintains the resource inventory from catalogued definitions,
   configured instances, local discovery and connector-reported resources,
   recording each resource's protection level and the evidence for its
   installed, detected, available and verified state.
2. When the user requests work, Romy identifies the required pipeline
   capabilities and evaluates the available model, application, runtime,
   utility, device and asset combinations.
3. Romy validates the selected model against every required pipeline stage:
   architecture/operators, modality, input/output contract, artifact format,
   quantization and precision, dependencies, runtime/build support, hardware
   support, memory and other workload constraints.
4. Romy selects suitable resources dynamically through the connector and
   endpoint registries. A static provider/model menu is not used as the
   capability authority.
5. If a model fails a required stage, Romy marks that pipeline unavailable
   for that model and records the exact reason/evidence. She does not route
   execution through an incompatible combination or imply that an unverified
   fallback is supported.
6. If a required model, tool or utility is missing, Romy can identify the
   missing resource and determine whether it can be acquired or installed
   under its protection level. Acquisition or changes to installed assets
   happen only on the user's request and through the applicable approval
   operation.
7. Execution is submitted through Core's common operation/connector path.
   Native endpoints and translations remain inside the connector integration,
   not in Studio, Manager or client-specific code.
8. Asynchronous work uses Core jobs for progress, cancellation and failure
   reporting where the resource exposes those behaviors. Outputs retain
   artifact references and provenance for the models, applications, utilities
   and settings used.
9. Deletion checks assignments, active jobs, runtime residency and shared
   storage before invoking the provider's native delete operation.

### Current implementation status

The current model/provider implementation is narrower than this target:
Ollama is the only implemented provider lifecycle adapter, the live model
catalogue and assignments use Romy-managed provider inventories, and
external registrations are currently excluded from probing, inventory,
routing and assignments. The connector foundation has an initial Ollama and
llama.cpp profile and limited llama.cpp served-model inventory; its current
execution gate also requires managed ownership. These are current build
limitations, not the intended meaning of external ownership or the four
protection levels. Extend these paths through the agreed connector/API
sequence; do not silently treat current limitations as permanent design.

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

`romyctl router plan --task "..."` and `POST /api/v1/router/plan` are the
current proposal-only router. The target dispatcher evaluates the live
resource inventory and connector facts at request time, checks each candidate
model against the requested pipeline and available hardware/runtime
capabilities, and selects compatible resources dynamically. A pipeline that
fails compatibility is marked unavailable for the affected model with its
reason; unsupported or unverified capabilities are not invented.

The planner is read-only in the current build: it proposes a route and does
not execute workflow jobs. The current router and model assignments are
restricted to Romy-managed endpoints; external resources are not yet included.
That is an implementation gap against the accepted Level 1–4 protection
model, not a permanent exclusion rule. The final dispatcher will use permitted
Level 1/2 resources and usable Level 3 interfaces while respecting the
lifecycle boundary. Runtime labels remain hints, not proof of hardware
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
