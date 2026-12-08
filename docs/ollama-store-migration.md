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
- does not inspect system processes or external services; process inspection is outside this utility's scope.

The plan does not establish whether any external service uses either path. Use this utility only for Romy-owned stores and stop Romy's own runtimes through Core before copying. Never run it against a store that remains externally owned or shared.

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

Use this utility only for Romy-owned source and destination stores. Before running it, stop Romy's own runtimes through Core and arrange a maintenance window. The utility does not scan system processes or inspect external services. It cannot establish whether a non-owned process uses a path; do not use it on an externally owned/shared store. A selected external model must use the Manage import workflow.

The copy operation acquires an exclusive `flock(2)` on the destination model-store directory inode itself, matching the current `flock-directory-v1` Ollama provider patch. It re-plans under the lock, copies only missing SHA-256 blobs using temporary files and atomic no-replace links, then copies legacy manifests and recreates v2 manifest symlinks only after their target blobs are present. It verifies the completed destination, including recursive manifest-list references. Directory ownership/modes on newly created destination paths are set to the requested owner/group and setgid `2770`; copied files are `0660`. The existing destination content is never overwritten. Conflicts, corruption, changing source content or symlinks escaping the store stop the operation. The utility never scans system processes or contacts provider endpoints.

## Resume and rollback

An interrupted copy leaves already verified content in the destination and never removes source files. Run `plan` again; exact verified artifacts are reported as already present and only remaining missing artifacts are eligible for copying. The source store is the rollback copy and remains untouched by this utility. After the new store is independently validated, an operator may choose to keep, archive or remove the old source through a separate, explicitly reviewed cleanup step. There is no `--delete-source` option.

For stronger rollback before a large migration, take an appropriate filesystem/storage snapshot or backup outside this tool. This utility is an integrity-checked store copier, not a general backup scheduler or snapshot manager.

## Import versus whole-store migration

A discovered external model may be imported only through the user-selected
Manage workflow. The user chooses whether to leave the original installation
in place or remove it after Romy verifies the imported copy. Romy never stops,
reconfigures, probes or otherwise changes the external service or its
workflows. This utility is not the per-model import workflow; it is limited to
migration between Romy-owned stores and never deletes the source.

## ZN2 boundaries

The production endpoints 11434, 11435 and 11436 are Romy-owned runtimes sharing `/srv/models/providers/ollama/models`. The external v10 test endpoint 11437 remains outside Romy's ownership and is never queried, inspected or stopped. If a store is shared with that external service, it is not eligible for this Romy-owned whole-store migration utility. The v10 Core process itself is not a cleanup target. ComfyUI and `/srv/aistor` are outside this Ollama migration. The 8 TB `vault` volume is outside the Romy storage plan entirely.
