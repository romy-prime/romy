# Gentoo Ollama shared-model-store lock patch

`patches/ollama-0.40.18-romy-model-store-lock.patch` targets the Gentoo
Ollama **0.40.18** source used for the ZN2 CUDA/Vulkan/CPU build. The tested
version is the directory-inode implementation identified by
`X-Romy-Model-Store-Lock: flock-directory-v1`.

## Lock design and scope

On Linux, the provider opens the effective `OLLAMA_MODELS` directory and
acquires an exclusive `flock(2)` on that directory file descriptor. Separate
Ollama processes opening the same physical directory inode coordinate through
the same kernel lock. The implementation does not create a lock file. All
processes sharing the store must have sufficient directory access and must run
a compatible provider-lock implementation.

The patch serializes these native HTTP API mutations:

- `POST /api/pull`
- `POST /api/push`
- `POST /api/create`
- `POST /api/blobs/<digest>`
- `POST /api/copy`
- `DELETE /api/delete`

It also serializes Ollama startup blob repair and prune. Read-only inventory,
inference, `/api/tags` and `/api/ps` are not locked. The lock remains held for
the complete handler lifetime, including streamed pull and push operations.

The older `flock-v1` implementation used a lock file and therefore uses a
different kernel lock object. Romy continues to recognize that marker for
discovery compatibility, but `flock-v1` and `flock-directory-v1` providers
must not be mixed on one shared store. The migration utility's current lock
uses the directory inode and interoperates with `flock-directory-v1`.

## ZN2 test deployment

The new patch was first tested independently through Portage's user-patch
mechanism at:

```text
/etc/portage/patches/sci-ml/ollama-0.40.18/100-romy-modelstore-lock.patch
```

The build used the existing Gentoo `sci-ml/ollama-0.40.18::gentoo` ebuild,
`--buildpkgonly`, and local source patches. Portage applied all patch files,
compiled Ollama, created the binary package, and the binary package was then
merged. The tested patch SHA-256 was:

```text
9e7b2db4b107a672cf0e81f3807bab6d8cd08a38eab41c827a14a1cabee65547
```

After restarting the three production Core-managed endpoints (11434, 11435
and 11436), each returned `flock-directory-v1`. The three listeners resolved
to `/srv/models/providers/ollama/models` with the same filesystem device and
inode. An external directory `flock` blocked each endpoint's pull handler,
and a 15-case test covering push, create, blob upload, copy and delete across
all three endpoints passed. Requests intentionally used invalid/incomplete
payloads and returned HTTP 400 only after the lock was released; no model
mutation was performed. This validates middleware lock acquisition and
serialization, not successful mutation semantics or startup-maintenance
contention.

The external v10 test endpoint on 11437 remains external by design and was not
verified as participating in the new lock protocol. It shares the same
configured store and must be treated as an unverified writer; do not claim
store-wide protection while it is active without separately verifying its
provider lock.

## Reproducible ebuild integration in `romycore`

The Portage user-patch test proves that the patch applies and builds against
the Gentoo 0.40.18 source used for the ZN2 installation. The exact tested
patch is now included in the Romy-maintained ebuild at
`romycore/sci-ml/romy-ollama/files/100-romy-modelstore-lock.patch`; its
SHA-256 must remain
`9e7b2db4b107a672cf0e81f3807bab6d8cd08a38eab41c827a14a1cabee65547`.

The package was renamed to `sci-ml/romy-ollama` to distinguish it from the
Gentoo upstream `sci-ml/ollama` package. The patch has not yet been validated
by a fresh Portage resolution and build using the imported `romycore` tree.
Validate the new atom, its `virtual/ollama` and `virtual/ggml` dependencies,
USE forwarding, Manifest and ebuild-managed patch application before treating
this packaging migration as complete. Preserve CUDA, ROCm, Vulkan, CPU,
install-path and Gentoo-specific changes. Do not create a duplicate Ollama
provider ebuild or patch `/usr/bin/ollama` in place.

The Portage user-patch copy records the original ZN2 test deployment. It
should not be applied in addition to the ebuild-managed copy during the same
source build.
