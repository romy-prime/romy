package provision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"romy/internal/webacquire"
)

const (
	DefaultWireGuardStagingDir = "/var/lib/romycore/wireguard-staging"
	DefaultWireGuardTargetDir  = "/etc/wireguard"
)

var managedWGConfRe = regexp.MustCompile(`^(romy-wg[0-9]{1,2})\.conf$`)
var managedWGRemoveRe = regexp.MustCompile(`^remove-(romy-wg[0-9]{1,2})\.req$`)
var managedWGConnectRe = regexp.MustCompile(`^connect-(romy-wg[0-9]{1,2})\.req$`)

// WireGuardSyncReport summarizes one `romy-provision wg-sync` execution.
type WireGuardSyncReport struct {
	OK          bool      `json:"ok"`
	Activated   []string  `json:"activated"`
	Removed     []string  `json:"removed"`
	Skipped     []string  `json:"skipped,omitempty"`
	Errors      []string  `json:"errors,omitempty"`
	Message     string    `json:"message"`
	CompletedAt time.Time `json:"completed_at"`
}

// SyncWireGuardOptions configures where staged split-tunnel configs are read
// from and installed to (overridable in unit tests).
type SyncWireGuardOptions struct {
	StagingDir  string
	TargetDir   string
	StatusFile  string
	ConnectAll  bool // ensure every installed Romy pool config is active (service startup)
	SkipWGQuick bool // true in unit tests that do not invoke real wg-quick
}

