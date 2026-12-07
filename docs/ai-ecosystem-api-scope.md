# Romy AI ecosystem API scope

**Status:** agreed integration scope and API requirements inventory  
**Branch:** `feature/connector-api-foundation`

This document records the selected ecosystem from the 2026-12-07 planning discussion. It expands the connector API's target beyond the initial Ollama and llama.cpp examples. Those two profiles are the first implementation slice used to prove the contract; they are not the intended limits of the API.

A selection of **Yes** or **Maybe** means the ecosystem item is in Romy's support/integration scope. It does not mean it is installed, implemented, compatible with every device, or tested. The API and registry must report those states separately.

## 1. Confirmed candidate scope

### Inference and serving

| ID | Resource | Decision |
|---|---|---|
| I1 | llama.cpp | Yes |
| I2 | ggml | Yes |
| I3 | Ollama | Yes |
| I4 | LocalAI | Maybe |
| I5 | vLLM | Yes |
| I6 | SGLang | Yes |
| I7 | ONNX Runtime | Yes |
| I8 | OpenVINO | Yes |

### Image and video generation

| ID | Resource | Decision |
|---|---|---|
| G1 | ComfyUI | Yes |
| G2 | InvokeAI | Yes |
| G3 | AUTOMATIC1111 | Yes |
| G4 | Fooocus | No — excluded |
| G5 | Hugging Face Diffusers | Yes |

### Speech, voice and audio

| ID | Resource | Decision |
|---|---|---|
| A1 | whisper.cpp | Maybe |
| A2 | faster-whisper | Yes |
| A3 | Piper | No — excluded |
| A4 | Kokoro model | Yes |
| A5 | Kokoro-FastAPI | Yes |
| A6 | SpeechBrain | Yes |
| A7 | Coqui TTS | Yes |

Kokoro (the model) and Kokoro-FastAPI (a serving implementation) are distinct integration subjects.

### Embeddings, retrieval and model utilities

| ID | Resource | Decision |
|---|---|---|
| U1 | Sentence Transformers | Yes |
| U2 | Hugging Face Text Embeddings Inference (TEI) | Yes |
| U3 | Infinity | Yes |
| U4 | FAISS | Yes |
| U5 | Qdrant | Yes |
| U6 | Hugging Face Transformers | Yes |
| U7 | PyTorch | Yes |
| U8 | ExecuTorch | Yes |

### Model repositories and discovery

| ID | Resource | Decision |
|---|---|---|
| M1 | Hugging Face Hub | Yes |
| M2 | ModelScope | Yes |
| M3 | Civitai | Yes |
| M4 | Ollama Library | Yes |
| M5 | ggml-org model ecosystem | Yes |

### Model formats, conversion and quantization

All thirteen are Yes:

| ID | Resource |
|---|---|
| F1 | GGUF |
| F2 | Safetensors |
| F3 | ONNX |
| F4 | bitsandbytes |
| F5 | Hugging Face Optimum |
| F6 | AMD Quark |
| F7 | OpenVINO IR |
| F8 | TensorRT engines |
| F9 | PyTorch checkpoints |
| F10 | llama.cpp conversion and quantization tools |
| F11 | Intel NNCF |
| F12 | NVIDIA Model Optimizer |
| F13 | GPTQModel |

### Application, workflow and agent frameworks

The instruction was **support all that Romy can**, as optional integrations rather than mandatory dependencies. The following are included on that basis:

| ID | Resource | Scope note |
|---|---|---|
| AF1 | LangChain | Current framework integration |
| AF2 | LangGraph | Stateful workflow execution |
| AF3 | LlamaIndex | Ingestion, indexing and retrieval workflows |
| AF4 | Haystack | Composable document and retrieval pipelines |
| AF5 | DSPy | Program execution and optimization |
| AF6 | CrewAI | Agent/crew execution |
| AF7 | Pydantic AI | Typed agent and tool execution |
| AF8 | OpenAI Agents SDK | Agent runs, tools, handoffs and traces |
| AF9 | Google Agent Development Kit (ADK) | Agent and workflow execution |
| AF10 | Microsoft Agent Framework | Agent and workflow execution |
| AF11 | AutoGen | Legacy compatibility/integration where feasible |
| AF12 | Semantic Kernel | Compatibility/integration where feasible |

