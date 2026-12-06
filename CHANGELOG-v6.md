# Romy backend foundation v6

## Added

- Added a provider adapter registry with an explicit provider-neutral lifecycle contract; Ollama is currently the only implemented adapter.
- Added `NewServiceWithProviders` so builds can register adapters without hardwiring model-management logic to Ollama.
- Generalized backend validation to accept valid provider identifiers, while requiring a matching registered adapter at service registration/update time.
- Added a provider-neutral model catalogue. Exact digest+format artifacts can be represented across multiple provider installations without losing provider-specific installation references.
- Added per-artifact provider lists and stable display aliases; digestless entries are kept provider-scoped.
- Added configurable top-level model-storage settings and provider-specific store registrations.
- Added read-only model-store diagnostics and explicitly approved directory preparation. Saving storage settings and removing a store registration never moves or deletes files.
- Added CLI model-storage commands and provider listing (carried forward from the work-in-progress branch).
- Removed automatic selection of the development machine's `/srv/kb` and `/srv/aistor` paths from default storage selection. Mount discovery must suggest locations; the user chooses them.
- Added tests for provider registry behavior, model catalogue identity rules, model-store normalization and non-destructive preparation.

## Safety and scope

- No provider store is migrated or moved by this release.
- No existing Ollama endpoint or service configuration is modified.
- The Ollama adapter remains the only implemented provider. Other adapter integrations are future work.
