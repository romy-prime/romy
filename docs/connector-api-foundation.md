# Connector API foundation

## Purpose

Define one connector contract that lets Romy discover, describe, validate and use different services through common Romy operations while preserving each service's native behavior.

A connector can represent a model runtime, image workflow engine, speech service, media tool, knowledge service or another application. The contract is not limited to model providers.

The connector API is the first layer of the integration. Connector implementations and the central endpoint registry are built against it; clients and Romy subsystems do not call native connector endpoints directly.

## Required separation

The design has four distinct responsibilities:

1. **Connector definition** — durable facts about a connector type: identity, protocol, supported operations, modalities, schemas, endpoint patterns, requirements and known limitations.
2. **Connector adapter** — executable implementation that communicates with a particular native API and translates between native and Romy request/response contracts.
3. **Connector instance state** — configured instance facts and observed runtime state: address, credentials reference, version, reachability, discovered resources, verified capabilities and last verification.
4. **Endpoint registry** — the central mapping from Romy operations to the correct connector instance and its native endpoint, including request/response translation and routing policy.

These responsibilities must not be collapsed into one provider interface or one static manifest. A definition describes what a connector can support; an instance observation establishes what is available now; an adapter performs the work; the endpoint registry resolves where and how to send it.

## Common connector contract

Every connector definition must identify:

- stable connector type ID and display name;
- connector category, such as inference, image-generation, speech, media-processing or knowledge;
- supported API protocol(s) and version constraints;
- operations it implements, with stable Romy operation IDs;
- input and output schemas for each operation;
- modalities and resource types it can consume or produce;
- native endpoint bindings and any required request/response transformations;
- authentication method requirements, represented as references to secrets rather than secret values;
- configuration requirements and defaults;
- declared limitations, incompatibilities and unsupported operations;
- lifecycle capabilities, described separately from API capabilities.

An operation declaration must state whether support is native, translated, conditional or unsupported. Unsupported operations are explicit; absence of an operation must never be interpreted as support.

## Capability and verification states

Keep declaration and observation separate.

- **declared** — the connector definition says the operation is supported.
- **detected** — discovery found evidence that the instance exposes it.
- **verified** — Romy successfully exercised a safe validation for it.
- **unavailable** — the operation is known not to be available on this instance/version.
- **unknown** — Romy has insufficient evidence.

Runtime observations record timestamp, connector instance, connector version, evidence source and any failure detail. A failed probe must not erase the connector's declared capabilities; it changes the instance's observed state.

Never advertise a capability to a caller as currently usable solely because it is declared.

## Common operation model

Romy owns the common operation names and schemas. Initial operation families:

- `connector.health` — reachability and readiness;
- `connector.describe` — definition and instance metadata;
- `capability.list` — declared and observed capabilities;
- `resource.list` — resources the connector can actually enumerate;
- `inference.generate` — text/chat generation where supported;
- `inference.embed` — embedding generation where supported;
- `media.generate` — media generation where supported;
- `job.submit`, `job.get`, `job.cancel` — asynchronous work where supported.

This list establishes the naming convention and initial operation families, not a claim that every connector implements them. Operation schemas must be versioned and typed. Connector-specific optional parameters belong in a typed extension area or adapter-specific schema; they must not silently alter common fields.

Operations should be added to the common contract only when their semantics can be stated consistently across more than one integration or when they are a clearly named generic capability family. Do not force unrelated native operations into a misleading common operation.

## Translation rules

For each supported operation, an adapter owns:

- native endpoint selection and HTTP/RPC details;
- native request construction from the validated Romy request;
- streaming, polling or synchronous execution behavior;
- native response and event conversion into Romy response types;
- native error classification and safe error detail;
- timeouts, cancellation and retry semantics supported by that connector.

Translation must preserve meaningful native information. Romy may normalize common fields, but must not discard connector-specific data needed for advanced use. Native extensions remain namespaced by connector type and version.

## Endpoint registry contract

The endpoint registry is the only routing authority for connector traffic. It resolves:

- Romy operation ID and contract version;
- connector type and configured instance;
- selected native endpoint and HTTP/RPC method;
- request and response translation implementation;
- authentication/secret reference;
- timeout, streaming and retry policy;
- current verification state and routing eligibility.

