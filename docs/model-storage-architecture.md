# Model storage architecture

## The problem this solves

Romy may connect to several Ollama server instances for different execution targets, and to other model-bearing systems such as ComfyUI, TTS, speech recognition, image/video generation and 3D tools. A pipeline may use several models, but that does not mean every pipeline or every backend needs its own physical copy of every compatible model artifact.

The model manager must distinguish:

1. A **model artifact**: the actual weights/files, identified by provider-specific identity and content digest when available.
2. A **model installation**: that artifact registered and usable by a particular backend/provider.
3. A **backend instance**: a running service endpoint such as one Ollama server.
4. A **runtime residency**: a model currently loaded into RAM or GPU memory by a running process.
5. A **capability assignment**: the Romy function that is configured to use a particular installed model through a backend.

These are different things. A model can be installed once on disk, registered with more than one compatible endpoint, and loaded separately into memory by more than one process. Runtime residency is not a second disk copy.

## Ollama stores

Ollama controls the layout and lifecycle of its model store. Its `OLLAMA_MODELS` environment variable selects the model directory; otherwise Ollama uses its documented platform default. Romy must use Ollama's API for pulls, inventory and deletion instead of manipulating Ollama's internal manifests or blob files directly.

The three legacy endpoints in the supplied Romy source (`11434`, `11435`, `11436`) are three configured server endpoints. Their port numbers do not prove they have three different model stores or three different hardware execution targets.

Romy resolves each enabled backend against the configured provider stores. An explicit backend `storage_path` takes precedence; otherwise a single enabled provider store is the unambiguous mapping. When several stores exist and a backend has no explicit mapping, Romy refuses to guess. The resolved canonical provider + path becomes the store identity, and all enabled backends resolving to that identity are recorded as consumers.

For the ZN2 v12.5 configuration, `ollama-primary` is the single configured Ollama store at `/srv/models/providers/ollama/models`. The CUDA, AMD Vulkan and CPU endpoints are three execution consumers of that one store, not three physical model stores. Store membership is resolved from each live Ollama listener’s `OLLAMA_MODELS` (or `HOME` default), managed runtime environment when stopped, and explicit backend/store mappings. Existing directories are grouped by filesystem device+inode where available; a path-only identity is clearly marked as weaker evidence.

Romy v12.5 Core coordinates its own model-store mutations centrally:

- Installs and deletes for the same resolved store use one cancellable exclusive lock, independent of which endpoint is selected for execution.
- A persistent advisory lock file under Core's state directory also coordinates multiple Core processes that use the same state directory.
- Duplicate active downloads are rejected by store identity + model, not merely backend ID.
- After obtaining the lock, an install rechecks every configured consumer inventory before asking the selected provider endpoint to pull. A successful pull is not marked successful until every consumer can see the installed model.
- Deletion uses the same lock and checks active downloads, assignments and runtime residency across all store consumers before calling the provider API. Assignment writes also participate in the store lock, closing the assignment/deletion race.

The Core lock coordinates jobs and mutations submitted through this v12.5 Romy manager, including duplicate prevention and cross-consumer verification. A second Core with a different state directory or a direct provider API client does not acquire the Core lock. To cover those callers, the Gentoo Ollama 0.40.18 build uses a version-pinned provider patch that acquires `flock(2)` on an open file descriptor for the effective `OLLAMA_MODELS` directory inode. It covers pulls, pushes, creates, blob uploads, copies, deletes and startup repair/prune, and advertises `X-Romy-Model-Store-Lock: flock-directory-v1`. The older `flock-v1` marker is still recognized for discovery compatibility, but its lock-file protocol is a different lock object and does not coordinate with the directory-inode protocol. The tested directory-inode patch is active on the three production ZN2 endpoints through the Portage user-patch build and is included in the Romy-maintained `sci-ml/romy-ollama` ebuild in `romycore`; the renamed ebuild and virtual-provider dependency graph still require fresh Portage validation. Core continues to delegate provider-native operations to Ollama; it does not manipulate manifests/blobs during normal model installs.

The model manager should offer an explicit, planned migration if a user chooses to move an Ollama store. The migration must stop or quiesce the owning service, copy data, verify manifests and content, update service configuration, restart and verify inventory, and retain a rollback path. No automatic relocation is permitted.

## ComfyUI and other file-based model providers

ComfyUI has a different model layout and supports additional model search paths through `extra_model_paths.yaml`. This allows a ComfyUI instance to discover models from a central directory without copying them into every ComfyUI checkout. The central store must preserve ComfyUI's category structure (for example checkpoints, diffusion models, text encoders, LoRAs, VAEs, ControlNet and upscale models).

