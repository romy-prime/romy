# Romy command-line manager (`romyctl`)

## Purpose

`romyctl` is the first user-facing client for the Romy model-management API. It is intentionally an API client: it does not implement provider-specific model operations itself. The future browser interface must call the same versioned API and must not duplicate model-management rules in frontend code.

The CLI can be used while the browser UI is not yet implemented. It requires a running Romy Core service.

## Build

```sh
go build -o romy-core ./cmd/romy
go build -o romyctl ./cmd/romyctl
go build -o romy-store-migrate ./cmd/romy-store-migrate
```

## API endpoint

By default, `romyctl` connects to `http://127.0.0.1:8092`.

Set `ROMY_API_BASE_URL` or use the global `--api` option to target an isolated development instance:

```sh
export ROMY_API_BASE_URL=http://127.0.0.1:18092
```

Global `--json` prints JSON instead of human-readable tables.

## Commands

```text
romyctl health
romyctl providers list
romyctl backends list
romyctl backends probe <backend-id>
romyctl backends update <backend-id> [--name <name>] [--url <http://host:port>] [--provider <provider>] [--target auto|cpu|igpu|gpu|unverified]
romyctl backends add --id <id> --name <name> --url <http://host:port> [--provider ollama] [--target unverified]
romyctl capabilities list
romyctl models list [--backend <backend-id>]
romyctl models catalog
romyctl router plan --task <description>
romyctl model-storage show
romyctl model-storage diagnostics
romyctl model-storage discover
romyctl model-storage set-root --path <directory>
romyctl model-storage add-store --id <id> --provider <provider> [--path <directory>] [--read-only]
romyctl model-storage remove-store <store-id>
romyctl model-storage prepare --yes
romyctl models install --backend <id> --model <name> --yes
romyctl models delete --backend <id> --model <name> --yes
romyctl assignments list
romyctl assignments set --capability <id> --backend <id> --model <name>
romyctl assignments clear <capability-id>
romyctl jobs list [--status <status>] [--limit <1..500>]
romyctl jobs show <job-id>
romyctl jobs cancel <job-id>
romyctl catalog ollama search <query>
```

Model installation and deletion require the explicit `--yes` flag. Assignments are only accepted when the selected backend reports the model as installed. Deletion is refused while a model is assigned, loaded by any consumer of the shared store, or has an active download in that store. `router plan` uses a small installed local model to propose a pipeline and validates it against live capabilities, endpoints and inventories; it does not execute jobs in this build.

## Initial provider support and boundaries

The backend has a provider adapter registry and provider-neutral model catalogue contract. Ollama is currently the only installed adapter. The catalogue groups only exact digest+format artifacts and retains the provider/backend/model ID for every installation. The catalog search command is explicitly named `catalog ollama search` because it queries the Ollama Library website.

This is not yet the final provider-neutral model registry. Future adapters must implement explicit provider contracts for discovery, installation, verification, deletion, model metadata and provider-native storage. ComfyUI and other file-based or API-based providers are not implemented by this CLI slice.

## Model storage safety

The user selects one top-level model-storage root. The CLI can register provider-native stores beneath that root or external/read-only stores. `model-storage prepare --yes` creates only configured directories; saving settings, inspecting diagnostics or removing a store registration never moves or deletes existing files. The independent `romy-store-migrate` command performs a read-only hash-verified plan and an explicitly approved copy of Ollama store data. See [`ollama-store-migration.md`](ollama-store-migration.md).

- The CLI never copies, moves or deletes provider model files directly.
- For Ollama, model installation and deletion are delegated to the selected Ollama endpoint, but Romy Core first resolves the endpoint to its configured physical store.
- Every enabled backend mapped to the same canonical provider + store path is treated as a consumer of that one store. The user selects an execution endpoint; the manager coordinates writes and deletes across all consumers.
- Installs, deletes and assignment updates use the same per-store cancellable exclusive lock. Duplicate pulls for the same model are rejected across endpoint IDs. Successful installs and deletes are verified through every configured consumer.
- The lock coordinates mutations submitted through this Romy Core and other Core processes sharing its state directory. The v12.5 Gentoo Ollama 0.40.18 patch adds a provider-side cross-process lock for direct API clients after it is integrated into the existing overlay and rebuilt. `model-storage discover` reports whether each listener exposes the expected provider-lock marker; direct clients remain unprotected until that marker is present.
- A backend endpoint is not proof of a hardware target. `backends probe <id>` reports process-attributed NVIDIA/DRM device evidence, Vulkan-derived device role and known Ollama visibility overrides when the local process tree is inspectable. The overrides are hints only; ambiguous or permission-limited evidence stays unverified.

See [`task-routing.md`](task-routing.md) for the internal tiny-model dispatcher, route validation and current proposal-only boundary.

### Store discovery

Run `romyctl model-storage discover` to inspect each enabled backend's effective
provider model directory, its discovery source, filesystem identity, and the
set of endpoint consumers sharing that physical store. This is a read-only
operation. Managed Ollama runtimes use their configured `OLLAMA_MODELS`
environment; local external listeners are inspected through procfs when
permissions permit. If process environment cannot be read, discovery reports
the configured store mapping as an assumption instead of claiming it was
verified.
