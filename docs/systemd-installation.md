# Gentoo systemd installation (v12.3; v12 system unit retained)

This deployment installs the existing Go Romy Core as one system service. It does not create a second provider supervisor or one systemd unit per provider. The existing v11.1 runtime manager remains the only owner of Romy-managed provider processes.

## Runtime identity

- Account and primary group: `romycore:romycore`.
- System account, no login home (`/nonexistent`), shell `/sbin/nologin`.
- Core starts at machine boot through `romy.service`.
- Core launches and stops its explicitly registered managed Ollama runtimes as child processes under the same `romycore` identity.
- GPU device access is granted through the `render` and `video` supplementary groups.
- The desktop user is not replaced and no separate AI desktop session is created.

## Install the identity and directory policy

Install the binaries as `/usr/bin/romy-core` and `/usr/bin/romyctl`. Install the unit and policy files:

```sh
sudo install -Dm0644 packaging/systemd/romy.service \
  /usr/lib/systemd/system/romy.service
sudo install -Dm0644 packaging/systemd/romy-wg-pool.service \
  /usr/lib/systemd/system/romy-wg-pool.service
sudo install -Dm0644 packaging/systemd/romy-wg-sync.service \
  /usr/lib/systemd/system/romy-wg-sync.service
sudo install -Dm0644 packaging/systemd/romy-wg-sync.path \
  /usr/lib/systemd/system/romy-wg-sync.path
sudo install -Dm0644 packaging/systemd/sysusers.d/romycore.conf \
  /usr/lib/sysusers.d/romycore.conf
sudo install -Dm0644 packaging/systemd/tmpfiles.d/romycore.conf \
  /usr/lib/tmpfiles.d/romycore.conf

sudo systemd-sysusers /usr/lib/sysusers.d/romycore.conf
sudo systemd-tmpfiles --create /usr/lib/tmpfiles.d/romycore.conf
```

Before enabling the service, ensure the intended SSD paths exist and their ownership/permissions have been migrated deliberately. The unit grants write access to `/srv/models`, `/srv/kb` and `/srv/aistor`; it does not change their ownership. It does not include the 8 TB vault path.

## Preserve the existing Core configuration

The machine's existing backend IDs and capability assignments must be migrated into `/etc/romycore/config.json`; do not create duplicate backends. Preserve the current configuration as a dated backup before installing the copy. The new service must not start with an empty/default configuration if the existing Core configuration is available. After Core starts, select system runtime mode with `romyctl runtime mode system`, set the model-storage root to `/srv/models`, and verify storage paths before enabling provider auto-start.

## Outbound WireGuard pool lifecycle

Romy's outbound pool consists only of the explicitly managed
`/etc/wireguard/romy-wgN.conf` interfaces. The inbound `wg-admin` interface
is a separate administration path and is never included in pool reconciliation.

`romy.service` orders startup behind `romy-wg-sync.service` and
`romy-wg-pool.service`. The latter runs as root before Core and invokes
`romy-provision wg-sync --connect-all`: staged changes are applied first,
then every installed `romy-wgN.conf` is brought up if it is not already
active. An already-up route is left untouched. The path unit continues to
apply later staged imports, connect requests and removals.

The loopback-only HTTP/CONNECT WGPool proxy is part of the Go Core process.
It starts before managed child runtimes and is closed with Core. Its router
rediscovers active `romy-wgN` links dynamically, so a Core restart recreates
the proxy while retaining healthy kernel tunnels. External traffic remains
fail-closed when no outbound pool route is available; loopback/private-LAN
traffic remains direct. Nothing in this lifecycle starts, stops or rewrites
`wg-admin` or any unrelated host WireGuard interface.

## Enable Core

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now romy-wg-sync.path
sudo systemctl enable --now romy.service
systemctl status romy.service --no-pager
```

The default API binds to `127.0.0.1:8092`. The browser interface is a client of this Core; it must not launch a second Core instance.

## Existing Ollama backends

The established backend IDs are retained. Register these existing backends as `managed` in the existing v11.1 runtime manager; do not add duplicate backend records:

| Existing backend ID | Endpoint | Execution path |
|---|---|---|
| `ollama-local` | `127.0.0.1:11434` | NVIDIA CUDA |
| `ollama-legacy-11435` | `127.0.0.1:11435` | AMD iGPU Vulkan |
| `ollama-legacy-11436` | `127.0.0.1:11436` | CPU |

Per-runtime environment overlays are stored in each existing runtime registration. The manager's existing `runtime register` command supports repeatable `--env KEY=VALUE` flags and `--models` for the provider-native `OLLAMA_MODELS` path. No new supervisor or provider unit is introduced here.

The owner must handle any old package-managed Ollama listeners outside Romy before enabling a separate Romy-owned runtime. Romy does not stop, disable, inspect or reconfigure those external services. The currently installed Ollama services use the legacy `ollama` identity; v12 launches Romy-owned provider children as `romycore`.

## Configuration and state

- Configuration: `/etc/romycore/config.json`
- State and job history: `/var/lib/romycore/`
- Runtime logs: `/var/lib/romycore/runtime/`
- Initial model-storage root: `/srv/models`

`HOME=/var/lib/romycore` is an application environment for child runtimes only; the Unix account itself has no home directory. Configuration migration must preserve the three existing backend IDs and capability assignments.

## Safety boundary

The systemd unit manages the single Go Core. Managed Ollama child processes are started, monitored and stopped by the existing Core runtime manager. The old Ollama units are stopped and disabled before Core starts replacement runtimes. Keep their unit files and drop-ins backed up until all three managed children pass inference tests; remove the obsolete unit files only after that verification. The Knowledge Library and ComfyUI integrations are not falsely marked as managed Ollama processes; their runtime adapters remain subsequent integration work in the same unified application architecture.
