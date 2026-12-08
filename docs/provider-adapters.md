# Provider adapters and model catalogue

## Purpose

Romy's model manager is provider-neutral. The API, CLI and future GUI operate
on stable Romy concepts; provider-specific API calls and native model lifecycle
operations remain inside adapters.

The initial `providers.Adapter` contract covers operations for provider
runtimes Romy owns:

- provider metadata and advertised modalities/operations/formats;
- provider-specific model identifier validation;
- version and inventory discovery;
- running-model telemetry;
- user-approved install/pull with progress events;
- provider-mediated deletion.

These operations are invoked only for resources installed or explicitly
imported into Romy's managed environment. A registration, URL or enabled flag
does not establish ownership. Non-owned local resources are observation-only;
Romy does not probe, query, connect to, or use their APIs, CLIs or libraries.

**Discovery creates an opportunity to offer; it does not create permission to
act.** Manage alone offers import of discovered local models and utilities.
The user may decline, import and leave the original in place, or import and
remove the original after the Romy-owned copy is verified. The conversational
Face interface does not initiate import or cleanup.

Romy selects and operates suitable resources on the user's request rather
than through a fixed provider/model menu. Connector-only types may expose
operations supported by the Romy-owned instance without pretending to
implement provider install/delete semantics.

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
Only Romy-owned resources are eligible for assignment or request-time use. A
non-owned resource is not a candidate merely because its interface is
available; it must first be imported through Manage or installed by Romy.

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
modified. The current provider storage implementation does not query external backend
services for model inventory/store information and performs downloads through
Romy-owned runtimes only. This is the required ownership boundary. Non-owned
resources may be observed passively and offered for import in Manage; they are
never queried or used through an external native interface.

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
- model backup/export, the Manage-only source-preserving import workflow with explicit original-retention/removal choice, migration and cross-machine restore;
- unified execution requests across model providers.

The Manage-only import workflow is not implemented in this API slice. Passive
local-resource discovery and user-selected import remain future work. Import
must verify the Romy-owned copy before following the user's separate choice to
leave the original in place or remove it. No general external API/CLI/library
use is part of Romy's design.
