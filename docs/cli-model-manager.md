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

In this current CLI implementation, model installation and deletion
require the explicit `--yes` flag and are available only through
Romy-managed runtimes. The current provider commands treat external
registrations as awareness-only: probes, model inventory, catalogue
collection, assignments, installs, deletes and routing do not use them.
Assignments require a managed backend and a model confirmed in managed
inventory. Deletion is refused while a model is assigned, loaded by a managed
consumer, or has an active download in that managed store. The current
`router plan` validates against managed capabilities, endpoints and
inventories only.

These restrictions express the owner-approved resource boundary, not a
temporary provider limitation. Romy may operate only resources she owns across
their complete lifecycle. Non-owned local resources are observation-only;
Romy does not query their APIs, CLIs or libraries. Discovery may create an
import offer in Manage only. The user chooses whether to decline, import and
leave the original in place, or import and remove the original after the
Romy-owned copy is verified. Romy selects suitable resources dynamically from
her own managed inventory.

## Initial provider support and boundaries

The backend has a provider adapter registry and provider-neutral model catalogue contract. Ollama is currently the only installed adapter. The catalogue groups only exact digest+format artifacts and retains the provider/backend/model ID for every installation. The catalog search command is explicitly named `catalog ollama search` because it queries the Ollama Library website.

This is not yet the final provider-neutral model registry. Future adapters must implement explicit provider contracts for discovery, installation, verification, deletion, model metadata and provider-native storage. ComfyUI and other file-based or API-based providers are not implemented by this CLI slice.

## Model storage safety

The user selects one top-level model-storage root. The CLI can register
provider-native stores beneath that root or external/read-only filesystem
stores. These are path registrations, not external service registrations:
they do not grant Romy service lifecycle ownership. `ProviderModelStore.Managed`
means the path is derived beneath the chosen model root; it is not the same
field as `ProviderRuntime.Management`. Neither field establishes resource ownership or grants permission to query or
use a provider service. Only resources installed or imported into Romy's
managed environment are eligible for connector operations. `model-storage prepare --yes` creates
only configured managed directories; saving settings, inspecting diagnostics
or removing a store registration never moves or deletes existing files. The
independent `romy-store-migrate` command performs a read-only hash-verified
plan and an explicitly approved whole-store copy of Ollama data. It is not the
per-model external import workflow. See [`ollama-store-migration.md`](ollama-store-migration.md).

- The CLI never copies, moves or deletes provider model files directly.
- For Ollama, model installation and deletion are delegated only to a Romy-managed Ollama endpoint, resolved to its configured managed physical store.
- Every enabled Romy-managed backend mapped to the same canonical provider + store path is a consumer of that store. External backends never become managed-store consumers.
- Installs, deletes and assignment updates use the same per-store cancellable exclusive lock. Duplicate pulls are rejected across managed endpoint IDs. Successful operations are verified through managed consumers only.
- The lock coordinates mutations submitted through this Romy Core and other Core processes sharing its state directory. The v12.5 Gentoo Ollama 0.40.18 patch adds a provider-side cross-process lock for direct API clients after it is integrated into the existing overlay and rebuilt. `model-storage discover` reports whether each listener exposes the expected provider-lock marker; direct clients remain unprotected until that marker is present.
- A managed backend endpoint is not proof of a hardware target. `backends probe <id>` is restricted to Romy-managed runtimes and reports process-attributed NVIDIA/DRM device evidence, Vulkan-derived device role and known Ollama visibility overrides. External registrations are not probed.

The current API/CLI slice does not yet expose the owner-directed Manage import
workflow. External backend probe/inventory/routing/assignment paths remain
disabled by design. The future import flow must be Manage-only and let the user
choose whether the original installation remains or is removed after verified
import; it must not enable general external API/CLI/library use.

See [`task-routing.md`](task-routing.md) for the internal tiny-model dispatcher, route validation and current proposal-only boundary.

### Store discovery

Run `romyctl model-storage discover` to inspect effective provider model
directories and filesystem identities for Romy-managed runtimes. External
backend registrations are acknowledged as `not-inspected`: Core does not read
their listener process, environment, API or model store, and does not add them
to managed-store consumer lists.
