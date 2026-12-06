# v12.2 — deterministic intent grounding for the tiny-model dispatcher

Romy v12.2 is a focused additive update to v12.1. It retains the v12 configuration schema (schema version 4), the single `romy.service`, the `romycore:romycore` identity, the existing v11.1 runtime manager and v12.1 shared-store coordination.

## Fixed

- **Explicit capability grounding.** Core recognizes a narrow set of high-confidence task phrases (currently proofreading, research extraction and research synthesis) and corrects a mismatched capability selected by a tiny dispatcher model before deterministic validation.
- **Confidence calibration for explicit matches.** When Core applies an explicit task-to-capability correction, it no longer treats an omitted/zero self-reported confidence from the tiny model as the final route confidence. The plan receives a conservative 0.80 confidence floor, subject to endpoint, modality and installed-model validation.
- **Regression coverage.** A test reproduces the ZN2 failure where proofreading was incorrectly assigned to `image.intent.classify` with confidence 0. The corrected plan must use `text.proofread`, remain approval-gated and pass the normal validation checks.

## Preserved

- v12.1 shared-store locks for install, delete and assignment operations.
- One Ollama physical model store consumed by CUDA, Vulkan and CPU execution endpoints.
- Tiny local model selection, live endpoint/model discovery and provider-neutral routing contracts.
- Read-only, approval-gated planning. This release does not add workflow execution or a chat frontend.

## Boundary

The small model still proposes endpoint, model and multi-step pipeline choices. Core applies deterministic corrections only for explicit, high-signal task phrases and validates all selected resources. Unrecognized/ambiguous tasks continue to rely on the proposal and are not force-mapped. Hardware-target warnings remain diagnostic; they do not by themselves make an otherwise valid plan infeasible.
