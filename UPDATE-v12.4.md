# Upgrade to Romy v12.4

This is a complete source release based on v12.3. It does not change the configuration schema, service identity, runtime registrations, storage paths or provider lifecycle.

## Build and validate

```sh
go test ./... &&
go vet ./... &&
go test -race ./... &&
go build -o romy-core ./cmd/romy &&
go build -o romyctl ./cmd/romyctl
```

## Activate on ZN2

After validation succeeds:

```sh
sudo install -Dm0755 romy-core /usr/bin/romy-core
sudo install -Dm0755 romyctl /usr/bin/romyctl
sudo systemctl restart romy.service
romyctl --api http://127.0.0.1:8092 runtime status
```

Restarting `romy.service` restarts Core and its three Core-managed Ollama child processes. It does not stop ComfyUI or the external test endpoint on port 11437. The separate v10 development Core is not affected.

## Verify explicit task routing

```sh
romyctl --api http://127.0.0.1:8092 router plan \
  --task "Proofread this paragraph, correct spelling and grammar, and preserve the original meaning: Romy should choose the best available model and runtime for every task without requiring the user to configure endpoints manually."
```

For this explicit atomic proofreading task, the result should contain one `text.proofread` step and no paraphrase-only clarification. A genuine question in the clarification field remains blocking. Hardware verification warnings may remain until a live device-execution observation verifies the configured placement; v12.4 does not infer that status from environment hints alone.
