# Ollama model-store discovery, integrity and migration (v12.5)

## Design

Romy keeps one authoritative managed Ollama store and allows multiple
Romy-managed Ollama runtimes to consume it. Endpoint count does not imply
store count. v12.5 resolves only enabled backends whose runtime lifecycle is
explicitly managed by Romy, using the managed runtime environment and explicit
managed store mapping. External registrations are acknowledged but their
listener processes, API, environment and model paths are not inspected.
Managed store directories are identified by filesystem device+inode where
supported; canonical-path identity is labelled as weaker evidence.

`romyctl model-storage discover` and
`GET /api/v1/settings/model-storage/discovery` are read-only. Managed backends
report managed store path source, filesystem identity, managed consumers and
provider-lock status. External registrations are present only as
`not-inspected` awareness records. Romy recognizes the legacy `flock-v1`
marker and the current `flock-directory-v1` marker on running managed
endpoints. A recognized marker does not mean different lock versions
coordinate with one another.

## Gentoo provider-side lock

Core-level locks coordinate jobs inside this Core and Core processes sharing the same state lock directory. They cannot protect direct HTTP requests to an Ollama process or an independent client. The tested Gentoo Ollama 0.40.18 patch adds a Linux cross-process `flock(2)` on an open file descriptor for the effective `OLLAMA_MODELS` directory itself. Processes opening the same physical directory inode coordinate through the same kernel lock; no `.romy-model-store.lock` file is created.

The patch covers pull, push, create, blob upload, copy, delete and Ollama startup repair/prune. Read-only inventory and inference are not locked. The current patch advertises `X-Romy-Model-Store-Lock: flock-directory-v1`. Romy also recognizes the older `flock-v1` marker for discovery compatibility, but the older lock-file implementation and directory-inode implementation are different lock objects: do not mix those provider versions on one shared store and do not assume they interoperate.

On ZN2 the tested patch was first deployed as a Portage user patch at `/etc/portage/patches/sci-ml/ollama-0.40.18/100-romy-modelstore-lock.patch`, built into a binary package, installed, and the three production Core-managed endpoints were restarted. The same exact patch is now included in the Romy-maintained `sci-ml/romy-ollama` ebuild in the `romycore` repository (`sci-ml/romy-ollama/files/100-romy-modelstore-lock.patch`). This is the reproducible packaging location; however, the renamed package and virtual-provider graph still require a fresh Portage pretend/build validation from the imported overlay. Preserve current CUDA/ROCm/Vulkan/CPU and GGML integration. Do not create a duplicate provider ebuild or modify `/usr/bin/ollama` in place. `model-storage discover` reports endpoints that do not return a recognized marker.

## Inspect a store

Build the dedicated migration utility:

```sh
go build -o romy-store-migrate ./cmd/romy-store-migrate
```

Inspect a single store without modifying it:

```sh
sudo ./romy-store-migrate plan \
  --source /srv/models/providers/ollama/models \
  --destination /srv/models/providers/ollama/models
```

That example intentionally refuses because source and destination are the same store. To audit the old store against the new SSD store, use the migration plan below.

## Legacy-store plan (dry run)

```sh
sudo ./romy-store-migrate plan \
  --source /var/lib/ollama/.ollama/models \
  --destination /srv/models/providers/ollama/models
```

The plan is read-only. It:

- walks both `manifests/` (legacy regular files) and `manifests-v2/` (Ollama v2 content-addressed symlinks) without following directory symlinks;
- validates that each v2 manifest symlink points directly to a SHA-256 blob inside the same store;
- follows manifest-list child-manifest digests recursively, then hashes every referenced manifest/config/layer blob and checks declared sizes;
- reports missing and corrupt blobs, invalid manifests, conflicting model references, already-present blobs and manifests, and the number of bytes that would be copied;
- reuses destination orphan blobs only when their content hash and size exactly match the source digest;
- checks local process state to determine whether an Ollama server is still using either store.

The process check fails closed when an Ollama server's store cannot be determined. Run as root so `/proc` environment inspection is not blocked by service-account permissions. A running provider is an execution blocker; the plan itself remains read-only.

## Approved copy

Copy is a separate action and requires both `--execute` and root privileges:

```sh
sudo ./romy-store-migrate copy \
  --source /var/lib/ollama/.ollama/models \
  --destination /srv/models/providers/ollama/models \
  --execute \
  --owner-user romycore \
  --owner-group romycore
```

Do not run this until the dry-run has no data-integrity blockers and an explicit maintenance window has been arranged so no Ollama server is using either store. The tool does not stop services. It refuses to copy if a matching `ollama serve` process is running. This is intentionally conservative: it prevents an uncoordinated writer from changing manifests or blobs while the migration is in progress.

The copy operation acquires an exclusive `flock(2)` on the destination model-store directory inode itself, matching the current `flock-directory-v1` Ollama provider patch. It then rechecks that no local Ollama server has started against either store, re-plans under the lock, copies only missing SHA-256 blobs using temporary files and atomic no-replace links, then copies legacy manifests and recreates v2 manifest symlinks only after their target blobs are present. It verifies the completed destination, including recursive manifest-list references. Directory ownership/modes on newly created destination paths are set to the requested owner/group and setgid `2770`; copied files are `0660`. The existing destination content is never overwritten. Conflicts, corruption or symlinks escaping the store stop the operation.

## Resume and rollback

An interrupted copy leaves already verified content in the destination and never removes source files. Run `plan` again; exact verified artifacts are reported as already present and only remaining missing artifacts are eligible for copying. The source store is the rollback copy and remains untouched by this utility. After the new store is independently validated, an operator may choose to keep, archive or remove the old source through a separate, explicitly reviewed cleanup step. There is no `--delete-source` option.

For stronger rollback before a large migration, take an appropriate filesystem/storage snapshot or backup outside this tool. This utility is an integrity-checked store copier, not a general backup scheduler or snapshot manager.

## Import versus whole-store migration

The only permitted external model interaction is an explicitly selected,
source-preserving import into Romy's managed store. That operation must not
stop, reconfigure, probe or otherwise change the external service or its
workflows. This utility is not that per-model import workflow: it copies an
entire Ollama store as a separately approved data migration.

## ZN2 boundaries

The production endpoints 11434, 11435 and 11436 share `/srv/models/providers/ollama/models`. The external v10 test endpoint 11437 must remain a separate development service; this utility never stops it. If it is using the destination store, the process check blocks a copy. The v10 Core process itself is not a cleanup target. ComfyUI and `/srv/aistor` are outside this Ollama migration. The 8 TB `vault` volume is outside the Romy storage plan entirely.
