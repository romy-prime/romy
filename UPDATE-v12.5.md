# Updating the existing v12 system installation to v12.5

v12.5 is an additive source update over v12.4. It keeps configuration schema 4, the `romycore:romycore` identity, one `romy.service`, the existing three managed Ollama runtime registrations and the shared Ollama model store.

## Build and test

```sh
go test ./...
go vet ./...
go test -race ./...
go build -o romy-core ./cmd/romy
go build -o romyctl ./cmd/romyctl
go build -o romy-store-migrate ./cmd/romy-store-migrate
```

## Read-only discovery after installation

```sh
romyctl --api http://127.0.0.1:8092 model-storage discover
```

This reports the effective model path and physical identity for each endpoint, its shared consumers, whether live process environment inspection succeeded, and whether the running Ollama API exposes the Gentoo provider-lock marker.

## Build the migration utility

The migration utility can also be run separately without restarting Romy Core:

```sh
go build -o romy-store-migrate ./cmd/romy-store-migrate
sudo ./romy-store-migrate plan \\
  --source /var/lib/ollama/.ollama/models \\
  --destination /srv/models/providers/ollama/models
```

The plan is read-only and may report active provider processes as execution blockers. Since the v10 test endpoint 11437 currently shares `/srv/models`, it can legitimately block an actual copy. Do not stop the v10 test Core or ComfyUI merely to satisfy the check. Leave the command in plan mode until a deliberate provider maintenance window is scheduled; the migration utility never stops services itself.

The actual copy command requires `--execute`, root privileges and a clean preflight. It never deletes or changes source files. See [`docs/ollama-store-migration.md`](docs/ollama-store-migration.md).

## Gentoo provider patch

`packaging/gentoo/patches/ollama-0.40.18-romy-model-store-lock.patch` contains the tested Linux directory-inode provider-lock patch. On ZN2 it was first tested through `/etc/portage/patches/sci-ml/ollama-0.40.18/` and installed from a Portage-built binary package; all three production endpoints returned `X-Romy-Model-Store-Lock: flock-directory-v1`. The exact patch is now included in the Romy-maintained `sci-ml/romy-ollama-0.40.18` ebuild in the `romycore` repository at `sci-ml/romy-ollama/files/100-romy-modelstore-lock.patch`. The package rename, virtual-provider resolution and ebuild-managed build still require fresh Portage validation from the imported `romycore` repository. Preserve the existing GGML and CUDA/ROCm/Vulkan/CPU configuration. Do not patch the installed binary in place. The separate v10 test endpoint 11437 remains external and was not verified as participating in the provider lock.
