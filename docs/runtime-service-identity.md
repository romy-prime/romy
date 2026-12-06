# Runtime service identity policy

## Decision

Romy does not create or require a separate Linux account for every provider. One installation should not force the operator to manage a user for Ollama, another for each inference engine, another for ComfyUI, and so on.

Romy supports two intended deployment modes:

### Single-user / desktop mode

- Romy Core runs as the logged-in user.
- Provider runtimes launched and managed by Romy run as that same user.
- Configuration, jobs, logs and user-selected model-store paths resolve in that user's XDG environment.
- This is the development mode and the simplest mode for a local workstation.

### System / headless mode

- The installer provisions one locked, non-login `romycore` system account and matching primary group.
- Romy Core and all provider runtimes managed by that installation run under this shared account.
- The installer grants only the device-node group access required by the selected runtimes and detected hardware (for example, the groups owning relevant `/dev/dri/renderD*`, `/dev/nvidia*` or `/dev/kfd` nodes).
- Romy-owned state, logs and managed model-store directories have explicit ownership by this account.
- Providers are not split into separate service accounts by default. One system account serves the Romy installation's managed runtimes, not one account for each provider. Additional isolation is a deliberate deployment feature, not an incidental package default.

## Existing distro-managed services

A provider installed and managed by the operating system may already have a dedicated package account (for example, the existing `ollama` account on ZN2). During the migration to Romy-managed execution, its old service is stopped and disabled, then the existing backend registration is switched to managed so the v11.1 supervisor launches the provider as `romycore`. Romy does not silently adopt a still-running process or change its files.

Before cutover, a package-managed provider still running under its package account is reported as external and may have a different UID from Core. The backend probe reports the Core UID and listener socket UID(s), then explains the identity boundary. It must not claim that aggregate provider VRAM proves which GPU executed the model.

v12 replaces the old package-owned Ollama systemd units with explicitly managed child processes launched by the existing Core runtime manager. The old units are stopped and retired during cutover; their model store is migrated independently. Other package-owned applications remain external until their Core runtime adapters are implemented.

## Process attribution and privacy

- Process inspection is local and read-only.
- The probe reads only the environment allowlist needed for device visibility diagnostics; it does not return arbitrary process environment variables.
- A UID mismatch is reported as a runtime-identity condition, not as a GPU-placement result.
- A missing process ID, missing DRM fdinfo or unavailable NVIDIA telemetry remains unverified.
- Romy must never infer CPU execution from the absence of GPU telemetry.

## Current implementation boundary

The existing v11.1 Core implements a child-process supervisor for local Ollama runtimes. Existing backends remain external unless explicitly registered as managed. Single-user mode is the default and launches providers under the logged-in Core identity. System mode requires Core to run as the shared `romycore` service account. The v12 systemd package provisions that account and the single `romy.service` unit with `render` and `video` supplementary groups. Package-owned daemons are migrated into the existing Core runtime manager only through explicit backend registrations. See [`runtime-management.md`](runtime-management.md) for supported lifecycle operations and limitations.
