# Upgrade to Romy v12.3

This is a complete, integrated source release built on v12.2. It does not change the v12 configuration schema or systemd identity.

## Build and validate

```sh
go test ./... &&
go vet ./... &&
go test -race ./... &&
go build -o romy-core ./cmd/romy &&
go build -o romyctl ./cmd/romyctl
```

## Activate on ZN2

After all validation passes:

```sh
sudo install -Dm0755 romy-core /usr/bin/romy-core
sudo install -Dm0755 romyctl /usr/bin/romyctl
sudo systemctl restart romy.service
romyctl --api http://127.0.0.1:8092 runtime status
```

Restarting `romy.service` restarts only Core and its three Core-managed Ollama child processes. It does not stop the external Ollama test endpoint on port 11437 or ComfyUI on port 8188. The separate v10 development Core is not affected.

## Dispatcher recovery

The Ollama router request now supplies a JSON Schema in `/api/generate`'s `format` field. If the server rejects schema objects, the client retries in JSON mode. When the selected tiny model returns malformed JSON or fails generation for an explicitly recognizable task, Core retries with a smaller endpoint/model selection prompt. If that response is also malformed, Core may use a deterministic workload/runtime-ranked fallback for the explicit capability only. The plan warning identifies the fallback, its confidence is conservative, and execution still requires approval. Ambiguous tasks fail closed.

Exercise:

```sh
romyctl --api http://127.0.0.1:8092 router plan \
  --task "Proofread this paragraph, correct spelling and grammar, and preserve its original meaning."
```

A plan may include a `Warnings` entry describing the deterministic fallback if the tiny model fails both structured-output attempts. `router plan` remains read-only and does not execute the work.
