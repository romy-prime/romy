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

## 5. Compatibility, status and ownership rules

Keep these distinct:

- Catalogued: Romy knows the resource type and its facts.
- Installed: the software or artifact is present.
- Detected: the resource was found on this machine or configured endpoint.
- Available: the required interface can be reached or invoked.
- Verified: a safe test established the declared operation works.
- Suitable: the resource is compatible with the particular model, workload, device and constraints.

Installed does not mean available; available does not mean usable; usable does not mean suitable.

Record hardware and execution interfaces as relationships, not one-to-one assumptions. An application may use several execution providers; a device may be accessible through several runtimes. Model compatibility must be checked against actual architecture/operator, tensor shape, quantization, precision and runtime support—not inferred from a file extension or device presence.

Ownership is independent from API capability. A configured external service must not silently become Romy-managed. Process lifecycle, installation, model-store mutation and other administrative operations require explicit ownership and authorization. Preserve the existing external-backend safety boundary.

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
