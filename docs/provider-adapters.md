# Provider adapters and model catalogue

## Purpose

Romy's model manager is provider-neutral. The API, CLI and future GUI operate on stable Romy concepts; provider-specific API calls and native model lifecycle operations remain inside adapters.

The initial `providers.Adapter` contract covers operations for provider
runtimes whose lifecycle Romy explicitly owns:

- provider metadata and advertised modalities/operations/formats;
- provider-specific model identifier validation;
- version and inventory discovery;
- running-model telemetry;
- user-approved install/pull with progress events;
- provider-mediated deletion.

These operations describe the current `providers.Adapter` lifecycle
contract. They are only invoked for provider runtimes whose relevant lifecycle
Romy owns. This provider-specific contract is not the whole resource connector
system and must not be used to decide whether every external resource can be
inventoried or utilized.

Romy's accepted protection levels classify all selected AI resources:
Level 1 is directly managed by Romy; Level 2 is managed through an adapter;
Level 3 is detected and utilized without Romy owning installation/lifecycle;
Level 4 is catalogued/unsupported. The unified resource inventory includes
resources at every level. An external lifecycle owner does not automatically
prohibit a connector from safely probing, inventorying or using an explicitly
available API, CLI or library interface. That use is governed by the connector's
declared/verified capabilities and operation permissions. Romy must not
silently adopt, stop or mutate an external process, database, model store or
workflow.

Romy selects and operates suitable resources on the user's request rather
than through a fixed provider/model menu. The provider lifecycle adapter
remains responsible for native model install/delete where Romy has the
required ownership. Other connector types can expose read-only inventory or
execution without pretending to implement provider install/delete semantics.

**Current implementation limitation:** the current provider/model paths still
treat external backend registrations as awareness-only and restrict normal
model inventory, routing and assignment to Romy-managed runtimes. That behavior
is the state of this implementation, not the accepted target for the wider
connector/resource inventory.

`providers.Registry` registers adapters by provider ID. A backend can only be registered if its provider adapter is present in the current Romy build. `NewServiceWithProviders` allows a build to supply its available adapters without changing model-management logic. The convenience `NewService` currently registers the Ollama adapter.

## Catalogue identity rules

A catalogue entry represents a model artifact, not a physical store or a running process.

- If an adapter reports a digest, Romy groups only exact digest + format matches.
- If no digest is available, the fallback identity includes provider ID and provider-native model ID; names alone are not sufficient to merge across providers.
- Each managed installation retains provider, backend ID and provider-native model ID.
- If an exact artifact appears in multiple providers, the catalogue lists all providers and installations. This is a logical deduplication only; it does not imply that providers share physical files or that their stores can be hardlinked.
- Different digests remain separate artifacts even when names match.

## Capabilities and assignment

Capability IDs are stable application contracts. The current `recommended_providers`
metadata is a recommendation, not a permanent allow-list. In this build,
assignment checks the selected managed adapter's advertised modalities,
provider-native model ID and installed inventory; external registrations
cannot be assignment targets.

Romy's target dispatcher evaluates a model against the requested pipeline,
not merely against a capability label or provider. It checks all required
stages, modalities, operations, artifact formats, operators, runtime/device
support and resource constraints. If a model cannot satisfy a stage, Romy
marks that pipeline unavailable for that model and records the reason.
A resource may be usable at Level 3 without becoming a lifecycle-managed
provider. This request-time compatibility and Level 3 assignment/use path is
not yet implemented in the current provider-only assignment API.

The first implementation only has an Ollama adapter. Its optional text-generation interface is used by the internal task router; this is not yet the full unified inference execution contract. Execution adapters and richer per-model capability discovery will be added as providers are integrated.

## Model storage

The user selects one top-level model-storage root. Provider-specific stores can
be registered beneath it using the provider's native layout, or registered as
external/unmanaged paths. This is a filesystem registration, not permission
to manage an external provider service. `ProviderModelStore.Managed` controls
whether a path is derived beneath the model root; `ReadOnly` controls writes
to that path. These fields do not change `ProviderRuntime.Management`. The
root is not assumed to be `/srv/models` or any other machine-specific path.

Saving settings is non-destructive. `model-storage prepare --yes` creates only
configured managed directories and never moves files. External/read-only
filesystem stores are inspected as configured paths but are not created or
modified. The current provider storage implementation does not query external
backend services for model inventory/store information and performs downloads
through Romy-managed runtimes only. This is a current implementation boundary.
The wider connector design may inventory and utilize an external resource via
its authorized native interface without taking ownership of its process or
storage. Romy must use the owning connector/provider API for any supported
operation and must not directly mutate another application's database or
native model store.

## Shared-store coordination boundary

Core resolves only Romy-managed endpoints to managed provider stores and
coordinates installs, deletes and assignment changes by canonical store
identity. External services are never added as store consumers. These locks
cover operations submitted through Romy Core; they do not intercept direct
provider API requests. A provider-level lock in a patched Ollama build is the
additional protection needed when non-Romy clients can mutate the same managed
store.

## Not yet implemented

- automatic discovery of systemd service environments and existing provider store paths;
- provider-level lock enforcement for all Ollama API clients;
- ComfyUI, llama.cpp, vLLM, LocalAI, InvokeAI, Diffusers, audio and other provider adapters;
- model backup/export, the dedicated source-preserving external model-import workflow, migration and cross-machine restore;
- unified execution requests across model providers.

The dedicated external model-import workflow is not implemented in this API
slice. Keep that fact separate from the broader connector target: resource
discovery and safe interface use across Levels 1–3 are part of Romy's inventory
and request-time operation design, while model-store/process lifecycle
mutations remain restricted by the resource's protection level and
operation-specific authorization.
