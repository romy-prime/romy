# Provider runtime management (v12.3; v11.1 manager retained)

## Runtime ownership model

Romy distinguishes a provider backend (an API endpoint) from the process lifecycle that serves it. A backend is **external by default**. Registering a backend does not make Romy its owner, and Romy never starts or stops an external service.

Romy supports two installation modes:

- **`single-user`**: Core and every provider process that Romy launches run as the same logged-in account. This is the workstation/development default.
- **`system`**: Core and every provider process that Romy launches run as the one shared `romycore` system account. The existing Core supervisor checks that Core is running as the account named `romycore` before starting managed providers.

There is no per-provider Linux account model. The v12 systemd package (retained in v12.3) provisions `romycore:romycore`; the existing v11.1 Core runtime manager remains responsible for managed Ollama process lifecycle.

## Resource ownership and observation boundary

The `managed` and `external` runtime values describe ownership only when the
resource has actually been installed or imported into Romy's managed
environment. A runtime registration alone does not establish ownership and
does not authorize use of its endpoint.

Romy may passively observe the presence and basic identifying metadata of a
non-owned local resource. She must not probe, query, connect to, use, route
through, assign, monitor operationally, configure, update, repair, start, stop
or remove it. Connector APIs, CLIs and libraries are used only for Romy-owned
instances.

**Discovery creates an opportunity to offer; it does not create permission to
act.** Manage alone offers import of discovered local models and utilities.
The user chooses whether to decline, import and leave the original in place,
or import and remove the original after Romy verifies the imported copy. The
conversational Face interface does not offer or initiate import/cleanup.

## Existing lifecycle implementation

The existing v11.1 process supervisor supports **managed local Ollama** runtimes. It launches an executable directly with an argument vector (not through a shell), applies an explicit environment overlay, writes a private log, starts the process in its own Unix process group (so runner children receive lifecycle signals), waits for `GET /api/version` readiness, and records the child PID. Romy Core stops the child processes it launched during orderly shutdown. A configured `auto_start` runtime starts when Core starts.

A Romy-owned managed endpoint must be a local loopback `http://host:port` URL with an explicit port. If the local port is already occupied, Romy refuses to start without contacting the existing listener. Any old package-managed Ollama service remains external and must be handled separately by its owner; Romy does not stop, disable or modify it. Romy launches only her own installed/imported runtime as a child process under the configured Core identity.

The default runtime environment inherits Core's environment. Operator-specified overrides are limited to `OLLAMA_*`, `CUDA_*`, `ROCR_*`, `HIP_*`, `GGML_*`, `VK_*`, `VULKAN_*`, `HOME`, `PATH` and `LD_LIBRARY_PATH`. The configured backend URL is authoritative: Romy replaces any inherited Core-level `OLLAMA_HOST` with the managed runtime's endpoint, while rejecting a conflicting per-runtime `OLLAMA_HOST` override. This allows a user's shell to have a default Ollama endpoint without redirecting or blocking an independently managed provider. The model store is never guessed: use `--models` (which sets `OLLAMA_MODELS`) only when the intended store path is known. Romy does not move, copy, chown, delete or initialize model files as part of runtime registration.

Stopping a runtime signals only the process created by this Core instance. Romy never uses a PID discovered by scanning the system to stop a provider. If graceful stop does not complete within eight seconds, the child is force-terminated. Runtime state is process-local; after a Core crash, Romy will not adopt an orphaned provider. Operators should check the endpoint before retrying a start; a responding endpoint is rejected for that reason.

## CLI

```sh
romyctl runtime status
romyctl runtime mode single-user
romyctl runtime register --backend <backend-id> --management external
romyctl runtime register --backend <backend-id> --management managed \
  --executable /usr/bin/ollama --models /path/to/ollama/models \
  --log ~/.local/state/romy/runtime/ollama.log \
  --env CUDA_VISIBLE_DEVICES=0 --env ROCR_VISIBLE_DEVICES=-1 \
  --env GGML_VK_VISIBLE_DEVICES=1 --auto-start
romyctl runtime start <backend-id>
romyctl runtime stop <backend-id>
romyctl runtime remove <backend-id>
```

`runtime register` records runtime configuration; registration alone is not an ownership transfer. Use `--management external` for a non-owned service, which remains observation-only. Use `--management managed` only for an Ollama instance Romy has installed or imported into her managed environment and will launch/own through Core. A discovered external service cannot be made Romy-owned merely by changing this flag. If the managed registration omits `--models`, the provider uses its ordinary inherited/default model-store behavior; Romy does not infer a path from other backends.

`runtime mode system` only changes the configured mode. The v12 `romy.service` unit supplies the account identity and device groups; the command itself does not switch the current process UID. Starting a managed runtime in system mode is accepted only when Core is already running as `romycore`.

## API

- `GET /api/v1/runtime`
- `GET /api/v1/runtime/settings`
- `PUT /api/v1/runtime/settings`
- `POST /api/v1/runtime/providers`
- `POST /api/v1/runtime/providers/{id}/start`
- `POST /api/v1/runtime/providers/{id}/stop`
- `DELETE /api/v1/runtime/providers/{id}`

The OpenAPI contract in `api/openapi.yaml` is authoritative.

## Current implementation boundaries

- Process lifecycle support is currently implemented for Ollama only.
- The supervisor is owned by the Core process and does not yet reattach to a previously running provider after a Core crash.
- The v12 Gentoo systemd package provisions the shared `romycore` account and the single `romy.service` unit.
- For the ZN2 Ollama cutover, the three old Ollama systemd units are stopped and disabled, then their existing backend registrations are explicitly switched to `managed`. Core launches replacement child processes under `romycore`; it never adopts a still-running process. Other applications such as ComfyUI and the Knowledge Library are not yet supported by this Ollama-specific process supervisor and remain separate integration work within the same Romy application.
- Process identity and GPU telemetry remain separate concerns; `size_vram` or environment visibility alone never proves which physical GPU executed a model.
