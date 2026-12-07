# Model storage architecture

## The problem this solves

This document defines physical model-store ownership, path resolution and
mutation safety. It does not define the full AI resource inventory or every
permitted way Romy can use a model exposed by another resource.

Romy's accepted protection levels are: Level 1 directly managed by Romy;
Level 2 managed through an adapter; Level 3 detected and utilized without
Romy owning installation/lifecycle; Level 4 catalogued/unsupported. Romy may
inventory and use a Level 3 resource through its permitted connector/API
without taking ownership of its process or native store. Physical store
mutation, provider lifecycle and file layout remain governed by the resource's
protection level and native API. Romy does not directly change another
application's database, model store or workflow.

Several Romy-managed Ollama instances may use different execution targets
while sharing one managed store. Model-store consumer groups below are
specifically for physical-store integrity and mutation coordination; they are
not the same as the broader resource inventory or the set of resources Romy
may use in a pipeline.

The model manager must distinguish:

1. A **model artifact**: the actual weights/files, identified by provider-specific identity and content digest when available.
2. A **model installation**: that artifact registered and usable by a Romy-managed provider.
3. A **backend instance**: a Romy-managed service endpoint such as one Ollama server.
4. A **runtime residency**: a model currently loaded into RAM or GPU memory by a running process.
5. A **capability assignment**: the Romy function that is configured to use a particular installed model through a backend.

These are different things. A model in a Romy-managed store can be installed once on disk, registered with more than one compatible Romy-managed endpoint, and loaded separately into memory by more than one process. Runtime residency is not a second disk copy. External services are not included as consumers.

## Ollama stores

Ollama controls the layout and lifecycle of its model store. For a
Romy-managed Ollama runtime, its configured `OLLAMA_MODELS` environment
selects the managed model directory; otherwise Ollama uses its documented
platform default. The current Ollama provider implementation uses the Ollama
API for pulls, inventory and deletion only on managed runtimes and does not
query external Ollama services or inspect their model stores. This is a
current provider/store implementation boundary, not a rule excluding
externally managed resources from Romy's wider connector inventory or
request-time use where a permitted interface is available.

The three legacy endpoints in the supplied Romy source (`11434`, `11435`, `11436`) are three configured server endpoints. Their port numbers do not prove they have three different model stores or three different hardware execution targets.

Romy resolves only enabled backends explicitly registered as managed against the configured provider stores. An explicit managed backend `storage_path` takes precedence; otherwise a single enabled provider store is the unambiguous mapping. When several stores exist and a managed backend has no explicit mapping, Romy refuses to guess. The canonical provider + path becomes the managed store identity, and only managed backends resolving to that identity are recorded as consumers. External registrations are not path-resolved and never join a managed consumer group.

For the ZN2 v12.5 configuration, `ollama-primary` is the single configured
Ollama store at `/srv/models/providers/ollama/models`. The CUDA, AMD Vulkan
and CPU endpoints are three execution consumers of that one store, not three
physical model stores. While a managed Ollama runtime is running, Romy resolves
the effective store from that managed listener's `OLLAMA_MODELS` or `HOME`
environment. When stopped or not inspectable, it uses the managed runtime's
configured environment, explicit managed backend path or one unambiguous
managed provider-store mapping. A live/configured mismatch is reported, with
the managed listener's actual path authoritative. External registrations are
never inspected. Existing managed directories are grouped by filesystem
device+inode where available; a path-only identity is clearly marked as
weaker evidence.

Romy v12.5 Core coordinates its own model-store mutations centrally:

- Installs and deletes for the same resolved store use one cancellable exclusive lock, independent of which endpoint is selected for execution.
- A persistent advisory lock file under Core's state directory also coordinates multiple Core processes that use the same state directory.
- Duplicate active downloads are rejected by store identity + model, not merely backend ID.
- After obtaining the lock, an install rechecks every managed consumer inventory before asking the selected managed provider endpoint to pull. A successful pull is not marked successful until every managed consumer can see the installed model.
- Deletion uses the same lock and checks active downloads, assignments and runtime residency across managed store consumers before calling the managed provider API. Assignment writes also participate in the store lock, closing the assignment/deletion race.

The Core lock coordinates jobs and mutations submitted through this v12.5 Romy manager, including duplicate prevention and cross-consumer verification. A second Core with a different state directory or a direct provider API client does not acquire the Core lock. To cover those callers, the Gentoo Ollama 0.40.18 build uses a version-pinned provider patch that acquires `flock(2)` on an open file descriptor for the effective `OLLAMA_MODELS` directory inode. It covers pulls, pushes, creates, blob uploads, copies, deletes and startup repair/prune, and advertises `X-Romy-Model-Store-Lock: flock-directory-v1`. The older `flock-v1` marker is still recognized for discovery compatibility, but its lock-file protocol is a different lock object and does not coordinate with the directory-inode protocol. The tested directory-inode patch is active on the three production ZN2 endpoints through the Portage user-patch build and is included in the Romy-maintained `sci-ml/romy-ollama` ebuild in `romycore`; the renamed ebuild and virtual-provider dependency graph still require fresh Portage validation. Core continues to delegate provider-native operations to Ollama; it does not manipulate manifests/blobs during normal model installs.