// SyncWireGuard processes Romy's staged split-tunnel WireGuard configs and
// teardown requests strictly for `romy-wg[0-9]{1,2}` interfaces. Every config
// is re-validated against Romy's split-tunnel-always invariants before install,
// and every staged file is removed immediately after processing so private keys
// never linger in `/var/lib/romycore/wireguard-staging`.
func SyncWireGuard(ctx context.Context, opts SyncWireGuardOptions) WireGuardSyncReport {
	stagingDir := strings.TrimSpace(opts.StagingDir)
	if stagingDir == "" {
		stagingDir = DefaultWireGuardStagingDir
	}
	targetDir := strings.TrimSpace(opts.TargetDir)
	if targetDir == "" {
		targetDir = DefaultWireGuardTargetDir
	}
	statusFile := strings.TrimSpace(opts.StatusFile)
	if statusFile == "" {
		statusFile = filepath.Join(filepath.Dir(stagingDir), "wireguard-sync-status.json")
	}

	rep := WireGuardSyncReport{
		OK:          true,
		Activated:   []string{},
		Removed:     []string{},
		CompletedAt: time.Now().UTC(),
	}

	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			entries = nil
		} else {
			rep.OK = false
			rep.Errors = append(rep.Errors, fmt.Sprintf("read staging dir %s: %v", stagingDir, err))
			rep.Message = "Failed to read WireGuard staging directory."
			return rep
		}
	}

	if len(entries) == 0 && !opts.ConnectAll {
		rep.Message = "No staged WireGuard updates pending."
		return rep
	}

	replaceAll := false
	removeAll := false
	connectAll := opts.ConnectAll
	toRemove := map[string]bool{}
	toConnect := map[string]bool{}
	stagedConfs := map[string]string{} // iface -> path

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		fullPath := filepath.Join(stagingDir, name)
		switch {
		case name == "replace.flag":
			replaceAll = true
		case name == "remove-all.req":
			removeAll = true
		case name == "connect-all.req":
			connectAll = true
		case managedWGRemoveRe.MatchString(name):
			m := managedWGRemoveRe.FindStringSubmatch(name)
			toRemove[m[1]] = true
		case managedWGConnectRe.MatchString(name):
			m := managedWGConnectRe.FindStringSubmatch(name)
			toConnect[m[1]] = true
		case managedWGConfRe.MatchString(name):
			m := managedWGConfRe.FindStringSubmatch(name)
			stagedConfs[m[1]] = fullPath
		default:
			rep.Skipped = append(rep.Skipped, name+" (unrecognized staging file)")
			_ = os.Remove(fullPath)
		}
	}

	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		rep.OK = false
		rep.Errors = append(rep.Errors, fmt.Sprintf("create %s: %v", targetDir, err))
		rep.Message = "Failed to prepare /etc/wireguard directory."
		writeSyncReceipt(statusFile, rep)
		return rep
	}

	// Collect existing managed romy-wg*.conf files in targetDir for replace/remove-all.
	if removeAll || replaceAll {
		if existing, err := os.ReadDir(targetDir); err == nil {
			for _, e := range existing {
				if m := managedWGConfRe.FindStringSubmatch(e.Name()); len(m) == 2 {
					iface := m[1]
					if removeAll {
						toRemove[iface] = true
					} else if replaceAll {
						if _, keeping := stagedConfs[iface]; !keeping {
							toRemove[iface] = true
						}
					}
				}
			}
		}
	}

	// 1. Process removals cleanly (only managed romy-wg* interfaces!).
	removeList := make([]string, 0, len(toRemove))
	for iface := range toRemove {
		removeList = append(removeList, iface)
	}
	sort.Strings(removeList)
	for _, iface := range removeList {
		if !opts.SkipWGQuick {
			teardownManagedInterface(ctx, iface)
		}
		targetPath := filepath.Join(targetDir, iface+".conf")
		if err := os.Remove(targetPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			rep.Errors = append(rep.Errors, fmt.Sprintf("remove %s: %v", targetPath, err))
			rep.OK = false
		} else {
			rep.Removed = append(rep.Removed, iface)
		}
		_ = os.Remove(filepath.Join(stagingDir, "remove-"+iface+".req"))
	}
	if replaceAll {
		_ = os.Remove(filepath.Join(stagingDir, "replace.flag"))
	}
	if removeAll {
		_ = os.Remove(filepath.Join(stagingDir, "remove-all.req"))
	}

	// 2. Validate, install, immediately scrub staging copy, and activate each romy-wgN.conf.
	ifaceNames := make([]string, 0, len(stagedConfs))
	for iface := range stagedConfs {
		ifaceNames = append(ifaceNames, iface)
	}
	sort.Strings(ifaceNames)

	for _, iface := range ifaceNames {
		stagedPath := stagedConfs[iface]
		raw, err := os.ReadFile(stagedPath)
		// Immediately remove staged private-key file whether valid or not!
		_ = os.Remove(stagedPath)
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("read staged %s: %v", iface, err))
			rep.OK = false
			continue
		}
		if err := webacquire.ValidateSplitTunnelConfig(string(raw)); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %v", iface, err))
			rep.OK = false
			continue
		}

		// Tear down any existing interface BEFORE overwriting targetPath so the
		// old config's PreDown rules run cleanly and no leftover link blocks `up`.
		if !opts.SkipWGQuick {
			teardownManagedInterface(ctx, iface)
		}

		targetPath := filepath.Join(targetDir, iface+".conf")
		tmpPath := targetPath + ".tmp"
		if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("write %s: %v", targetPath, err))
			rep.OK = false
			continue
		}
		if err := os.Rename(tmpPath, targetPath); err != nil {
			_ = os.Remove(tmpPath)
			rep.Errors = append(rep.Errors, fmt.Sprintf("install %s: %v", targetPath, err))
			rep.OK = false
			continue
		}

		if !opts.SkipWGQuick {
			if err := runWGQuick(ctx, "up", iface); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("wg-quick up %s: %v", iface, err))
				rep.OK = false
				continue
			}
		}
		rep.Activated = append(rep.Activated, iface)
	}

	// 3. Process connect/reconnect requests for existing installed /etc/wireguard/romy-wg*.conf files
	// without deleting or re-importing configs.
	if connectAll {
		if existing, err := os.ReadDir(targetDir); err == nil {
			for _, e := range existing {
				if m := managedWGConfRe.FindStringSubmatch(e.Name()); len(m) == 2 {
					iface := m[1]
					if !toRemove[iface] && stagedConfs[iface] == "" {
						toConnect[iface] = true
					}
				}
			}
		}
		_ = os.Remove(filepath.Join(stagingDir, "connect-all.req"))
	}
	connectList := make([]string, 0, len(toConnect))
	for iface := range toConnect {
		_ = os.Remove(filepath.Join(stagingDir, "connect-"+iface+".req"))
		if !toRemove[iface] && stagedConfs[iface] == "" {
			connectList = append(connectList, iface)
		}
	}
	sort.Strings(connectList)
	for _, iface := range connectList {
		targetPath := filepath.Join(targetDir, iface+".conf")
		raw, err := os.ReadFile(targetPath)
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("connect %s: missing %s (%v)", iface, targetPath, err))
			rep.OK = false
			continue
		}
		if err := webacquire.ValidateSplitTunnelConfig(string(raw)); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("connect %s: %v", iface, err))
			rep.OK = false
			continue
		}
		if !opts.SkipWGQuick {
			// Core's ExecStartPre uses ConnectAll on every service start. Leave
			// already-active pool interfaces untouched so restarting Romy never
			// interrupts a healthy tunnel.
			if opts.ConnectAll && wireGuardInterfaceUp(ctx, iface) {
				rep.Skipped = append(rep.Skipped, iface+" (already up)")
				continue
			}
			teardownManagedInterface(ctx, iface)
			if err := runWGQuick(ctx, "up", iface); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("wg-quick up %s: %v", iface, err))
				rep.OK = false
				continue
			}
		}
		rep.Activated = append(rep.Activated, iface)
	}
	rep.CompletedAt = time.Now().UTC()
	switch {
	case len(rep.Errors) > 0:
		rep.Message = fmt.Sprintf("WireGuard sync finished with %d error(s) (%d activated, %d removed).", len(rep.Errors), len(rep.Activated), len(rep.Removed))
	case len(rep.Activated) > 0 && len(rep.Removed) > 0:
		rep.Message = fmt.Sprintf("Activated %d split-tunnel route(s) (%s) and removed %d old route(s).", len(rep.Activated), strings.Join(rep.Activated, ", "), len(rep.Removed))
	case len(rep.Activated) > 0:
		rep.Message = fmt.Sprintf("Activated %d split-tunnel route(s): %s (workstation default route untouched).", len(rep.Activated), strings.Join(rep.Activated, ", "))
	case len(rep.Removed) > 0:
		rep.Message = fmt.Sprintf("Tore down and removed %d split-tunnel route(s): %s.", len(rep.Removed), strings.Join(rep.Removed, ", "))
	case connectAll && len(connectList) == 0 && len(stagedConfs) == 0:
		rep.Message = "No installed /etc/wireguard/romy-wg*.conf files found to connect."
	default:
		rep.Message = "WireGuard staging processed with no changes."
	}

	writeSyncReceipt(statusFile, rep)
	return rep
}

