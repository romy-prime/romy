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

A provider installed and managed by the operating system may already have a dedicated package account (for example, the existing `ollama` account on ZN2). That service remains externally owned and untouched by Romy. Romy does not stop, disable, adopt, reconfigure or change its files. If a Romy-owned replacement is desired, it must be installed/imported into Romy's environment and launched as a separate Romy-managed instance; the original service is handled only by its owner.

A package-managed provider running under its package account is external. Romy may record its presence and basic identifying metadata, but does not inspect its process, environment, listener identity or API. Process/UID and GPU diagnostics are performed only for Romy-owned runtimes launched by Core; they must not infer which GPU executed a model from aggregate provider VRAM.

Romy-owned Ollama instances are launched as child processes by the Core runtime manager. Existing package-owned Ollama services remain external and untouched unless their owner separately retires them. Their model stores are not adopted; any desired model transfer uses the Manage-only import flow and the user's explicit original-retention/removal choice.

## Process attribution and privacy

- Process inspection is limited to Romy-owned processes and is read-only.
- When inspecting a Romy-owned process, the probe reads only the environment allowlist needed for device visibility diagnostics; it does not return arbitrary process environment variables or inspect a non-owned process.
- A UID mismatch is reported as a runtime-identity condition, not as a GPU-placement result.
- A missing process ID, missing DRM fdinfo or unavailable NVIDIA telemetry remains unverified.
- Romy must never infer CPU execution from the absence of GPU telemetry.

## Current implementation boundary

The existing v11.1 Core implements a child-process supervisor for local Ollama runtimes. Existing backends remain external until Romy has installed or imported an instance into her managed environment; runtime registration alone does not transfer ownership. Single-user mode is the default and launches Romy-owned providers under the logged-in Core identity. System mode requires Core to run as the shared `romycore` service account. The v12 systemd package provisions that account and the single `romy.service` unit with `render` and `video` supplementary groups. Package-owned daemons are not adopted by backend registration; Romy may launch only instances installed or imported into her managed environment. See [`runtime-management.md`](runtime-management.md) for supported lifecycle operations and limitations.
