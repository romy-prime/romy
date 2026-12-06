# Provider adapters and model catalogue

## Purpose

Romy's model manager is provider-neutral. The API, CLI and future GUI operate on stable Romy concepts; provider-specific API calls and native model lifecycle operations remain inside adapters.

The initial `providers.Adapter` contract covers:

- provider metadata and advertised modalities/operations/formats;
- provider-specific model identifier validation;
- version and inventory discovery;
- running-model telemetry;
- user-approved install/pull with progress events;
- provider-mediated deletion.

`providers.Registry` registers adapters by provider ID. A backend can only be registered if its provider adapter is present in the current Romy build. `NewServiceWithProviders` allows a build to supply its available adapters without changing model-management logic. The convenience `NewService` currently registers the Ollama adapter.

## Catalogue identity rules

A catalogue entry represents a model artifact, not a physical store or a running process.

- If an adapter reports a digest, Romy groups only exact digest + format matches.
- If no digest is available, the fallback identity includes provider ID and provider-native model ID; names alone are not sufficient to merge across providers.
- Each installation retains provider, backend ID and provider-native model ID.
- If an exact artifact appears in multiple providers, the catalogue lists all providers and installations. This is a logical deduplication only; it does not imply that providers share physical files or that their stores can be hardlinked.
- Different digests remain separate artifacts even when names match.

## Capabilities and assignment

Capability IDs are stable application contracts. The current `recommended_providers` metadata is a recommendation, not a permanent allow-list. Assignment checks that the selected adapter advertises the required modalities, validates the provider-native model ID, and confirms the model is installed on the selected backend.

The first implementation only has an Ollama adapter. Its optional text-generation interface is used by the internal task router; this is not yet the full unified inference execution contract. Execution adapters and richer per-model capability discovery will be added as providers are integrated.

## Model storage

The user selects one top-level model-storage root. Provider-specific stores can be registered beneath it using the provider's native layout, or registered as external/unmanaged paths. The root is not assumed to be `/srv/models` or any other machine-specific path.

Saving settings is non-destructive. `model-storage prepare --yes` creates only configured managed directories and never moves files. External/read-only stores are inspected but not created or modified. Provider-specific model downloads must still use that provider's supported API or installation mechanism.

## Shared-store coordination boundary

Core resolves endpoints to configured provider stores and coordinates installs, deletes and assignment changes by canonical store identity. These locks cover operations submitted through Romy Core; they do not intercept direct provider API requests. A provider-level lock in a patched Ollama build is the additional protection needed when non-Romy clients can mutate the same store.

## Not yet implemented

- automatic discovery of systemd service environments and existing provider store paths;
- provider-level lock enforcement for all Ollama API clients;
- ComfyUI, llama.cpp, vLLM, LocalAI, InvokeAI, Diffusers, audio and other provider adapters;
- model backup, import, migration and cross-machine restore;
- unified execution requests across model providers.
