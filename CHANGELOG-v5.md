# Romy backend foundation v5

## Added

- Added `romyctl`, an API-first command-line manager that talks to the same versioned HTTP API intended for the future GUI.
- Added backend list/probe/add, capability list, per-backend and aggregated model inventory, approved model install/delete, capability assignments, job inspection/cancellation, and explicit Ollama catalogue search commands.
- Added explicit `--yes` confirmation requirements for model installation and deletion.
- Added `ROMY_API_BASE_URL` and global `--api` endpoint selection for side-by-side development instances.
- Added CLI request tests, including confirmation that no model-install API request is made without explicit approval.

## Important scope note

This release adds the first CLI client. It does not yet implement the provider-neutral model registry, model-store root configuration, provider storage discovery, safe store migration, ComfyUI model management, or non-Ollama model adapters. The current provider operations remain Ollama-only. The existing model stores are not modified by this release.
