# Backend and model manager contract

## Ownership boundary

- A backend record identifies a provider adapter and endpoint in Romy's
  configuration. It does not establish that Romy owns the service.
- A provider lifecycle is Romy-managed only when its runtime registration is
  explicitly set to `management: managed`. Missing runtime registration and
  `management: external` both mean external.
- Romy-managed backends are the only provider targets for probes, model
  inventory, catalogue entries, routing, capability assignments, installation
  and deletion.
- An external service is acknowledged for awareness and left alone. Romy does
  not probe its API, enumerate its models, inspect its process or model path,
  include it in routing or assignments, install into it, delete from it, or
  change its lifecycle or other workflows.
- The only permitted interaction with an external source is an explicitly
  approved model import into Romy's own managed model storage. The import must
  leave the source service, its model files and its workflows untouched.
- The model-management design keeps external model import separate from
  provider lifecycle. Import may read only the explicitly selected source
  model and writes a copy into Romy's managed model storage; it must not use
  the source as a runtime, change its service, or alter its other workflows.
- This branch does not yet expose a dedicated per-model import API or Manager
  workflow. The separate `romy-store-migrate` utility copies an entire Ollama
  store with integrity checks; it is not a per-model import feature.

## Managed model lifecycle

For a Romy-managed runtime:

1. Core verifies that the backend has an explicit managed runtime
   registration.
2. Manager may request a provider probe and read the installed model inventory.
3. The user selects a model and a managed target backend.
4. Romy displays the target and managed-store intent and requires approval.
5. A persistent `model.install` job enters the store's exclusive queue.
   Conflicting installs/deletes for that managed store wait, and duplicate
   pulls for the same model/store are rejected.
6. The managed provider endpoint performs the pull. Progress is persisted at
   a bounded rate to avoid frequent disk writes during large downloads.
7. Core verifies the installed model through every managed consumer of that
   store before marking the job successful.
8. The model becomes eligible for capability assignment. Assignment updates
   use the same store lock so they cannot race a deletion.
9. Deletion also uses that lock and checks active pulls, assignments and
   running-model residency across managed consumers before requesting provider
   deletion.

External entries are not candidates for any step above. Their API routes for
probe and model inventory return HTTP 409; model install, delete and
capability assignment are also rejected by Core.

## Managed shared-store coordination

The model manager resolves a provider store only for a backend whose runtime
is explicitly managed by Romy. It uses that managed runtime's configured
environment and explicit configured backend path where applicable; a single
enabled provider-store mapping is a fallback for a managed runtime. The
resulting canonical provider + path identifies the managed physical store.
Ambiguous multi-store mappings are rejected rather than guessed.

Only Romy-managed endpoints resolving to that physical store are consumers.
External service registrations are not resolved to a path, do not join the
consumer set, and are not queried to validate a store mapping.

The `ProviderModelStore.Managed` flag describes whether a filesystem path is
derived from `MODEL_STORAGE_ROOT`; `ReadOnly` describes whether Romy may
write to that registered path. Neither field determines ownership of a
provider service. Service lifecycle ownership is exclusively the
`ProviderRuntime.Management` value. A read-only/external filesystem store and
an external backend service are distinct concepts.

A per-store cancellable exclusive lock covers model pulls, deletes and
assignments. Romy also uses a persistent advisory lock file under the Core
state directory so separate Core processes sharing that state directory
coordinate. Direct API clients and other Core installations with different
state directories do not participate in that application-level lock. The
provider remains responsible for its native store layout and data files.

## Internal task routing

`romyctl router plan --task "..."` and `POST /api/v1/router/plan` ask a small
installed local text model to propose a minimal pipeline using the capability
registry, Romy-managed endpoints, installed managed models, runtime state and
resource telemetry. Core validates every proposed capability, backend,
modality and model against its managed inventory. External services are not
routing candidates and are never queried by the planner. Unsupported
integrations are reported as missing; the router cannot create a provider or
capability by inventing one.

