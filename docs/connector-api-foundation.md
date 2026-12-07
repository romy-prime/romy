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

The registry must not expose secrets in descriptions or diagnostics. Native endpoint URLs and methods are configuration/adapter data, not hard-coded in Studio, Manager, CLI or other service clients.

A connector instance may expose several native endpoints for different operations. Multiple connector instances may implement the same Romy operation. Selection is a routing decision based on capability, health, policy and caller context—not on a hard-coded provider name.

## Lifecycle and ownership

API capability and process ownership are independent.

A connector instance can be externally managed or Romy managed. Ownership determines whether Romy may start, stop, update or otherwise administer the application. It does not determine whether Romy may use an explicitly configured API endpoint.

Each lifecycle action must be separately declared and authorized. A connector that supports inference but not model installation must remain usable for inference. A connector that exposes model deletion must not make deletion available unless the instance policy and caller authorization permit it.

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
5. Expose the same Core operations through REST/OpenAPI, MCP, CLI, Manager and Studio; these clients must not implement connector-specific translations.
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
- Connector health and capability observations do not imply lifecycle ownership.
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
