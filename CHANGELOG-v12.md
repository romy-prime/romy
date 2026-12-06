# v12 — system installation and migration on the existing Core

- Carries forward the v11.1 Core-owned runtime manager without introducing another supervisor.
- Uses the agreed no-home, non-login `romycore:romycore` system identity; system-mode enforcement now checks `romycore`.
- Adds one Gentoo systemd `romy.service` unit plus `sysusers.d` and `tmpfiles.d` definitions.
- Maps the three already-configured ZN2 backend IDs (`ollama-local`, `ollama-legacy-11435`, `ollama-legacy-11436`) into existing managed runtime registrations with the captured CUDA, AMD Vulkan/iGPU and CPU environments.
- Adds regression coverage for the system account name and independent per-backend runtime environment overlays.
- Does not stop services, move model data, change SSD ownership, or delete old model stores as part of the build. Those are explicit machine migration operations.

- Adds shared provider-store resolution and per-store mutation coordination across endpoint IDs, including persistent advisory locks, duplicate pull prevention, cross-consumer install/delete verification, assignment/delete coordination and runtime-residency checks.
- Adds the initial local tiny-model task router through `POST /api/v1/router/plan` and `romyctl router plan`; Core validates proposals against live capabilities, endpoint reachability, modalities and installed inventories. Plans are read-only and do not execute workflows.