The planner is read-only in this build: it proposes a route and requires
approval, but does not execute the pipeline or create workflow jobs. It is the
API foundation for the future single-window chat dispatcher, not the finished
chat UI or workflow engine.

## Hardware placement

The API stores an execution preference and whether that preference is
verified. A managed backend name or TCP port is not proof of hardware
placement. Hardware/process correlation is limited to Romy-managed provider
runtimes; external processes are not inspected.

On Linux, managed Ollama probes attempt conservative process-to-device
correlation:

- Romy identifies the process listening on the configured loopback TCP port
  for its managed runtime and includes its child runner processes.
- NVIDIA CUDA activity is attributed through `nvidia-smi` per-process compute
  telemetry and PCI bus IDs.
- AMD/other DRM activity is attributed through per-process
  `/proc/<pid>/fdinfo` records, including the DRM PCI device ID, memory
  allocation and engine counters.
- Vulkan physical-device type is matched to a PCI device only when the
  vendor/device identity is unique. This is the evidence used to distinguish
  `igpu` from `gpu`.
- Known Ollama visibility overrides are reported as environment hints. They
  are never accepted as proof of physical execution.

`target_verified` becomes true only when a running model exists and
provider-process activity is attributed to a PCI device whose Vulkan device
type matches the configured target. Ambiguous identities, missing permissions,
missing telemetry, mixed device classes, remote endpoints and unsupported
providers remain unverified. CPU-only placement is not inferred from absence
of GPU telemetry. These checks are diagnostics, not a scheduler or a
guarantee that every token of a multi-device workload ran on one device.

## Runtime identity

Romy does not require one Linux account per provider. In single-user mode,
Romy Core and Romy-managed provider runtimes are intended to run under the same
login account. A system-mode installation is intended to provision one shared
`romycore` service account for Core and all Romy-managed provider runtimes,
with the required device-group access. External distro-managed services keep
their package-defined identity and workflow. See
[`runtime-service-identity.md`](runtime-service-identity.md).

New backend records default to `execution_target=unverified`; that means no
hardware preference has been selected. A user who wants verification must
explicitly configure `auto`, `igpu` or `gpu`. A successful process check
alone does not verify a target.

## Registry evolution

The capability registry is an API contract. Names and IDs must not be inferred
from UI text or guessed by modules. Any renamed legacy capability needs an
explicit migration alias so saved assignments remain understandable.

## Jobs and cancellation

- Model pulls for Romy-managed stores are durable jobs with streamed progress
  and post-download inventory verification across all managed consumers.
- Duplicate pulls for the same model in the same managed store are prevented
  atomically across managed backend IDs.
- Users can request cancellation through
  `POST /api/v1/jobs/{id}/cancel`; the job remains `cancelling` until the
  provider request stops, then becomes `cancelled`.
- A managed backend cannot be removed while one of its jobs is active, and a
  managed model cannot be deleted while its own pull is active.
- Cancellation is currently implemented for model pulls only.

## Provider-neutral catalogue

The provider registry exposes a provider-neutral lifecycle contract. The first
implemented adapter is Ollama. The live catalogue includes only inventory
collected from Romy-managed runtimes, merges only exact digest+format artifacts,
and retains a provider/backend/model reference for each installation. It does
not imply that different providers share physical files. Capabilities expose
recommended providers as suggestions, not a hard-coded allow-list;
assignments also check the selected managed adapter's advertised modalities.

## Current limitations

The initial build has only the Ollama adapter implemented. The Ollama Library
search integration is a best-effort HTML parser. Model backup, export, import,
migration and cross-machine restore remain separate capabilities to implement;
the dedicated source-preserving per-model import API and Manager workflow are
not yet exposed. The existing whole-store migration command is not a substitute.
External sources must not be used through normal backend APIs as a workaround.
Additional provider adapters (ComfyUI, TTS, image/audio/video services and
remote APIs) must be added as separately owned Romy runtimes before their
managed models can participate in normal Romy workflows.