The registry must not expose secrets in descriptions or diagnostics. Native endpoint URLs and methods are configuration/adapter data, not hard-coded in Romy-Face, RomyCore's native interface, `romyctl` or other clients.

A Romy-owned connector instance may expose several native endpoints for different operations. Multiple owned instances may implement the same Romy operation. Selection is a routing decision among Romy-owned instances based on verified capability and compatibility—not on a hard-coded provider name. Non-owned resources are not endpoint candidates.

## Ownership and observation boundary

Romy is self-contained and owns the complete lifecycle of the resources she
installs or explicitly imports into her managed environment. She may interact
with and use only resources she owns. Ownership covers installation,
configuration, operation, monitoring, updates, repair, storage and removal;
it is not merely permission to connect to an endpoint.

Romy may passively observe the presence and basic identifying metadata of a
non-owned local resource. That observation does not permit health checks,
API/HTTP requests, CLI execution, library calls, model loading, private
application/store/workflow inspection, connection, inference, inventory
queries, routing, assignment, operational monitoring or lifecycle changes.

**Discovery creates an opportunity to offer; it does not create permission to
act.** Manage is the only place to offer import of a discovered local model,
utility or application. The user chooses whether to decline, import and leave
the original installation in place, or import and remove the original after
Romy verifies the imported copy is complete and usable. The conversational
Face interface does not offer or initiate import/cleanup. Import establishes
ownership only over the imported copy; it does not transfer ownership of the
original.

Connector definitions may describe what Romy can do with a resource type.
They do not authorize interaction with a particular non-owned instance.
Connector execution, model inventory, health checks and endpoint resolution
are available only for Romy-owned instances. No Level 1–4 authority model,
equivalent tier system or separate external API-use permission layer exists.

## Initial comparison: existing Ollama and llama.cpp

The existing repository contains an Ollama-specific HTTP client and an Ollama adapter. The client currently uses native Ollama routes for version, model inventory, running models, model details, generation, pull and deletion. The adapter advertises text, vision-input and embeddings modalities and currently combines discovery, model lifecycle and optional text generation.

This is useful existing functionality, but it is not the final general connector contract. Its required `Adapter` interface includes model pull and deletion, which cannot be required of every connector.

llama.cpp is the second comparison target. Its server exposes its own health/model and inference surfaces, including OpenAI-compatible routes in supported configurations. The connector definition must record the exact endpoints and behavior supported by the selected llama.cpp version/build. Do not infer that its model inventory, installation, deletion, multimodal or lifecycle behavior is equivalent to Ollama.

The comparison will identify:
- common operation semantics both can implement;
- operations supported by only one;
- native endpoint and schema differences;
- information available only from one connector;
- version/build-dependent or runtime-dependent behavior.

Do not add llama.cpp by pretending it implements Ollama's full model lifecycle.

## Implementation sequence

1. Establish and test the versioned connector definition and operation contract.
2. Describe Ollama and llama.cpp against that contract using verified native API facts.
3. Implement the connector adapter boundary and integrate both connectors with Romy Core.
4. Implement the central endpoint registry and route Romy operations through it.
5. Expose the same Core operations through REST/OpenAPI, MCP, CLI, RomyCore's native interface and Romy-Face; these clients must not implement connector-specific translations.
6. Extend the same contract to non-model applications and services.

## Non-goals for this first increment

- Do not redesign the model catalogue or model storage.
- Do not remove or silently change the existing Ollama behavior.
- Do not add a speculative universal schema for every future application.
- Do not make every connector support every operation.
- Do not add direct native endpoint access to user-facing clients.
- Do not change runtime ownership or process supervision as part of the connector API definition.

## Acceptance criteria for the contract

- A connector can declare a useful subset of operations without implementing unrelated lifecycle methods.
- Romy can distinguish declared, detected, verified, unavailable and unknown capability states.
- Every common operation has a versioned request and response contract.
- Each native endpoint mapping and translation is owned by the connector integration and registered centrally.
- Native-only features and response data remain accessible without contaminating common fields.
- Static connector-type descriptions may be displayed as metadata. Runtime health, endpoint verification and observed capabilities are obtained only from Romy-owned instances.
- A caller can ask Romy to perform a common operation without knowing the connector's native URL, route, payload or response format.


## Implemented foundation slice