Observability, evaluation and testing tools were raised as a possible next inventory category, but no candidate list or decisions were recorded in this discussion. Do not silently mark those as selected.

## 2. API capabilities required by resource family

The common Romy API should provide shared operations where semantics genuinely align. Each resource profile then declares which operations it implements, the interaction mechanism, required inputs, outputs, limits and native differences. A resource must not be advertised as supporting an operation merely because another resource in its family does.

### Inference engines and runtimes

| Resource | Required API behavior |
|---|---|
| llama.cpp | Connect; submit inference; stream output; inspect capabilities; report execution results |
| ggml | Expose supported operations and execution capabilities through its owning integration |
| Ollama | Connect to API; submit inference; stream results; retrieve API-exposed model metadata |
| LocalAI | Connect; submit supported task requests; stream results; inspect API capabilities |
| vLLM | Submit inference; stream; structured output; batching; expose supported serving features |
| SGLang | Submit inference; stream; structured output; tool calling; expose supported serving features |
| ONNX Runtime | Load and execute supported artifacts through an owned runtime; inspect execution providers and results |
| OpenVINO | Load and execute supported artifacts; inspect device support and execution results |

### Image, video and creative generation

| Resource | Required API behavior |
|---|---|
| ComfyUI | Submit workflows; inspect nodes and inputs; track jobs; retrieve outputs; cancel jobs |
| InvokeAI | Submit generation tasks; manage supported workflows; track jobs; retrieve assets |
| AUTOMATIC1111 | Submit generation requests; retrieve configuration/options; track results |
| Diffusers | Execute pipelines; configure parameters; report/stream progress; return generated assets |

The API must support headless use where the underlying project exposes it; Romy must not require adopting the project's frontend.

### Speech, voice and audio

| Resource | Required API behavior |
|---|---|
| whisper.cpp | Submit audio transcription; configure recognition; return text and timestamps |
| faster-whisper | Transcribe; detect language; return timestamps and segmentation |
| Kokoro | Generate speech; select voice; configure speech parameters |
| Kokoro-FastAPI | Connect to speech service; generate and stream audio |
| SpeechBrain | Execute supported audio tasks; return structured results |
| Coqui TTS | Synthesize speech; select voices; expose cloning or training only where the selected implementation explicitly supports them |

Piper is excluded from the selected scope.

### Embeddings, retrieval and vector storage

| Resource | Required API behavior |
|---|---|
| Sentence Transformers | Generate embeddings; calculate similarity; rerank |
| TEI | Connect to embedding/reranking endpoints; batch requests |
| Infinity | Connect to embedding/reranking endpoints; batch requests |
| FAISS | Create/open indexes; insert vectors; search; remove entries; persist indexes |
| Qdrant | Connect to collections; upsert; search; filter; delete; retrieve vectors |
| Transformers | Load and execute supported model pipelines |
| PyTorch | Execute supported model operations through owned runtimes |
| ExecuTorch | Load and execute compatible edge model artifacts |

### Model sources and repositories

| Resource | Required API behavior |
|---|---|
| Hugging Face Hub | Search; retrieve metadata; enumerate files; download; verify revisions |
| ModelScope | Search; retrieve metadata; enumerate files; download; verify revisions |
| Civitai | Search models; retrieve versions and metadata; enumerate downloadable artifacts |
| Ollama Library | Discover model packages; retrieve manifests and metadata |
| ggml-org ecosystem | Discover GGUF models; retrieve metadata, quantization and artifact information |

Discovery must remain separate from downloading and installation. Finding a model must not automatically install it or imply hardware compatibility.

### Formats, conversion and quantization

These resources require common artifact inspection and transformation operations:

