# v12.4 — explicit-task plan normalization

Romy v12.4 is an additive routing correction over v12.3. It retains the v12 configuration schema (schema version 4), one `romy.service`, the `romycore:romycore` service identity, the existing runtime manager and shared-store coordination.

## Fixed

- **Declarative text in the clarification field.** For high-signal explicit tasks already mapped to a supported capability, Core discards a declarative restatement placed in `clarification`. Actual clarification questions ending in `?` remain intact and continue to block execution until answered.
- **Duplicate endpoint fan-out for atomic tasks.** If the dispatcher repeats the same explicit capability across multiple endpoints, Core selects exactly one usable proposed endpoint/model. Selection is ranked by live running-model count, observed VRAM use, configured runtime hint, installed model size and stable backend ID.
- **Candidate validation.** The normalization step only considers endpoints and model IDs present in the live routing inventory. If no usable proposal remains, normal validation reports the problem; Core does not manufacture a backend or model.
- **Transparent diagnostics.** The plan records a warning when Core normalizes a declarative clarification or repeated atomic endpoint choices. Plans remain approval-gated.

## Preserved

- The tiny local model remains the primary intent and endpoint/model dispatcher.
- Core remains authoritative for capability, endpoint reachability, modality and installed-model validation.
- Multi-step plans with genuinely distinct capabilities are not collapsed.
- Unverified hardware-placement metadata remains a warning; v12.4 does not falsely mark a CUDA, Vulkan or CPU path as hardware-verified.
- `router plan` remains read-only and does not execute jobs or provider operations.
- Shared model-store locking, configuration schema, systemd identity and managed runtime lifecycle are unchanged.