The current branch now contains the first executable portion of this design:

- `internal/connectors` provides a versioned connector definition model and an immutable, validated registry. Connector facts live in separate embedded JSON profiles under `internal/connectors/profiles/`, with source-document references retained in each profile.
- Built-in type profiles describe Ollama and llama.cpp native endpoint mappings, request/response translation labels, conditional support and known limitations.
- The profiles do not claim that a service is reachable. Model-dependent image/audio/embedding support is not advertised as unconditional.
- Core exposes `GET /api/v1/connector-types` and `GET /api/v1/connector-types/{type_id}`.
- Core exposes read-only configured-instance views at `GET /api/v1/connectors` and `GET /api/v1/connectors/{id}`. These are projections of configured backend records, not a second instance database.
- `GET /api/v1/connectors/{id}/capabilities` returns declared support separately from observed state. Until an operation is safely probed, observed state remains `unknown`.
- Connector instance responses remove URL user information so credentials embedded in a configured URL are not returned by these endpoints.
- The existing provider adapter and model lifecycle paths have not been replaced. The new registry currently describes connector facts; native request execution and runtime verification are the next implementation increments.

The Go tests added with this slice cover definition validation, defensive copies, endpoint profile mapping, declared-versus-observed capability state and URL credential redaction. They have not yet been executed in this environment.

## Historical resume checkpoint — 2026-12-07 (superseded)

**Working branch:** `feature/connector-api-foundation`  
**Branch HEAD:** deliberately not pinned in this historical checkpoint; always read the live branch ref before resuming.  
**Base:** `feature/romy-manager-qt6-foundation` at `43e111f66bc0ef60c016187a3b27ac4877c02167`

### Saved state

The connector-definition and read-only Core API foundation described above is committed on this branch. The latest implementation files are:

- `internal/connectors/definitions.go` and `internal/connectors/definitions_test.go`
- `internal/connectors/profiles/ollama.json`
- `internal/connectors/profiles/llama-cpp.json`
- `internal/httpapi/server.go` and `internal/httpapi/routing_test.go`
- `api/openapi.yaml`

The Ollama and llama.cpp profiles are embedded, validated definitions. Core exposes connector type profiles, configured connector-instance projections and declared-versus-observed capability views. Existing provider/model lifecycle code remains in place. No native connector request execution or runtime verification has been implemented yet.

### Verification status

Profile JSON was fetched and parsed successfully during implementation. Go tests were added but **have not been run**. A local checkout could not be obtained because the environment could not resolve GitHub; do not treat the tests as passing. Re-run formatting, compilation and the relevant Go test suite from a working checkout before relying on the implementation.

### Exact next work

Resume by inspecting the current implementations—not by redesigning the contract or repeating the completed foundation:

1. Inspect `internal/providers/ollama.go`, `internal/ollama/client.go`, `internal/app/service.go`, and the backend configuration types/migrations.
2. Implement the connector adapter/execution boundary and central operation routing in Core. Keep native endpoint translation inside connector integrations; REST, MCP, CLI, RomyCore's native interface and Romy-Face should call the same Core operations.
3. Enforce the owner boundary at Core: only Romy-owned instances may be queried or executed. Non-owned resources are passive observation metadata only. Do not introduce Level 1–4 tiers, an external API-use permission layer or any other exception to the ownership requirement.
4. Start with operations genuinely supported by both profiles, then add connector-specific/conditional operations without inventing equivalence. In particular, do not give llama.cpp Ollama-style model pull/delete semantics.
5. Add execution, routing, authorization, error/timeout and capability-verification tests. Keep declared capability separate from detected/verified instance state.

**Resume from this branch and this checkpoint.** The GitHub repository is authoritative; inspect the branch's current files and status before making further changes. Do not infer that this note means the unimplemented steps above are complete.

## Scope clarification — 2026-12-07

The connector API is being designed for the full selected Romy AI ecosystem, not only Ollama and llama.cpp. The two existing profiles are the initial contract-validation slice. The selected Yes/Maybe resources and their per-family API requirements are recorded in [`docs/ai-ecosystem-api-scope.md`](ai-ecosystem-api-scope.md).