| Resource | Required API behavior |
|---|---|
| GGUF | Identify format; inspect metadata, architecture and quantization |
| Safetensors | Inspect tensor metadata; validate files and integrity |
| ONNX | Inspect graph, operators, inputs, outputs and compatibility |
| bitsandbytes | Configure and execute supported quantization operations |
| Hugging Face Optimum | Export and optimize supported models |
| AMD Quark | Execute supported quantization and export workflows |
| OpenVINO IR | Inspect and validate model artifacts |
| TensorRT | Build and validate hardware-specific execution engines |
| PyTorch checkpoints | Inspect checkpoint metadata and validate compatibility |
| llama.cpp conversion tools | Convert compatible source models to GGUF |
| Intel NNCF | Compress and quantize supported models |
| NVIDIA Model Optimizer | Optimize and quantize supported models |
| GPTQModel | Quantize supported models using GPTQ |

Every transformation needs input/output artifact references, parameters, progress, logs, validation results and failure reporting. Preserve the relationship between original model artifacts and derived/converted variants.

### Application and agent frameworks

| Resource | Required API behavior |
|---|---|
| LangChain | Execute chains; connect models/tools; return results |
| LangGraph | Execute stateful graphs; checkpoint; pause; resume; inspect state |
| LlamaIndex | Ingest; index; retrieve; execute queries |
| Haystack | Execute pipelines; connect components; return results |
| DSPy | Execute/evaluate programs; manage optimization runs |
| CrewAI | Start crews; track tasks; inspect agent results |
| Pydantic AI | Execute agents; validate structured outputs; invoke tools |
| OpenAI Agents SDK | Execute agent runs; handle tools and handoffs; expose traces |
| Google ADK | Execute agents/workflows; track events and results |
| Microsoft Agent Framework | Execute agents/workflows; manage state and tool calls |
| AutoGen | Execute compatible legacy agent workflows |
| Semantic Kernel | Invoke functions, plugins and compatible workflows |

Framework integrations must not become authorities for Romy's permissions, resource inventory, storage or job state. Those remain Romy responsibilities.

## 3. Shared Romy API surface to derive

The following shared capability families were identified across the selected ecosystem. They are requirements to design and validate, not a finalized endpoint list:

- **Resource registration and identity:** stable IDs, resource type, provider, version and integration identity.
- **Discovery and inventory:** find resources; enumerate configured, detected and catalogued resources.
- **Description and capabilities:** retrieve definitions, supported operations, modalities, formats and limitations.
- **Compatibility:** report device, runtime, model, format, dependency, permission and resource requirements.
- **Configuration:** read, validate and apply resource-specific configuration through the authorized integration.
- **Execution:** submit a typed common operation and receive normalized results plus namespaced native details.
- **Jobs:** submit, inspect, monitor, cancel and report completion/failure for asynchronous work.
- **Streaming:** deliver incremental text, audio, video and progress events.
- **Artifacts:** reference, inspect, validate, store/retrieve and relate input/output artifacts.
- **Diagnostics:** health, errors, capability detection/verification and evidence.
- **Events:** publish resource, capability and job state changes.
- **Permissions and ownership:** authorize each operation independently; distinguish API use from lifecycle/administrative ownership.
- **Provenance:** record the models, versions, resources, tools and configurations that produced an output.

Not every resource implements every family. The profile declares support and the adapter implements the available subset.

## 4. Integration mechanisms are not all HTTP endpoints

The ecosystem contains different kinds of software. The connector/profile structure must describe how Romy actually interacts with each one:

- HTTP/RPC service APIs.
- Command-line tools and managed subprocess operations.
- Linked native libraries.
- Python or other isolated runtime packages.
- Model/catalogue repository APIs.
- Artifact formats and inspectors.
- Workflow/agent frameworks.

A single Romy API is the interface used by Romy subsystems and clients. The connector adapter may call a native HTTP endpoint, invoke a CLI, use a library or inspect/transform an artifact. Do not force every integration into a network-service shape.

## 5. Compatibility, status, ownership and request-time operation

Keep these facts distinct:

