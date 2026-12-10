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

## Historical ZN2 runtime migration notes — superseded

The following records the earlier machine-specific migration plan. It is not
permission for Romy to adopt package-managed services or their stores.

Existing package-managed Ollama services remain external and untouched by
Romy. Romy must not stop, disable, inspect, query, reconfigure or remove them.
If the owner wants a separate Romy-owned runtime, it must be installed into
Romy's environment and launched as a distinct instance. Any model transfer
from the old store must use Manage import: the user chooses whether to leave
the original in place or remove it after successful verification of the
Romy-owned copy.

The production endpoints 11434, 11435 and 11436 may be coordinated as
Romy-owned consumers only after they are installed/imported into Romy's
environment and launched by Core. Store inventory, locks and diagnostics
must never include non-owned services. The external v10 test endpoint 11437
remains outside Romy's ownership and is not inspected or treated as a store
consumer.


## v12.5 physical-store discovery and legacy migration

Run the read-only endpoint/store discovery first:

```sh
romyctl --api http://127.0.0.1:8092 model-storage discover
```

The whole-store migration utility is restricted to Romy-owned stores. It does
not scan process tables or read external process environments. Do not run it
against the legacy package-managed store or a store shared with external
endpoint 11437. A selected model from a non-owned store must use the Manage
import workflow and the user's explicit original-retention/removal choice.
The utility's plan/copy commands remain for verified migration between
Romy-owned stores only; it preserves the source and verifies copied content.