The shared API must cover inference, media generation, speech/audio, embeddings and retrieval, model-source discovery, artifact inspection/conversion/quantization, and application/workflow/agent frameworks for resources Romy owns. Non-owned local resources remain observation-only; the Manage-only import workflow is the transition into Romy's ownership. Integration mechanisms include service APIs, CLI tools, libraries, isolated runtimes, repositories and artifact handlers; not every resource is a network server.

Continue with one common Romy operation contract and connector facts/adapters that declare the supported subset and translate native differences. Build integrations incrementally, starting with the existing proof slice and then adding resources that expand inventory coverage. Do not treat the first two profiles as the whole intended API, and do not attempt to implement every selected resource in one step.


## Execution boundary — initial Core seam

The current implementation adds an executable boundary without replacing the provider lifecycle interface:

- `internal/connectors/execution.go` defines a connector `Adapter` and `ExecutionRegistry`. The adapter is not required to implement model pull, deletion or process management.
- The registry resolves an instance's connector definition, checks that the requested operation is declared, and dispatches to the matching adapter.
- Unsupported operations are rejected. Conditional operations are also rejected until Core has instance-specific verification; a profile declaration alone does not authorize execution.
- `internal/app/connectors.go` resolves connector instances but dispatches operations only for Romy-owned instances. Configured/enabled state and a connector definition do not grant permission to interact with a non-owned endpoint.
- `ListModels` and `ModelCatalogue` include inventories only from Romy-owned provider runtimes. `ModelInventoryAdapter` is also restricted to Romy-owned instances. Non-owned endpoints are never queried and do not enter the model catalogue.
- `ProbeBackend`, model-store/process discovery, lifecycle mutations, assignments, connector execution and task-router candidates all enforce the ownership boundary. Non-owned resources remain passive metadata only.
- `NewServiceWithAdapters` allows provider lifecycle adapters and connector operation adapters to be supplied independently.

This execution boundary is internal to Core. Connector adapters and public operation routes may be used only for Romy-owned instances. The configured endpoint and declared operation contract are never sufficient authority for external use.

Tests cover registry construction, definition/operation resolution, dispatch, conditional and unsupported rejection, malformed JSON, adapter errors, context cancellation, and Core ownership checks. External-dispatch and external-inventory tests assert rejection and zero requests. GitHub Actions Go tests run #13 passed on commit `94af541a646af585bc38e09d7ca3727134b66e80`.


## First shared operation: `inference.generate`

The first end-to-end connector operation is a synchronous, non-streaming text completion. Its deliberately small common request is:

- `model` and `prompt` (required);
- optional `temperature`, `top_p`, `max_tokens` and `stop`.

The normalized response contains `text`, `done`, an optional `finish_reason`, and token usage when the native service reports it. The request validator checks common invariants; connector-specific limits remain native API errors.

Native translations:

- **Ollama** uses `POST /api/generate`, sets `stream: false`, maps `temperature`, `top_p`, `stop` into `options`, and maps `max_tokens` to `options.num_predict`. The native `response`, `done`, `done_reason` and evaluation counts are normalized.
- **llama.cpp** uses `POST /v1/completions`, sets `stream: false`, passes the common sampling fields using the OpenAI-compatible names, and normalizes the first choice and usage object.

Both mappings are based on the connector's documented native surfaces; see the Ollama API documentation and llama.cpp server README in the respective profile source references. The `inference.generate` operation does not include chat messages, system prompts, streaming events, image/audio input, structured output, or arbitrary native extensions. Those require separate typed contracts and tests rather than implicit fields in this request.

Core exposes the typed operation at `POST /api/v1/connectors/{id}/inference/generate`. Dispatch requires a Romy-owned instance, a declared native/translated operation, an installed adapter and its registered versioned request/response contract. A configured/enabled endpoint is not an API-use gate bypass. Conditional capabilities remain blocked until instance-specific verification. Model inventory, inference, model installation/deletion and model-to-pipeline suitability remain distinct capabilities; connector support for one does not imply the others.

The OpenAPI contract is updated in `api/openapi.yaml`. Mock HTTP tests cover both request translations, normalized responses, invalid request rejection and the Core route. The full Go test suite was executed successfully on the isolated development worktree on 2026-12-07.


## Connector model inventory in the existing catalogue

The connector boundary has an optional `ModelInventoryAdapter` capability.
It is invoked only for Romy-owned instances and remains separate from
`providers.Adapter`: it returns read-only model resources and does not
implement version management, installation, deletion, running-model
lifecycle or assignments.