A user may explicitly migrate a Romy-managed Ollama store through a planned, verified procedure. Romy may quiesce and restart only the managed runtime it owns. It must never stop, reconfigure or otherwise change an external service to perform a migration. Importing an external model is a separate, source-preserving operation and must not alter the external service or its workflows.

## ComfyUI and other file-based model providers

ComfyUI has a different model layout and supports additional model search
paths through `extra_model_paths.yaml`. This allows a ComfyUI instance to
discover models from a central directory without copying them into every
ComfyUI checkout. The central store must preserve ComfyUI's category structure
(for example checkpoints, diffusion models, text encoders, LoRAs, VAEs,
ControlNet and upscale models).

Each provider/application must be integrated through its documented native
interface and actual resource profile. Romy may use an available Level 3 API,
CLI or library without managing that resource's installation or process
lifecycle. Installation, update, deletion and native store mutation remain
restricted to the management level and operations Romy owns. Romy must not
assume an Ollama GGUF store can be used for ComfyUI, or that a ComfyUI
checkpoint can be registered as an Ollama model. The catalogue may unify
artifact metadata while preserving format, provider identity, compatibility
and installation references. Each connector/provider integration records its
native compatibility and lifecycle behavior; external resources are not
silently adopted or directly modified.

## Storage roles exposed to the user

Model storage is a distinct configurable storage role. It is not implicitly part of the Knowledge Library data root, render staging or long-term creative asset archive.

The first-run wizard and Settings should support:

- **Persistent model store**: the authoritative on-disk location used by a provider when it supports a configurable store.
- **Fast model store/cache**: an optional SSD location for frequently used models or providers that can safely use a cache. It must not be presented as a cache unless the provider has a supported cache/redirect mechanism.
- **Cold model archive**: optional slower storage for models that are retained but not used often. Moving a provider's live model store to this tier may increase load times and must be an explicit choice.

Users may place these roles on one filesystem or separate filesystems. SSD-only systems must work. The current development machine's `/srv/kb` and `/srv/aistor` are examples only; neither path is a universal default.

Because the current `/srv/kb` SSD also hosts Knowledge Library data and a bounded render-staging area, any model store placed there must have a user-configured quota/free-space reserve. Romy must show the estimated model size and the resulting free-space impact before a download. Large model downloads must never silently consume space reserved for the Knowledge Library.

## Download and deduplication policy

- The user explicitly approves each model installation, managed target provider and destination.
- The current Ollama model-download workflow queries inventories from Romy-managed provider runtimes. The wider resource inventory may also contain connector-reported Level 3 resources; those do not become managed-store mutation consumers merely because Romy can use them.
- Romy compares known provider identity, digest and file metadata where available; names alone are not proof that two artifacts are identical.
- A download is performed once per authoritative managed provider store; endpoint selection chooses which compatible Romy-managed process performs the pull.
- Only Romy-managed endpoints sharing a store are registered as consumers; Core verifies inventory across those managed consumers after installation and before deletion.
- Model-store assignments, installs and deletes are coordinated against the same store lock so an assignment cannot race deletion.
- If providers use incompatible artifact formats or storage layouts, separate files are expected and must be explained rather than hidden.
- If a provider requires separate copies, the manager should identify why, show the disk cost, and manage the copies explicitly.
- Deletion is reference-aware: Romy checks all Romy capability assignments and managed provider consumers before requesting deletion.
- Romy never directly deletes provider-managed blobs or uses hardlinks/symlinks into provider stores unless that provider explicitly documents the arrangement as supported.

## Memory use versus disk duplication

A model's disk artifact and its runtime allocation are separate. Two Ollama server processes may each load the same model into their own RAM/VRAM, even when the model files are stored once. Romy's resource scheduler should track runtime memory per process/backend and avoid implying that sharing disk storage also shares VRAM or RAM residency.

## Store discovery and legacy migration (v12.5)

`GET /api/v1/settings/model-storage/discovery` and `romyctl model-storage discover`
are physical-store diagnostics, not the full AI resource inventory. They
resolve store identity only for Romy-managed provider runtimes from their
configured runtime environment and managed store mappings. The current
implementation does not inspect external registrations' process, API or
model paths and does not include them in managed-store consumer groups.
That restriction applies to physical-store path resolution and mutation
coordination; it does not prohibit Romy from separately inventorying or using
a Level 3 resource through its permitted connector interface. Provider-lock
verification is performed only against running Romy-managed Ollama runtimes
and recognizes `flock-directory-v1` and the legacy `flock-v1` marker.

`romy-store-migrate` is an explicit whole-store migration/copy utility, not the
per-model external import workflow. Its plan inventories manifests and hashes
referenced blobs without writing files; its approved copy preserves the source
and refuses to run while an Ollama `serve` process uses either store. It never
stops, reconfigures or deletes an external service or its data. An interrupted
copy can be re-planned and resumed because existing blobs/manifests are reused
only after verification. A separate, explicit cleanup decision is required
after applications have been verified on the destination.

Romy does not install or modify Ollama provider binaries; the provider patch is
delivered through Gentoo packaging. The patch is active on the three production
ZN2 endpoints from the tested Portage user-patch build and is included in the
`romycore` `sci-ml/romy-ollama` ebuild. A fresh build and resolver check from
the renamed package and imported overlay remain pending. ComfyUI and other
providers retain their native storage layout; they are not moved into the
Ollama store. Exact digest matches remain logical artifact deduplication;
physical sharing is established independently by filesystem identity and
consumer inventories.
