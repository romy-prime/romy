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

These adapter operations are never applied to an external service registration.
External registrations are awareness-only: Core does not probe, inspect,
enumerate, route to, assign, install through, delete from, or manage them. The
only permitted external interaction is a distinct, explicitly approved model
import into Romy's managed store. That import must preserve the source service,
source models and all of its workflows; it is not a provider lifecycle action.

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
metadata is a recommendation, not a permanent allow-list. Assignment checks
that the selected managed adapter advertises the required modalities,
validates the provider-native model ID, and confirms the model is installed on
the selected managed backend. External registrations cannot be assignment
targets.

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
modified. External backend services are not queried for model inventory or
store information. Provider-specific model downloads must use the supported
API of a Romy-managed runtime.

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
slice. It must be added as a separate explicit operation; the regular probe,
inventory, install, delete, routing and assignment paths must remain managed-
runtime-only.