The llama.cpp adapter may use **GET `/v1/models`** only when the server
instance is Romy-owned. Its inventory is limited to the model served by that
server endpoint. The returned model ID/alias is preserved as the catalogue
model ID; reported byte size and parameter count are carried through when
available. Metadata may be absent while a model is loading, so the model can
still be listed without inventing size, parameter count, digest, format,
family or quantization.

The server's `/props` endpoint is not used as a model inventory endpoint.
Standard llama.cpp single-model `/v1/models` is not treated as a scan of every
model file on disk. Router-specific model cache/catalogue endpoints are a
separate future integration and are not inferred from the single-model server
contract.

Core adapts connector resources into the existing `providers.ModelArtifact`
input only at the `ListModels`/catalogue boundary. The existing
`internal/modelcatalog.Build` rules remain authoritative. Non-owned
registrations are excluded before any inventory call and do not enter the
executable model catalogue. Their passive identifying metadata may instead be
shown as Manage import candidates. Install/delete still require Romy's own
provider lifecycle adapter.

RomyCore's native interface continues to call
`GET /api/v1/models/catalog` and render `catalogue.entries` through its
existing catalogue view. The catalogue contains only Romy-owned model
inventories. A model becomes eligible for Romy's operations only after Romy
installs it or the user explicitly imports it into her managed environment.
The legacy internal task-router candidate path is also managed/owned-only.
Tests assert that external Ollama and llama.cpp endpoints receive no inventory
or inference requests.

## Historical handoff — 2026-12-07 (superseded)

This section supersedes the older pinned-HEAD checkpoint above. The branch name is
a useful resume location, not a permanent commit identity. Verify the live GitHub
branch head and inspect the current source before continuing.

### Project authority and reading order

1. Read `docs/project-governance.md` first. It is the one project-wide rulebook.
2. Read the Implementation order in `docs/architecture-status.md`; it controls
   project priority and must not be silently reordered.
3. Read `docs/build-status.md` for verified implementation and test status.
4. Use this document for connector contract and implementation details, and
   `docs/ai-ecosystem-api-scope.md` for the owner-selected ecosystem scope.
   `docs/manager-api-map.md` is a RomyCore native-interface/API reference, not a competing
   rulebook or project-wide source of authority.

### Connector work position

The initial common connector contract is implemented for `inference.generate`
v1, including operation-bound request/response schema references. The
previous external inventory and execution behavior has been removed because
it violated the owner's full-lifecycle rule. Core now rejects non-owned
instances before inventory or operation dispatch. The rewritten tests assert
that external Ollama and llama.cpp endpoints receive no requests. GitHub Actions
Go tests run #13 passed on source commit `94af541a646af585bc38e09d7ca3727134b66e80`.

Continue the agreed connector sequence without reopening settled design:

1. Expand the common operation contract incrementally to the next required
   operations; do not infer support for operations without typed contracts.
2. Integrate passive local-resource discovery and the Manage-only import
   workflow. Preserve the user's explicit choice to leave the original in
   place or remove it after the Romy-owned import is verified.
3. Centralize native endpoint mappings, operation access and translation in
   the endpoint registry. Clients and Romy subsystems use Core operations,
   never connector-specific native routes.

The wider ecosystem scope is recorded in `docs/ai-ecosystem-api-scope.md`.
Implement incrementally; do not attempt every selected integration at once.
Do not invent ownership tiers, external-use exceptions or a parallel
permission model. Preserve explicit user choice for import and original-source
retention/removal.

The implementation and validation record below supersedes older status notes in this handoff.


## Protected build-layer record — 2026-12-07

This connector phase is the active isolated integration layer under the
project-wide protected-source-tree rule in
[`docs/project-governance.md`](project-governance.md).

- **Phase:** Connector API Foundation
- **Repository:** `romy-prime/romy`
- **Working branch:** `feature/connector-api-foundation`
- **Recorded starting base:** `feature/romy-manager-qt6-foundation` at
  `43e111f66bc0ef60c016187a3b27ac4877c02167`, as recorded in the earlier
  connector checkpoint above.
- **Current branch head after recording the isolation rule:**
  `e4464e4749f57d6526b772f650a3385880d7370a`
