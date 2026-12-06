# v12.3 — resilient tiny-model routing

Romy v12.3 is an additive dispatcher reliability update over v12.2. It retains the v12 configuration schema (schema version 4), the single `romy.service`, the `romycore:romycore` identity, v11.1 runtime management and v12.1 shared-store coordination.

## Fixed

- **Structured router output.** Ollama routing requests now use a closed JSON Schema through the `format` parameter instead of relying only on unconstrained JSON mode. If an older Ollama server rejects schema objects, the client falls back to JSON mode for compatibility. This reduces malformed or truncated proposal objects where structured outputs are supported.
- **Compact explicit-intent retry.** When a tiny model returns invalid plan JSON for an unambiguous supported task, Core retries using a shorter prompt that fixes the capability and asks only for endpoint/model selection.
- **Transparent deterministic fallback.** If the compact retry also fails, Core can construct a route only for a high-signal capability that is explicitly identifiable from the task. It selects among reachable compatible endpoints and installed models using current workload and configured runtime hints. The plan reports that fallback in warnings, uses conservative confidence (0.65), is validated against live inventory, and remains approval-gated.
- **Ambiguous requests fail closed.** Core does not invent a route when a malformed tiny-model response cannot be recovered and the task has no explicit capability match.
- **Confidence grounding.** An explicit capability match is not assigned zero confidence merely because the tiny model returns `confidence: 0` while choosing the correct capability.
- **Regression tests.** Added coverage for structured schema requests, malformed JSON retry/fallback, ambiguous-task failure and explicit capability confidence grounding.

## Preserved

- Tiny local model remains the primary endpoint/model dispatcher when it returns a valid proposal.
- Core remains authoritative for capability, endpoint, modality and installed-model validation.
- Routing remains read-only and approval-gated; no jobs or provider operations are started by `router plan`.
- Shared-store coordination, runtime registrations, configuration schema and existing provider lifecycle are unchanged.
