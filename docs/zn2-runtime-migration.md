# ZN2 Ollama runtime migration into the v11.1 manager

This is the ZN2 migration mapping established for v12 and updated through v12.5 store discovery and migration safeguards. It reuses the three backend records already present in the Core configuration. Do not add duplicate backends or create per-provider systemd units.

## Existing backend records

| Existing ID | URL | Established execution path |
|---|---|---|
| `ollama-local` | `http://127.0.0.1:11434` | NVIDIA CUDA |
| `ollama-legacy-11435` | `http://127.0.0.1:11435` | AMD integrated GPU through Vulkan |
| `ollama-legacy-11436` | `http://127.0.0.1:11436` | CPU |

The previous services used the same `ollama` account and did not set `OLLAMA_MODELS` in their service definitions. The ZN2 SSD test instance explicitly used `/srv/models/providers/ollama/models`. v12 moves the existing backend processes into Core's manager and configures their `OLLAMA_MODELS` path explicitly; model data itself is migrated separately and must be verified before old storage is removed.

## Register the existing backends as Core-managed

Run these after `romy.service` is installed and running, `romyctl runtime mode system` has been selected, the three legacy Ollama units have been stopped/disabled, and the target SSD model-store directory is writable by `romycore`. They update the runtime ownership of existing backend IDs; they do not create new backend records.

```sh
romyctl --api http://127.0.0.1:8092 runtime mode system

romyctl --api http://127.0.0.1:8092 runtime register \
  --backend ollama-local --management managed \
  --executable /usr/bin/ollama \
  --models /srv/models/providers/ollama/models \
  --log /var/lib/romycore/runtime/ollama-cuda.log \
  --env HOME=/var/lib/romycore \
  --env CUDA_VISIBLE_DEVICES=0 \
  --env OLLAMA_FLASH_ATTENTION=1 \
  --env OLLAMA_KV_CACHE_TYPE=q8_0 \
  --env OLLAMA_KEEP_ALIVE=15m \
  --auto-start

romyctl --api http://127.0.0.1:8092 runtime register \
  --backend ollama-legacy-11435 --management managed \
  --executable /usr/bin/ollama \
  --models /srv/models/providers/ollama/models \
  --log /var/lib/romycore/runtime/ollama-vulkan.log \
  --env HOME=/var/lib/romycore \
  --env OLLAMA_VULKAN=1 \
  --env OLLAMA_IGPU_ENABLE=1 \
  --env CUDA_VISIBLE_DEVICES=-1 \
  --env ROCR_VISIBLE_DEVICES=-1 \
  --env GGML_VK_VISIBLE_DEVICES=1 \
  --env OLLAMA_KEEP_ALIVE=15m \
  --auto-start

romyctl --api http://127.0.0.1:8092 runtime register \
  --backend ollama-legacy-11436 --management managed \
  --executable /usr/bin/ollama \
  --models /srv/models/providers/ollama/models \
  --log /var/lib/romycore/runtime/ollama-cpu.log \
  --env HOME=/var/lib/romycore \
  --env OLLAMA_NUM_GPU=0 \
  --env OLLAMA_VULKAN=0 \
  --env CUDA_VISIBLE_DEVICES= \
  --env OLLAMA_FLASH_ATTENTION=1 \
  --env OLLAMA_KV_CACHE_TYPE=q8_0 \
  --env OLLAMA_KEEP_ALIVE=15m \
  --auto-start
```

The Vulkan environment is the configuration from the successful AMD iGPU test: integrated-GPU support enabled, CUDA and ROCm hidden, and Vulkan device index 1 selected. The CPU and CUDA entries retain their existing service configuration. Backend URL supplies each child's `OLLAMA_HOST`; do not set a different per-runtime host override.

## Validate before retiring model storage

1. Confirm all three registrations show `management=managed` and the expected environment overlays.
2. Confirm `/srv/models/providers/ollama/models` contains the intended model inventory and that `romycore` can read and write it.
3. Start each backend through `romyctl runtime start <existing-backend-id>` and validate its established CUDA, Vulkan/iGPU or CPU route.
4. Test Core shutdown and restart cleanup using the existing v11.1 manager.
5. Remove the obsolete Ollama unit files/drop-ins only after all three replacement runtimes are validated.
6. Only after comparing the old `/var/lib/ollama` inventory with the SSD inventory and deciding which old models are no longer needed should the old model store be removed.

All three registrations point at the same SSD Ollama model store, reflecting the single-store / multiple-execution-endpoint design. v12.5 resolves their effective model directories from managed runtime environments and live process environments, and groups them by physical filesystem identity. The Core coordinates installs, deletes and assignment changes with its cancellable per-store lock and verifies inventory through all configured consumers. No manual endpoint serialization is required for operations submitted through this Core.

Core-level locking alone does not protect direct Ollama API clients, the retained v10 test Core on port 11437, or independent Core instances using different state directories. The tested Gentoo Ollama 0.40.18 patch acquires `flock(2)` on the effective model-store directory inode and advertises `X-Romy-Model-Store-Lock: flock-directory-v1`. It is active on the three production Core-managed endpoints (11434, 11435 and 11436), which report the marker and resolve to the same physical store. The exact patch is included in the Romy-maintained `sci-ml/romy-ollama` ebuild in `romycore`; a fresh Portage validation of the renamed ebuild and virtual-provider dependencies remains pending. The external v10 test endpoint 11437 was not verified and remains an unverified external writer. Romy recognizes the older `flock-v1` marker for discovery compatibility, but that older lock-file protocol does not interoperate with the directory-inode lock.


## v12.5 physical-store discovery and legacy migration

Run the read-only endpoint/store discovery first:

```sh
romyctl --api http://127.0.0.1:8092 model-storage discover
```

For the complete legacy-store comparison, build `romy-store-migrate` and run the read-only plan as root so it can inspect all provider process environments and read `/var/lib/ollama`:

```sh
sudo ./romy-store-migrate plan \
  --source /var/lib/ollama/.ollama/models \
  --destination /srv/models/providers/ollama/models
```

The plan hashes manifests and referenced blobs, reports conflicts and bytes to copy, and checks for live Ollama processes using either store. It does not alter files. The `copy --execute` operation is only for a separately approved maintenance window after the tool reports that both stores are quiescent. It copies missing blobs first, manifests last, verifies the destination and never deletes or modifies the legacy source. A partial interrupted copy can be safely re-planned and resumed.

The ZN2 v10 test Core and external endpoint 11437 are separate from the three production Core-managed runtimes. The migration utility does not stop them; if the external provider process is using the destination store, its presence is reported as an execution blocker and the migration must remain a dry run until a maintenance window is deliberately scheduled. The v10 test Core process itself is not a cleanup target.