- **Protected-source status:** no changes to the base branch or default branch
  were made by this documentation update.
- **Local worktree isolation:** not verified from GitHub. Before the next local
  build or source edit, verify that the active checkout is a separate worktree
  or isolated clone and that its common Git directory/branch do not make the
  protected source checkout a build target. Do not run build cleanup or
  destructive commands until this is established.
- **Validation:** this documentation change is committed; no build or test
  result is implied.

This branch is retained as the phase layer. Its accepted changes must be
consolidated into a later integration layer only after the connector phase is
complete and its validation is recorded. Do not delete this branch as part of
consolidation.

## Second shared operation: `inference.chat`

The common `inference.chat` v1 operation is a synchronous, non-streaming,
text-only conversation request. It is separate from `inference.generate` and
uses ordered messages with `system`, `user` or `assistant` roles. The shared
request also supports the common sampling fields `temperature`, `top_p`,
`max_tokens` and `stop`. The normalized response contains one assistant
message, completion state, finish reason and optional token usage.

Native mappings:

- **Ollama** uses `POST /api/chat`, sets `stream: false`, maps sampling
  options into the native `options` object and normalizes the returned
  `message`, `done`, `done_reason` and evaluation counts.
- **llama.cpp** uses `POST /v1/chat/completions`, sets `stream: false`,
  passes the common messages and sampling fields through its OpenAI-compatible
  request and normalizes the first choice and usage object.

Core exposes the operation at
`POST /api/v1/connectors/{id}/inference/chat`; `romyctl connectors chat`
uses that same Core route. Enabled configured external instances may execute
this typed API operation without Romy taking lifecycle ownership.

This v1 contract deliberately does not include streaming events, tool calls,
tool-role messages, image/audio content, structured output or connector-native
extension fields. Those remain separate typed contracts, not implicit fields
in this request.

## Chat v1 validation boundary

The first chat contract is intentionally narrower than either provider's full
native chat surface:

- One non-streaming request/response per call.
- Text-only `system`, `user` and `assistant` messages.
- One normalized assistant message with `done: true` and optional usage.
- No tool-role messages or tool calls, streaming events, image/audio content,
  structured output or provider-specific extension fields.

The Core route and `romyctl` call the shared operation through the endpoint
registry only for Romy-owned instances. Configured external endpoints are
rejected before any HTTP request; they are not adopted or used.

Automated coverage includes common request/response validation, both native
payload mappings, HTTP adapter execution for owned instances, and Core REST
assertions that external Ollama and llama.cpp endpoints receive no requests.

## Current handoff — 2026-12-08

Owner directive: Romy is self-contained and may interact with or use only
resources she owns across their entire lifecycle. Non-owned local resources
are passive observation metadata only. Discovery creates an opportunity to
offer; it does not create permission to act. Import offers belong in Manage,
not the conversational Face interface. The user chooses whether to decline,
import and leave the original in place, or import and remove the original
after successful verification of the Romy-owned copy.

Source corrections are recorded in commits `bd1c3a6289cfabf8c1724c28776ec37ce103c1b0` (connector execution/inventory gates), `ebe0728c17cf47b9aaf3e8ef220875a56a8f4fab` (no startup probe of an existing listener), and `94af541a646af585bc38e09d7ca3727134b66e80` (remove external process/environment scanning from migration).

## Managed health observations, passive discovery, pipelines & Romy-Face — 2026-12-10

- Added ephemeral, thread-safe in-memory observation tracking (`internal/connectors/observations.go`), optional `HealthCheckAdapter` (`internal/connectors/health.go`), and the `version-response-as-connectivity` response transform (`internal/connectors/translations.go`).
- Exposed `POST /api/v1/connectors/{id}/health` and `romyctl connectors health <id>` strictly for enabled **Romy-managed** runtimes (external registrations return `409 Conflict` with zero outbound requests).
- Added strictly passive local observation (`GET /api/v1/connectors/discover`, zero HTTP probes to non-owned ports), selectable Romy-managed pipelines (`GET /api/v1/pipelines`, `POST /api/v1/pipelines/execute`), and the embedded read/execute **Romy-Face** browser interface (`web/`).
- Updated RomyCore's native Qt 6 interface (`manager/`) with managed connector health checks and passive local observation.