- **Catalogued:** Romy knows the resource and its descriptive facts.
- **Installed:** the software or artifact is present.
- **Detected:** Romy found the resource on this machine or at a configured endpoint.
- **Available:** the required interface can currently be reached or invoked.
- **Verified:** a safe test established that the declared operation works.
- **Suitable:** the resource is compatible with the particular model, pipeline, device and workload constraints.

Installed does not mean available; available does not mean usable; usable does not mean suitable.

### Accepted operational protection levels

These four levels classify what Romy may manage. They do not limit what belongs in the ecosystem inventory, and they are not a fixed user-facing menu.

- **Level 1 — Directly managed by Romy:** Romy owns installation, configuration, lifecycle, state and diagnostics through Core service operations.
- **Level 2 — Managed through an adapter:** the application or runtime has its own native lifecycle/API, and Romy controls it through its defined adapter.
- **Level 3 — Detected and utilized:** Romy discovers a device, library, application or capability and can use its available interface, but does not own its installation or lifecycle.
- **Level 4 — Catalogued / unsupported:** Romy knows the resource, its purpose and potential integration, but cannot currently use or manage it.

Romy owns the unified resource inventory, connector facts, compatibility decisions, endpoint resolution and pipeline orchestration. A resource being externally managed or Level 3 does **not** automatically make it invisible, inventory-only or unusable. Lifecycle ownership and permission to use an available API, CLI or library are separate facts. Romy must not silently adopt or alter another owner's process, database, model store or workflow; she may use an explicitly configured or discovered interface where its capabilities and access permit it.

### Request-driven resource management

Romy is the full backend management and operation system for the selected AI ecosystem. In response to the user's request, Romy determines which models, runtimes, applications, utilities, libraries and assets are appropriate, resolves their connectors and operates them through Core. She is not constrained to a hand-authored list of tools or a static menu of preselected models/providers.

Romy may acquire, install, configure, launch, use, monitor, update or remove resources when requested and when their protection level, ownership and operation permissions allow it. Discovery alone must not trigger installation, mutation or removal. Operations that acquire or alter software, model assets or user data retain the explicit request/approval safeguards defined by their Core operations.

### Pipeline and model suitability

Suitability is evaluated for the actual requested pipeline, not inferred from a model name, file extension, device presence or broad family label. Romy checks the relevant model architecture and operators, modality, tensor shapes, format, quantization, precision, runtime and driver support, dependencies, device capability, memory and pipeline input/output requirements. Verified evidence is kept distinct from declared support and estimates.

When a model cannot satisfy a required stage, Romy marks that pipeline unavailable **for that model**, records the specific failed requirement and evidence, and does not route the request through an incompatible combination. Other models or pipelines remain independently eligible when their own requirements are met. Romy selects and operates suitable resources on request; the user is not expected to manually assemble a provider menu.

Record hardware and execution interfaces as relationships, not one-to-one assumptions. An application may use several execution providers; a device may be accessible through several runtimes. Compatibility is established against the actual application/runtime/device/model/pipeline combination.

## 6. Implementation sequence and current position

The agreed sequence is:

1. Define the connector API contract and local connector-facts/profile structure.
2. Validate the structure against concrete systems and their real differences.
3. Integrate connectors into Romy's resource inventory.
4. Implement the central endpoint/operation registry so Romy has one place to resolve and invoke the correct native interface and translation.
5. Expose the same Core operations through REST/OpenAPI, MCP, CLI, Manager, Studio and internal services.

The current branch already has an initial Go registry, embedded Ollama and llama.cpp fact profiles, read-only configured-instance/capability routes and OpenAPI schemas. That is a first proof slice only. It does **not** yet implement native operation execution, adapters for the wider selected ecosystem, or the central execution router.

The next engineering work should continue from that code and use the complete scope in this document. Do not restart the discussion, narrow the long-term API to two LLM servers, or attempt to implement every integration in one step. Add and validate integrations incrementally while keeping the shared API capable of representing all selected resource families.

**Validation reminder:** the Go tests for the current foundation were added but had not been executed at the last checkpoint. Run formatting, compilation and relevant tests from a working checkout before treating that slice as validated.
