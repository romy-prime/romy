# v12.5 — physical model-store discovery and integrity-safe migration

v12.5 extends the existing v12.x Core/model-manager foundation. It preserves configuration schema 4, the single `romy.service`, the `romycore:romycore` system identity, the existing runtime manager, the v12.4 tiny-model routing behavior and the single-store/multiple-endpoint design on ZN2.

## Added

- Read-only model-store discovery API and CLI (`GET /api/v1/settings/model-storage/discovery`, `romyctl model-storage discover`).
- Effective Ollama store discovery from a live local listener's `OLLAMA_MODELS` or `HOME/.ollama/models`, the managed runtime environment when a process is stopped, explicit backend paths and finally one unambiguous configured provider-store mapping.
- Physical store identity using filesystem device+inode on Linux, with canonical-path identity clearly labelled when physical identity is unavailable.
- Shared-consumer grouping across enabled endpoints and mismatch warnings when the live listener path differs from the configured path.
- Provider-lock discovery recognizes the legacy `flock-v1` marker and the current directory-inode `flock-directory-v1` marker; the protocols are not interchangeable.
- Standalone `romy-store-migrate` utility with read-only inventory/plan and explicitly approved source-preserving copy.
- SHA-256 and manifest-size verification across both Ollama legacy `manifests/` files and v2 `manifests-v2/` blob symlinks, including recursive manifest-list child references.
- Destination conflict detection, orphan-blob reuse only after content verification, rejection of symlinks that escape the store, atomic no-replace blob/manifest writes, v2 symlink recreation after blobs are copied, manifests-last ordering and resumable partial copies.
- Migration execution guard that refuses to copy while a local Ollama `serve` process uses the source or destination. The tool does not stop providers or remove source data.
- Version-pinned Gentoo Ollama 0.40.18 provider patch for cross-process locking of native API mutations and startup repair/prune. The tested patch is included in the Romy-maintained `sci-ml/romy-ollama` ebuild in `romycore`; Romy itself does not install or modify Ollama binaries.

## Preserved

- One authoritative Ollama model store can serve the CUDA, Vulkan and CPU endpoints.
- Core-level shared-store job/assignment coordination and the v12.4 single-endpoint route normalization.
- Existing CUDA, AMD Vulkan and CPU environment profiles; no new per-provider systemd units or supervisor.
- Existing configuration schema version 4 and runtime registration IDs.

## Not claimed as complete

- On ZN2, the directory-inode provider patch is active in the tested Portage user-patch build and the three production Core-managed endpoints advertise `flock-directory-v1`. The patch is also present in the `romycore` `sci-ml/romy-ollama` ebuild; a fresh Portage resolution/build from the renamed package and imported overlay remains to be validated.
- The actual ZN2 `/var/lib/ollama` to `/srv/models` copy has not been run by this source release. It requires a clean dry-run and a separately approved maintenance window; the legacy source is never deleted by the utility.
- Filesystem snapshot scheduling, generic backup management, non-Ollama provider adapters and v13 workflow execution remain future work.

## ZN2 validation addendum — 2026-12-06

- The new Ollama 0.40.18 provider patch was tested through `/etc/portage/patches/sci-ml/ollama-0.40.18/`, built as a binary package without an initial merge, then installed from that binary package. The exact tested patch SHA-256 is `9e7b2db4b107a672cf0e81f3807bab6d8cd08a38eab41c827a14a1cabee65547`. The exact patch is now included in `romycore/sci-ml/romy-ollama`; the renamed ebuild and virtual-provider dependency graph have not yet had a fresh Portage validation.
- The three production Core-managed endpoints (11434, 11435, 11436) share `/srv/models/providers/ollama/models`, resolve to the same filesystem device/inode, and advertise `flock-directory-v1`. Romy discovery reports the provider lock as verified for all three.
- Runtime lock-wait checks passed for pull on all three endpoints and for push, create, blob upload, copy and delete on all three endpoints (18 checks total). Each test held an external `flock` on the model-store directory inode; intentionally invalid requests returned HTTP 400 only after the lock was released. No model mutation was performed.
- Romy discovery now recognizes both `flock-v1` and `flock-directory-v1`. The v12.5 migration utility was updated to lock the destination directory inode, matching the current provider patch; `go test ./internal/storage -count=1` passed, and the updated `romy-store-migrate` binary built successfully. The legacy `flock-v1` lock-file protocol is a different lock object and must not be mixed with the directory-inode protocol on one shared store.
- The separate external v10 test endpoint 11437 remains outside the production Core runtime manager by design. Its provider lock was not verified, so it remains an unverified external writer while it shares the production store.
- No successful live model mutation, startup-maintenance contention test, or legacy-store copy was performed.
