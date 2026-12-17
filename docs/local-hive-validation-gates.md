# Romy Local Hive First: Validation Gates

## Purpose

Romy must demonstrate useful, repeatable work on the local hive before the main hive,
investor demonstrations, organization-wide adoption, or project onboarding are treated
as ready. The main hive is an expansion target, not a substitute for a working local agent.

The target main-hive hardware described for this project is two RTX 3090 GPUs and seven
AMD Ryzen 9 9950X compute machines, each with 64 GB DDR5-6000 memory. This is a target
topology only; it is not a claim that the current build has discovered, connected, or
validated those machines.

## Gate 1 — Local agent is real

The local Romy-Face conversation must use the durable Core agent job for Auto mode.
The user must be able to follow one request through:

1. a persisted job ID and state;
2. actual model/connector identity;
3. actual tool invocation records;
4. tool output and exit status;
5. independently checked results;
6. persisted knowledge with provenance when the task asks Romy to learn.

A model answer, plan, generated explanation, memory consolidation, or queued job is not
proof that the requested action happened.

The workspace coding path must operate only inside the explicitly locked workspace.
Risky shell and remote Git operations remain approval-gated. A pending approval is a
blocked operation, never a successful execution.

## Gate 2 — Face tells the truth

Every agent result carries a server-derived `work_status` and explanatory `work_detail`.
The model does not author its own truth label.

- `not_performed`: no task-specific operation was performed.
- `response_only`: a model response was returned without invoking a task tool.
- `in_progress`: the operation is still running.
- `partial`: tools ran, work was incomplete, tests failed, or approval is pending.
- `verified`: execution and the task's applicable verification completed.
- `verified_with_warnings`: verification completed but non-blocking warnings remain.

Face must show these statuses beside the assistant response. A completed job without
matching server-side verification evidence must fail closed and must never be displayed
as successful.

## Gate 3 — Local inference is measured, not guessed

For each agent run, preserve at least:

- selected backend, provider, model and operation;
- configured execution target and whether hardware execution is verified;
- device/process telemetry available from the provider;
- time to first token, generation duration, prompt/completion token counts and tokens/sec;
- queue time, active workloads and fallback reason;
- errors and whether the runtime used CPU, CUDA, ROCm or Vulkan.

A CUDA label or a configured runtime hint is not proof that the model actually ran on a
GPU. When runtime telemetry cannot establish the execution device, report it as unknown.
If Core deliberately selects CPU, show the reason; do not silently call it acceleration.

Multi-GPU capacity calculations must account for the combined dedicated VRAM available
to a backend, rather than treating the largest individual card as the whole system.
However, aggregate VRAM is only a capacity estimate: the selected provider/runtime must
also demonstrate that it can use those devices for the actual inference.

## Gate 4 — Local end-to-end acceptance

The local hive is not accepted until all of these pass on the actual installed system:

- A normal conversation uses a local managed model and returns the correct backend/model.
- A code task reads and edits only the locked repository through the workspace tools.
- Romy runs the repository's real tests/build commands and records exit status and output.
- A failed test remains visibly partial/failed; a passing re-run produces a verifiable result.
- A requested research task uses WebBridge and the bounded crawler, persists source records,
  retrieves those records, creates a cited synthesis and verifies the stored document.
- A subsequent independent run can retrieve the saved knowledge.
- Restarting Core preserves terminal job results and knowledge; interrupted jobs are not
  rewritten as successes.
- CPU/GPU placement and latency are measured on the real local model stack.

## Gate 5 — Main-hive expansion

Only after Gate 4 passes should Romy add the main hive as a managed compute fabric.
The expansion must add explicit node identity, ownership, health, model inventory,
capability declarations, device-level execution evidence, resource scheduling,
durable remote jobs, cancellation, retries, result provenance and failure isolation.

Local models remain usable when the main hive is offline. The local hive must not become
a thin client that cannot perform its core duties without the remote machines.

The two RTX 3090s and seven 9950X nodes must be inventoried individually. Their memory
and compute capabilities must not be conflated into a fictional single machine. A model
may be distributed across devices only when the chosen runtime supports that placement
and reports that it actually used it.

## Gate 6 — Organization adoption

No project is asked to adopt the organization or delegate project supervision to Romy
until both the local gate and main-hive gate have passed. Adoption then proceeds through
small, opt-in pilot repositories with explicit permissions, audit trails, rollback,
human approval for consequential changes, and independent test evidence.

The acceptance criterion is demonstrated work that another engineer can reproduce and
verify—not the number of agents, machines, model parameters, or roadmap promises.
