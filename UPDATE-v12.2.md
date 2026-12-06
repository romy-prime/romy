# Upgrade the v12 source checkout to v12.2

This archive is a complete, integrated v12.2 source tree. It is not a nested source overlay or a second Go module. The v12 checkout remains untouched; extract this release beside it as `romy-dev-v12.2`.

## Extract and validate

```sh
mkdir -p ~/src/romy-dev-v12.2
unzip -o romy-backend-foundation-v12.2.zip -d ~/src/romy-dev-v12.2
cd ~/src/romy-dev-v12.2/romy_rebuild

go test ./... &&
go vet ./... &&
go test -race ./... &&
go build -o romy-core ./cmd/romy &&
go build -o romyctl ./cmd/romyctl
```

The archive contains one `romy_rebuild/` source root and one `go.mod` at that root. There is no nested module directory.

## Activate after validation

The live ZN2 systemd unit executes `/usr/bin/romy-core`; the CLI is `/usr/bin/romyctl`. Once the new source passes validation, install the two new binaries and restart only `romy.service` so its three auto-start managed Ollama child processes are restarted by Core:

```sh
sudo install -Dm0755 romy-core /usr/bin/romy-core
sudo install -Dm0755 romyctl /usr/bin/romyctl
sudo systemctl restart romy.service
```

Then verify: `romyctl --api http://127.0.0.1:8092 runtime status`. The retained v10 development Core on port 18093 and test Ollama endpoint 11437 are not stopped by this upgrade. ComfyUI on port 8188 is also not stopped. The existing v12 configuration, job history, runtime registrations and model-store files are not migrated or rewritten by this source update.

## v12.2 dispatcher correction

Core now applies high-precision deterministic capability grounding for explicit proofreading, research extraction and research synthesis requests. This prevents a small model from selecting an unrelated registered text capability (for example, `image.intent.classify` for proofreading). The deterministic correction is still subject to normal endpoint, modality and installed-model validation.

## Exercise the tiny-model dispatcher

```sh
romyctl --api http://127.0.0.1:8092 router plan --task "Proofread this text and preserve its meaning"
```

The dispatcher uses the smallest installed local text model at or below the configured tiny-model threshold, gathers live endpoint/model/runtime inventory, and proposes a route. Core validates the proposal against its capability and provider inventories. This command does not start a workflow or invoke arbitrary tools; the returned route remains approval-gated.

## Shared-store coordination boundary

Use Romy's v12.2 model-manager API for installs and deletions against a shared provider store. The selected endpoint performs the provider operation, while Core serializes mutations for that configured physical store and verifies the result through all configured consumers. Direct calls to Ollama APIs and independent Core processes with different state directories bypass this lock. The retained v10 test server must not submit model-store mutations concurrently with v12.2 operations.

No model files are moved, copied or deleted by the upgrade. The Gentoo Ollama/GGML provider-level lock patch and ebuild revision are separate packaging work and are not silently changed by this source archive.
