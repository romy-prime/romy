# Romy backend foundation v10

## Runtime identity and process attribution

- Defined a single runtime-identity model: single-user installs run Romy Core and Romy-managed providers as the same login user; future system-mode installs use one shared `romy` service account for all Romy-managed providers.
- Explicitly rejected a default design that creates one operating-system account per provider.
- Preserved distro-managed provider services and their package-defined accounts. Romy does not change ownership, service units, model stores or permissions behind the operator's back.
- Extended local Ollama probe output with the Core UID, listener socket UID(s) and an identity relationship (`same-user`, `different-user`, `mixed-users` or `unknown`).
- Replaced the generic cross-user process-discovery explanation with a specific UID-boundary diagnosis and the supported runtime-identity approach.
- Updated the OpenAPI schema and model-manager documentation.
- Added regression tests for listener UID parsing, same-user/different-user classification and actionable identity diagnostics.

## Scope boundary

- This release does not create Linux users, alter service units, move Ollama, migrate model stores or change GPU permissions.
- Per-provider service isolation and system-account provisioning require a future complete installer/service-management feature; they are not left as manual per-install chores.

## Validation

- `go test ./...`
- `go vet ./...`
- `go test -race ./...`
- Linux builds of `romy-core` and `romyctl`