Other providers must use their documented path configuration or API. Romy must not assume an Ollama GGUF store can be used for ComfyUI, or that a ComfyUI checkpoint can be registered as an Ollama model. The model catalog may unify discovery and assignments, but each provider adapter owns compatibility, installation and registration.

## Storage roles exposed to the user

Model storage is a distinct configurable storage role. It is not implicitly part of the Knowledge Library data root, render staging or long-term creative asset archive.

The first-run wizard and Settings should support:

- **Persistent model store**: the authoritative on-disk location used by a provider when it supports a configurable store.
- **Fast model store/cache**: an optional SSD location for frequently used models or providers that can safely use a cache. It must not be presented as a cache unless the provider has a supported cache/redirect mechanism.
- **Cold model archive**: optional slower storage for models that are retained but not used often. Moving a provider's live model store to this tier may increase load times and must be an explicit choice.

Users may place these roles on one filesystem or separate filesystems. SSD-only systems must work. The current development machine's `/srv/kb` and `/srv/aistor` are examples only; neither path is a universal default.

Because the current `/srv/kb` SSD also hosts Knowledge Library data and a bounded render-staging area, any model store placed there must have a user-configured quota/free-space reserve. Romy must show the estimated model size and the resulting free-space impact before a download. Large model downloads must never silently consume space reserved for the Knowledge Library.

## Download and deduplication policy

- The user explicitly approves each model installation, target provider and destination.
- Romy queries existing provider inventories before downloading.
- Romy compares known provider identity, digest and file metadata where available; names alone are not proof that two artifacts are identical.
- A download is performed once per authoritative provider store; endpoint selection determines which compatible provider process performs the pull, while Core coordinates all mutations for that store.
- Multiple endpoints sharing a store are registered as consumers; Core verifies inventory on every configured consumer after installation and checks every consumer before deletion.
- Model-store assignments, installs and deletes are coordinated against the same store lock so an assignment cannot race deletion.
- If providers use incompatible artifact formats or storage layouts, separate files are expected and must be explained rather than hidden.
- If a provider requires separate copies, the manager should identify why, show the disk cost, and manage the copies explicitly.
- Deletion is reference-aware: Romy checks all capability assignments and provider consumers before requesting deletion.
- Romy never directly deletes provider-managed blobs or uses hardlinks/symlinks into provider stores unless that provider explicitly documents the arrangement as supported.

## Memory use versus disk duplication

A model's disk artifact and its runtime allocation are separate. Two Ollama server processes may each load the same model into their own RAM/VRAM, even when the model files are stored once. Romy's resource scheduler should track runtime memory per process/backend and avoid implying that sharing disk storage also shares VRAM or RAM residency.

## Store discovery and legacy migration (v12.5)

`GET /api/v1/settings/model-storage/discovery` and `romyctl model-storage discover` are read-only. For local Ollama endpoints they inspect the listener process where permissions permit, resolve `OLLAMA_MODELS` or the provider's `HOME/.ollama/models` default, and group backends by filesystem device+inode. Managed runtime environment is used when a managed process is stopped; configured store mappings are reported as assumptions when the live process cannot be independently inspected. Discovery requests `/api/version` and recognizes both `flock-directory-v1` and the legacy `flock-v1` marker. Absence of either recognized marker is a warning that direct API writers are not confirmed as coordinated by the provider patch.

`romy-store-migrate plan` inventories manifests and hashes every referenced blob in the source and destination, identifies conflicts/corruption and calculates missing bytes without writing files. `romy-store-migrate copy --execute` copies only missing verified content, writes manifests after blobs, re-verifies the destination, and preserves the source. The tool refuses to execute while an Ollama `serve` process uses either store; it does not stop services, remove legacy files, or delete any source data. An interrupted copy can be re-planned and resumed because existing blobs/manifests are reused only after verification. A separate, explicit cleanup decision is required after applications have been verified on the destination.

Romy does not install or modify Ollama provider binaries; the provider patch is delivered through Gentoo packaging. The patch is active on the three production ZN2 endpoints from the tested Portage user-patch build and is included in the `romycore` `sci-ml/romy-ollama` ebuild. A fresh build and resolver check from the renamed package and imported overlay remain pending. ComfyUI and other providers retain their native storage layout; they are not moved into the Ollama store. Exact digest matches remain logical artifact deduplication; physical sharing is established independently by filesystem identity and consumer inventories.
