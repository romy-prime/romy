# Romy Installer, Configuration, and Multi-Tier Memory Architecture

**Status:** Owner-approved architecture (2026-12-11)  
**Scope:** RomyCore first-run installation, `/etc/romycore.conf` + `/etc/romycore.d/` configuration hierarchy, portable systemd deployment, and multi-tier memory/context/knowledge storage infrastructure.

---

## 1. First-Run Application Installer (`romy-manager` + `romy-provision`)

Launching **Romy Manager** for the first time behaves as a complete application installer rather than a passive configuration screen that assumes `romy.service` is already configured and running.

### Responsibilities

The initial installer wizard (working offline before `romy.service` is active) coordinates an explicitly authorized provisioning step (`romy-provision` invoked via `pkexec` or `sudo`) to:

1. Establish Romy's filesystem locations and storage topology.
2. Create the dedicated `romycore:romycore` system user and group (plus GPU device groups such as `render` and `video` when present).
3. Establish safe ownership and permissions so `romycore:romycore` controls its own application storage, models, memory tiers, and knowledge stores without unrestricted access to the host system.
4. Validate, optionally prepare (only where explicitly authorized), mount, and persist optional dedicated storage partitions via systemd `.mount` units.
5. Configure the hardware-aware volatile RAM working-memory tier (`tmpfs`).
6. Create required directories and generate `/etc/romycore.conf` and `/etc/romycore.d/*.conf`.
7. Install, enable, and start the portable `romy.service` unit.
8. Verify every component (identity, mounts, directory writability, config validity, `romy.service` health, and Core API responsiveness) before declaring installation complete.

### Storage Topologies & Defaults

- **System-wide single-SSD default:** `/var/lib/romycore` (works immediately on any machine with only one SSD).
- **User-scoped install default:** `/home/<USER>/.local/share/romycore`.
- **Supported storage combinations:**
  1. **Single SSD** — primary storage root holds models, contexts, runtimes, workspace, and archive.
  2. **Primary SSD + Dedicated Fast SSD** — fast SSD partition for models, active warm contexts, ComfyUI, and working data.
  3. **Primary SSD + Deep Archive HDD** — HDD partition for deep retention and long-term archival storage.
  4. **Primary SSD + Dedicated Fast SSD + Deep Archive HDD** — separate primary/fast working and deep archival responsibilities.

### Partition-Only Safety Rule

When dedicating an SSD or HDD during installation, the installer **must request and accept only a specific partition** (for example `/dev/nvme0n1p1` or `/dev/sda3`) and **must refuse whole physical drive selection** (for example `/dev/nvme0n1` or `/dev/sda`).

- OS/system partitions (`/`, `/boot`, `/boot/efi`, active swap) are also rejected.
- Already-formatted and mounted partitions are preserved non-destructively by default.
- Filesystem creation (`mkfs`) is never performed without explicit per-partition authorization.
- Persistent mounts are managed via dedicated systemd `.mount` units under `/etc/systemd/system/` keyed by partition `UUID=` rather than mutating `/etc/fstab` directly.

---

## 2. Configuration Architecture (`/etc/romycore.conf` & `/etc/romycore.d/`)

Romy uses standard human-readable Linux `/etc` `.conf` syntax (`[section]` headers and `key = value` assignments—no JSON knowledge required for editing).

### Hierarchy & Explicit Precedence

1. **`/etc/romycore.conf`** — Universal default configuration baseline present on every Romy installation.
2. **`/etc/romycore.d/*.conf`** — Modular configuration snippets applied in strict lexical order (`00-*.conf` through `99-*.conf`), allowing Manager and subsystems to extend or override defaults without rewriting the base file:
   - `10-storage.conf` — Primary root, fast SSD, deep HDD archive, and layout paths.
   - `20-memory.conf` — Volatile RAM working-memory tier and tier retention policy.
   - `30-service.conf` — Core service bind address and runtime mode.
   - `40-knowledge.conf` — Knowledge/context integration settings.
   - `90-local.conf` — Local administrator overrides (highest precedence).

### Ownership Split

- **Romy Manager** (via `romy-provision` for system paths) owns creating, updating, and validating `/etc/romycore.conf` and `/etc/romycore.d/*.conf`.
- **Romy Core** reads, merges in deterministic lexical order, records per-key source provenance, and applies the resulting configuration at runtime.
- Existing runtime state in `/etc/romycore/config.json` (backend registrations, capability assignments, provider stores) remains compatible and preserved across upgrades.

---

## 3. Portable `romy.service` Model

The packaged `romy.service` unit contains **zero machine-specific storage paths** (no hardcoded `/srv/*` mounts) and **never requires per-machine systemd drop-ins** to grant access to user-selected storage folders:

- Uses `ProtectSystem=full` (protects `/usr`, `/boot`, `/efi`, and `/etc` read-only) with `ReadWritePaths=/etc/romycore` for runtime state.
- Does not set `ProtectHome=true` or `ProtectSystem=strict`, allowing standard Unix discretionary access control (`romycore:romycore` ownership/group permissions) to govern any user-selected storage root under `/var/lib/romycore`, `/mnt/...`, `/srv/...`, or `/home/...`.
- Retains kernel/privilege hardening (`NoNewPrivileges=true`, `PrivateTmp=true`, `ProtectKernelTunables=true`, `ProtectKernelModules=true`, `ProtectControlGroups=true`, `LockPersonality=true`, `RestrictSUIDSGID=true`).

---

## 4. Multi-Tier Memory, Context Engine & Knowledge Base Architecture

Romy's memory and knowledge infrastructure (`romy-think`, `romy-learn`, `romy-know`) separates information by value, usefulness, reuse frequency, modality, and retention lifecycle rather than storing flat chat transcripts.

### Five Logical Layers

1. **Transient Context** — Short-lived context for active conversations, tasks, and immediate reasoning.
2. **Working Memory (Volatile RAM Tier)** — Actively useful, frequently accessed working set held in a hardware-aware, size-capped volatile RAM filesystem (`tmpfs`, e.g. ~4 GiB cap on high-RAM hosts, scaled safely on smaller machines). Deliberately volatile: accelerates retrieval and processing while preventing continuous temporary database writes and SSD wear. Persistent source data always remains safely stored on SSD.
3. **Persistent Memory (Warm SSD Tier)** — Durable cross-session memory: established user preferences, useful experiences, extracted concept relationships, and recurring patterns.
4. **Knowledge Bases (`romy-know`)** — Structured, searchable knowledge across documents, research, technical references, and media assets.
5. **Deep Retention (Deep HDD Tier)** — Infrequently accessed or long-term archival material that remains retrievable and promotable back to hotter tiers when reused.

### Coordinated Model-Driven Roles

- **Active Context Enrichment:** Works alongside the live conversational model to assemble, enrich, and surface relevant working memory and knowledge.
- **Background Curation & Lifecycle Management:** Runs asynchronously to collect, clean, normalize, extract relationships, create searchable representations, track reuse, promote valuable material, and manage redundant, outdated, or low-value entries.
- Both roles operate as coordinated responsibilities within Romy's architecture rather than isolated systems.

### Modality-Aware Retention

Information is retained in formats appropriate to its modality rather than flattening everything to text:

- **Text & structured data:** Cleaned, normalized, indexed for search/RAG, and stored with provenance and structured metadata.
- **Images & rich media:** Actual visual information is preserved—for example, generating appropriately sized **WebP** representations for practical retrieval while retaining originals when required, alongside structured metadata—never discarding visual detail in favor of a text-only caption.