func wireGuardInterfaceUp(ctx context.Context, iface string) bool {
	wgPath, err := exec.LookPath("wg")
	if err != nil {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return exec.CommandContext(cctx, wgPath, "show", iface).Run() == nil
}

func teardownManagedInterface(ctx context.Context, iface string) {
	_ = runWGQuick(ctx, "down", iface)
	ipPath, err := exec.LookPath("ip")
	if err != nil {
		return
	}
	// Safety net: if a stale interface link still exists (e.g. from a prior
	// interrupted teardown), remove the link and any residual rules for its
	// dedicated split-tunnel routing table (51820 + N).
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_ = exec.CommandContext(cctx, ipPath, "link", "del", "dev", iface).Run()
	cancel()

	var n int
	if _, scanErr := fmt.Sscanf(iface, "romy-wg%d", &n); scanErr == nil && n >= 0 && n < 900 {
		tableStr := fmt.Sprintf("%d", 51820+n)
		for _, fam := range []string{"-4", "-6"} {
			for i := 0; i < 4; i++ {
				rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
				err := exec.CommandContext(rctx, ipPath, fam, "rule", "del", "lookup", tableStr).Run()
				rcancel()
				if err != nil {
					break
				}
			}
		}
	}
}

func runWGQuick(ctx context.Context, action, iface string) error {
	wgq, err := exec.LookPath("wg-quick")
	if err != nil {
		return errors.New("wg-quick not found (install net-vpn/wireguard-tools)")
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, wgq, action, iface).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

func writeSyncReceipt(path string, rep WireGuardSyncReport) {
	if strings.TrimSpace(path) == "" {
		return
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}
