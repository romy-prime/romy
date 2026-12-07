# Romy internal task router

## Request-time model and pipeline suitability

The target dispatcher is not a fixed provider/model menu. Romy evaluates the
resource inventory and connector facts against the user's actual request and
assembles a suitable pipeline from available models, applications, runtimes,
utilities and assets.

For each candidate model, Romy must validate every required pipeline stage
against the actual model architecture/operators, modality, input/output
contract, model format, quantization/precision, runtime and device support,
dependencies, memory and workload constraints. Declared support is not proof
of verified availability or suitability.

When a candidate model cannot meet a required stage, Romy marks that pipeline
unavailable **for that model**, records the failed requirement and supporting
evidence, and excludes that model/pipeline pairing from execution. This does
not automatically mark the pipeline unavailable for other models. Romy must
not invent compatibility or silently route around the failed requirement.
A different model or resource may be selected only when its own compatibility
is established.

The dispatcher uses the accepted resource protection levels: Level 1 directly
managed by Romy; Level 2 managed through an adapter; Level 3 detected and
utilized without lifecycle ownership; Level 4 catalogued/unsupported.
Lifecycle ownership is not the same as permission to use an available
connector interface. Romy may use permitted Level 3 interfaces without
adopting their process, database or model store.

The current router remains proposal-only and currently limits candidates to
Romy-managed endpoints/inventories. That is a current implementation gap, not
the target rule for the full resource inventory and dispatcher.

## Goal

The user should interact with one Romy chat window. A small local model acts as an internal dispatcher: it interprets the request, proposes the minimal pipeline and chooses from the capabilities, provider endpoints and installed models that Romy currently reports. The dispatcher is not a second manager. Core owns endpoint inventory, capabilities, job state, resource checks and execution.

## Current implementation

The initial planner is exposed as:

```sh
romyctl router plan --task "Proofread this paragraph and preserve its meaning"
```

HTTP endpoint: `POST /api/v1/router/plan` with `{"task":"..."}`.

For each enabled configured backend, Core obtains provider reachability, installed model inventory, running-model count/VRAM telemetry, runtime ownership/state, configured execution hints and the resolved model-store ID. The dispatcher is the smallest installed local text model with known parameter size at or below 1B, or a conservative artifact-size fallback at or below 900 MiB when parameter metadata is absent. Current selection ranks configured CPU runtimes before Vulkan and CUDA to keep larger compute resources available for user workloads, with reported VRAM use and artifact size as tie-breakers. Environment labels are hints only; they do not prove hardware execution.

The prompt includes only registered Romy capabilities and live endpoint/model candidates. It tells the model not to invent IDs or capabilities and to report unsupported integrations, including ComfyUI image generation, TTS and video in this build. Core then validates every proposed step deterministically: capability exists, endpoint is configured and reachable, provider advertises the required modalities, and the exact model is installed on that endpoint. Invalid or unsupported routes are not executable. Core independently resolves clearly worded image-generation requests as unsupported when the ComfyUI adapter is unavailable, without invoking the tiny text dispatcher. It does this even if a model would propose `image.intent.classify`; that capability only classifies whether a request should enter image generation and is not a generation backend. Explicit requests to classify image-generation intent continue through the text classifier.

## Safety and user interaction

The planner is read-only. It does not start provider processes, pull models, delete data, submit an arbitrary tool call or execute a pipeline. It always marks a valid proposal as requiring approval and reports `execution_started=false`. This keeps routing intelligence separate from authority to perform actions.

The intended single-window UX is: user describes the outcome; Romy shows a concise route/feasibility explanation when useful; the user approves consequential work; Core converts the approved plan into durable jobs and returns progress/results in the same conversation. The current release provides the planning API only. A durable workflow engine and frontend chat session integration are not yet implemented.

## Next implementation stages

1. Expand provider adapters so ComfyUI, TTS, image, audio, video and other tools contribute real capabilities and inventories.
2. Add resource estimation for model context, quantization, CPU RAM, VRAM, workload concurrency and adapter-specific requirements.
3. Add confidence/calibration and fallback routing that does not depend on the small model alone. Core remains the authoritative validator.
4. Connect approved plans to the durable workflow/job engine with dependencies, retries, cancellation, outputs and provenance.
5. Put the planner, approvals, running jobs and returned results behind the single chat interface.

## Deterministic intent grounding (v12.2)

Very small local dispatcher models can emit valid JSON while confusing semantically distinct capabilities that share the same text modality. For explicit, high-signal wording, Core applies a narrow deterministic capability guard before validation. The initial mappings cover proofreading, research extraction and research synthesis. For example, a request containing explicit proofreading language is mapped to `text.proofread`, even if the model proposes `image.intent.classify`. The model still proposes endpoints, installed models and pipeline structure; Core validates those resources against live inventory.

When this explicit guard corrects a capability mismatch, Core uses a conservative confidence floor for the grounded route rather than inheriting a zero/omitted confidence emitted by the tiny model. The route remains approval-gated and is not executed by `router plan`. Ambiguous tasks and capabilities without a deterministic high-signal match are not force-mapped.


## Structured output and explicit-task recovery (v12.3)

The Ollama adapter sends a closed JSON Schema in the `/api/generate` `format` field for route proposals. This uses Ollama structured outputs rather than relying only on JSON mode. If an older Ollama server rejects schema objects, the adapter retries with JSON mode. Core still checks each returned identifier against the live endpoint/model/capability inventory.

If generation fails or a response is malformed and the user's wording maps unambiguously to a supported capability, Core retries with a compact prompt that fixes that capability and asks the tiny model only to select an endpoint and installed model. If that retry is also malformed, Core may use a deterministic fallback ranked by endpoint workload, VRAM use, configured runtime hint and installed artifact size. The plan explicitly warns that fallback was used, receives a conservative confidence value, is fully validated and still requires approval. This path does not execute the task.

Malformed responses for ambiguous tasks fail closed; Core does not fabricate an intent or pipeline. A correct explicit capability match also receives a minimum confidence floor even if the tiny model self-reports zero confidence.


## Explicit-task plan normalization (v12.4)

For a high-signal request that Core can map to a registered capability, `clarification` must contain an actual question. A declarative restatement of the request is discarded, because it is not a user decision and must not make an otherwise valid plan infeasible. A real clarification question remains blocking.

An atomic explicit task is one capability operation, not one operation per compatible endpoint. If a tiny dispatcher repeats the same capability with different endpoint/model pairs, Core selects one usable proposed pair using live running-model count, observed VRAM use, configured runtime hint, installed model size and a stable backend-ID tie-break. The plan reports this normalization. Proposals containing genuinely distinct capabilities remain multi-step.

Core also grounds proposed steps against the capabilities explicitly requested in the task wording. For a single explicit operation, speculative, unrequested capabilities are discarded (for example, an image-intent classifier added to a proofreading request). When the task explicitly requests multiple supported operations, those distinct capability steps are preserved in the proposed pipeline order. Generic dispatcher requests such as "Can you suggest a pipeline?" and broad requests for more details about an otherwise explicit task are not actionable user clarifications. Actual user decisions, such as choosing US or UK spelling, remain blocking questions. Core also reports a validation error when a capability explicitly requested by the task is missing from the proposed plan, rather than treating a partial pipeline as feasible.

This normalization only uses candidates from the live inventory. Unverified execution-target metadata remains a warning and is not silently upgraded to verified status.
