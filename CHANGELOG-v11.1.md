# Romy v11.1

## Runtime environment correction

- Fixed managed Ollama startup when the Romy Core process inherits a global `OLLAMA_HOST` pointing at another endpoint. The configured backend URL now takes precedence over the Core environment.
- Kept validation for an explicitly configured, conflicting per-runtime `OLLAMA_HOST` override.
- Added regression coverage for inherited and explicitly configured `OLLAMA_HOST` values.
