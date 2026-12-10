# Romy-Face (Browser Interface)

`web/` contains **Romy-Face**, Romy's browser interface served directly by `romy-core` at `http://127.0.0.1:8092/`.

## Architecture & Boundaries

- **API-only client:** Every operation calls Romy Core's versioned HTTP API under `/api/v1/...` defined in [`api/openapi.yaml`](../api/openapi.yaml). Romy-Face never talks directly to Ollama, llama.cpp, or other native connector endpoints and does not duplicate Core business logic.
- **TypeScript-ready modular ES modules:** Source files under `web/src/` use `// @ts-check` JSDoc types and a `tsconfig.json` (`checkJs: true`, `strict: true`) so the UI runs natively in modern browsers with zero build/npm dependencies (preserving offline Gentoo `romy-9999` builds) while being cleanly structured to adopt `.ts` compilation later without touching Core.
- **Embedded into `romy-core`:** `web/embed.go` embeds the static files via Go `embed.FS`.

## Current Views

1. **Studio** — Selectable Romy pipelines (`GET /api/v1/pipelines`, `POST /api/v1/pipelines/execute`) with automatic or explicit model/connector selection, suitability reasons, and sampling controls.
2. **Available Models** — Read-only unified live model catalogue (`GET /api/v1/models/catalog`) with search/filtering and one-click handoff to Studio.
3. **Availability** — Read-only view of configured connectors (`GET /api/v1/connectors`), declared vs. observed capabilities (`GET /api/v1/connectors/{id}/capabilities`), and installed connector profiles. Configuration, discovery, health probing, runtimes, and model lifecycle belong to **Romy-Manager**.
4. **Task Router** — Read-only pipeline proposal workspace (`POST /api/v1/router/plan`).
5. **Activity** — Read-only Core health, hardware inventory, runtime status, and job progress.
