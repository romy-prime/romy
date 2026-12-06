# Romy storage model and first-run setup

## Storage ownership and roles

Romy and the independent Knowledge Library share the same physical storage environment but must not share ownership of each other's files.

The current development machine has this intended layout:

| Mount | Device/filesystem from the supplied inventory | Owner and purpose |
|---|---|---|
| `/srv/kb` | 931.5 GiB NVMe partition, Btrfs | Primary Knowledge Library storage, plus a deliberately bounded Romy render-staging area |
| `/srv/aistor` | 1 TiB partition on the 9.1 TiB HDD, XFS | Optional long-term asset archive; source assets remain authoritative here |
| `/var/Vault` | 8 TiB partition on the same HDD, ext4 | Existing user storage; Romy must not assign or modify it without an explicit choice |

These are this machine's confirmed mount names from the user's inventory, not universal paths or capacity requirements for other installations. On other systems the installer must discover available filesystems and ask the user to select storage roles.

### Recommended directory boundaries on this machine

- `/srv/kb/bases`: Knowledge Library-owned knowledge collections, source records, extracted content and indexes. The independent Knowledge Library must own this path and its internal layout.
- `/srv/kb/render-staging`: Romy-owned temporary copies and intermediate assets needed by active production jobs. This area must have a configurable quota and a minimum-free-space guard so staging cannot consume space needed by the knowledge collections.
- `/srv/aistor/assets`: optional long-term asset archive, enabled only after the user confirms it. Archive originals are authoritative and must never be removed by staging cleanup.
- `~/InGest`: existing legacy document-intake folder when present. The Knowledge Library first-run setup should offer to retain it as the friendly **Document intake** location. Otherwise it should let the user choose or create a clearly named intake folder.

The Projects directory remains independently configurable and is not automatically placed on the Knowledge SSD. Model storage is a separate user-configurable role; provider-owned model files remain in the location configured for their backend (for example, an Ollama service's `OLLAMA_MODELS` directory). Romy must inspect whether endpoints already share a store before proposing changes, and must not silently relocate or duplicate provider-managed blobs. See [`model-storage-architecture.md`](model-storage-architecture.md).

## User-facing storage settings

The first-run setup and Settings UI must expose named storage roles:

| Setting | Required | Purpose | Current-machine suggestion |
|---|---:|---|---|
| Knowledge Library data root | Yes for the Library service | All knowledge bases, document records, indexes and metadata | `/srv/kb/bases` |
| Render staging | Yes for Romy media jobs | Bounded temporary workspace for assets required by active renders | `/srv/kb/render-staging` |
| Render staging quota | Yes before staging jobs are enabled | Caps Romy-managed staging consumption and preserves reserved free space for knowledge data | User chooses during setup; do not guess a fixed allocation |
| Document intake | Yes for ingestion workflows | User-selected folder for PDFs and other source documents | Existing `~/InGest` if present; otherwise ask the user and offer a friendly `~/Documents/Knowledge Intake` default |
| Projects | Yes for project workflows | Project manifests and user-owned working files | XDG data directory unless the user selects another volume |
| Asset archive | Optional | Long-term, authoritative asset collection | `/srv/aistor/assets`, suggested but disabled until confirmed |

Romy must not own the Knowledge Library database or its collection directories. The Library service owns its data root and asks for it in its own first-run setup. Romy records only the Library connection details and may display linked ingestion-job status through the Library API.

## First-run behavior

1. Discover mounted filesystems and report their actual filesystem, mount source, total capacity, available capacity and write permissions.
2. On this development machine, `/srv/kb` is the selected SSD mount. It is a development configuration example only; new installations must not auto-select it. Suggest discovered volumes to the user and require explicit selection.
3. Require the user to choose a staging quota and minimum-free-space reserve before enabling render staging. Never silently allocate an unlimited staging area on the same filesystem as the knowledge collections.
4. Show any detected additional filesystem as a possible archive volume, but leave the archive disabled until the user explicitly selects and confirms a directory.
5. Leave `/var/Vault` alone unless the user explicitly assigns it a role.
6. Preserve an existing `~/InGest` folder as a document-intake candidate; do not rename or move it automatically.
7. Confirm write access for the selected account before accepting the configuration. A mounted volume is not necessarily writable by an unprivileged user.
8. Saving a path setting must not silently create, move or delete user data. Provisioning directories and migrating content are separate, explicit operations with previews and verification.

## Archive and staging safety rules

- Archive files are authoritative originals. Staging cleanup must never delete, rename or modify archive originals.
- A production requests assets by stable identifier. Romy stages only the required assets into its bounded staging area before handing paths to a renderer or generation backend.
- Staged copies retain their source reference, size and checksum so Romy can trace each copy to its archive original.
- Staging must enforce both a configured quota and an SSD free-space floor. If either limit would be exceeded, the job must wait or ask the user to free space; it must not consume the Knowledge Library's reserved space.
- Cleanup may remove only Romy-managed temporary staging entries whose job/project references are no longer active. It must not recursively clean a user-selected root directory.
- The cleanup policy is configurable (`manual`, `after_success`, or `after_delivery`); the initial default is `manual` until the user deliberately changes it.
- With the optional archive disabled, the user can keep the complete creative asset set on another user-selected working location; the Knowledge Library remains on its separately selected data root.
- Changing a configured path must not silently move or delete existing data. Moving data is a separate, explicit operation with preview, copy, checksum verification and rollback handling.

## Model storage is provider-owned

Ollama model blobs remain in the model store configured for the selected Ollama service (`OLLAMA_MODELS` or that service's default). Romy must not copy Ollama's internal model blobs into the asset archive, Knowledge Library or render-staging area. The model store is a separate storage role. Romy resolves configured endpoints to provider stores and treats endpoints mapped to the same canonical path as consumers of one store. Its Core-level coordinator serializes model-manager mutations across those consumers while provider APIs retain ownership of native files and manifests. See [`model-storage-architecture.md`](model-storage-architecture.md).

## Current backend implementation

The Go core persists named storage settings and exposes:

- `GET /api/v1/settings/storage`
- `PUT /api/v1/settings/storage`
- `GET /api/v1/settings/storage/diagnostics` (read-only filesystem/mount/space inspection)

On Linux, new installations use per-user XDG defaults unless the user explicitly configures a storage root. Hardware discovery may show mounted filesystems, filesystems and free space, but it never automatically assigns `/srv/kb`, `/srv/aistor` or any other mount. Render staging is derived beneath the user-selected fast workspace. The Projects directory remains independently configurable.

The current endpoint does not yet enforce a staging quota, reserve SSD free space, provision directories, stage/copy archive assets or perform safe cleanup. Those are required before render jobs may use the staging area in production.
