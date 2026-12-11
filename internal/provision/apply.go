package provision

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"romy/internal/config"
)

const (
	systemdSystemDir  = "/etc/systemd/system"
	packagedUnitPath  = "/usr/lib/systemd/system/romy.service"
	legacyDropInPath  = "/etc/systemd/system/romy.service.d/storage.conf"
	defaultHealthAddr = "127.0.0.1:8092"
)

// Inspect performs a strictly read-only host audit usable by an unprivileged
// desktop user when launching Romy Manager offline.
func Inspect(ctx context.Context) InspectReport {
	ramMB := detectHostRAMMB()
	homeDir, _ := os.UserHomeDir()
	defaultUserRoot := filepath.Join("~", ".local", "share", "romycore")
	if homeDir != "" {
		defaultUserRoot = filepath.Join(homeDir, ".local", "share", "romycore")
	}

	rep := InspectReport{
		ConfSnippets:            []string{},
		HostRAMMB:               ramMB,
		RecommendedMemoryTierMB: RecommendedMemoryTierMB(ramMB),
		DefaultSystemRoot:       config.DefaultSystemRoot,
		DefaultUserRoot:         defaultUserRoot,
		Devices:                 []BlockDevice{},
	}

	if _, err := user.Lookup(DefaultServiceUser); err == nil {
		rep.UserExists = true
	}
	if _, err := user.LookupGroup(DefaultServiceGroup); err == nil {
		rep.GroupExists = true
	}
	if _, err := os.Stat(config.DefaultSystemConfFile); err == nil {
		rep.ConfBaseExists = true
	}
	if entries, err := os.ReadDir(config.DefaultSystemConfDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".conf") {
				rep.ConfSnippets = append(rep.ConfSnippets, e.Name())
			}
		}
		sort.Strings(rep.ConfSnippets)
	}
	if _, err := os.Stat(packagedUnitPath); err == nil {
		rep.ServiceInstalled = true
	} else if _, err := os.Stat(filepath.Join(systemdSystemDir, "romy.service")); err == nil {
		rep.ServiceInstalled = true
	}
	if _, err := os.Stat(legacyDropInPath); err == nil {
		rep.LegacyDropInPresent = true
		rep.Notes = append(rep.Notes, "Legacy per-machine systemd drop-in detected at "+legacyDropInPath+" (installer can remove it cleanly).")
	}
	if _, err := os.Stat("/etc/romycore/config.json"); err == nil {
		rep.LegacyConfigPresent = true
	}

	if out, err := exec.CommandContext(ctx, "systemctl", "is-active", "romy.service").Output(); err == nil {
		if strings.TrimSpace(string(out)) == "active" {
			rep.ServiceActive = true
		}
	}

	listenAddr := defaultHealthAddr
	if h, err := config.LoadConfHierarchy(config.DefaultSystemConfFile, config.DefaultSystemConfDir); err == nil {
		if v, ok := h.Get("core", "listen_addr"); ok && strings.TrimSpace(v) != "" {
			listenAddr = strings.TrimSpace(v)
		}
	}
	if checkCoreHealth(ctx, listenAddr) == nil {
		rep.CoreReachable = true
		rep.CoreHealthy = true
	}

	devs, err := DiscoverBlockDevices(ctx)
	if err != nil {
		rep.Notes = append(rep.Notes, "Block device scan note: "+err.Error())
	} else {
		rep.Devices = devs
	}

	rep.Installed = rep.UserExists && rep.GroupExists && rep.ConfBaseExists && rep.ServiceInstalled && rep.CoreHealthy
	return rep
}

// Apply executes an explicitly approved ProvisionPlan and verifies the full
// Romy environment before declaring Verified=true.
func Apply(ctx context.Context, rawPlan ProvisionPlan, approved bool) ApplyReport {
	rep := ApplyReport{
		Steps:         []StepResult{},
		Verifications: []VerifyResult{},
	}
	fail := func(stepName, msg string) ApplyReport {
		rep.Steps = append(rep.Steps, StepResult{Name: stepName, Status: "failed", Message: msg})
		rep.Error = msg
		return rep
	}

	if !approved {
		return fail("authorization", "explicit --approved authorization is required before provisioning")
	}

	plan := NormalizePlan(rawPlan)
	if plan.Scope == "system" && os.Geteuid() != 0 {
		return fail("privileges", "system provisioning requires root privileges (run via pkexec or sudo)")
	}

	// Re-discover and re-validate every safety constraint right before touching disk.
	devices, devErr := DiscoverBlockDevices(ctx)
	if devErr != nil && (plan.FastSSD != nil || plan.DeepHDD != nil) {
		return fail("validate", fmt.Sprintf("cannot verify partition inventory: %v", devErr))
	}
	val := ValidatePlan(plan, devices, detectHostRAMMB())
	if !val.Valid {
		return fail("validate", strings.Join(val.Errors, "; "))
	}
	rep.Steps = append(rep.Steps, StepResult{Name: "validate", Status: "ok", Message: "Plan passed partition-only and configuration validation"})

	// 1. System identity (romycore:romycore + render/video) or current user for user scope.
	uid, gid, identityLabel, err := ensureSystemIdentity(ctx, plan.Scope)
	if err != nil {
		return fail("identity", err.Error())
	}
	rep.Steps = append(rep.Steps, StepResult{
		Name:    "identity",
		Status:  "ok",
		Message: fmt.Sprintf("Verified %s identity (uid=%d, gid=%d)", identityLabel, uid, gid),
	})

	// 2. Optional dedicated Fast SSD & Deep HDD partition mounts.
	if plan.FastSSD != nil {
		dev, _ := ValidatePartitionSelection(plan.FastSSD.PartitionDevice, devices)
		msg, mErr := prepareAndMountPartition(ctx, "fast SSD", plan.FastSSD, dev)
		if mErr != nil {
			return fail("fast_ssd_mount", mErr.Error())
		}
		rep.Steps = append(rep.Steps, StepResult{Name: "fast_ssd_mount", Status: "ok", Message: msg})
	}
	if plan.DeepHDD != nil {
		dev, _ := ValidatePartitionSelection(plan.DeepHDD.PartitionDevice, devices)
		msg, mErr := prepareAndMountPartition(ctx, "deep HDD", plan.DeepHDD, dev)
		if mErr != nil {
			return fail("deep_hdd_mount", mErr.Error())
		}
		rep.Steps = append(rep.Steps, StepResult{Name: "deep_hdd_mount", Status: "ok", Message: msg})
	}

	// 3. Create storage directories and set ownership when running as root.
	dirs, err := createStorageHierarchy(plan, uid, gid)
	if err != nil {
		return fail("directories", err.Error())
	}
	rep.Steps = append(rep.Steps, StepResult{
		Name:    "directories",
		Status:  "ok",
		Message: fmt.Sprintf("Prepared %d Romy storage directories for %s", len(dirs), identityLabel),
	})

	// 4. Configure volatile RAM working-memory tier (tmpfs, system scope).
	if plan.MemoryTier.Enabled && plan.Scope == "system" {
		msg, mErr := setupMemoryTier(ctx, plan.MemoryTier, uid, gid)
		if mErr != nil {
			return fail("memory_tier", mErr.Error())
		}
		rep.Steps = append(rep.Steps, StepResult{Name: "memory_tier", Status: "ok", Message: msg})
	} else if plan.MemoryTier.Enabled {
		rep.Steps = append(rep.Steps, StepResult{Name: "memory_tier", Status: "skipped", Message: "Volatile tmpfs mount requires system-wide install scope"})
	} else {
		rep.Steps = append(rep.Steps, StepResult{Name: "memory_tier", Status: "skipped", Message: "Volatile RAM working-memory tier disabled by plan"})
	}

	// 5. Optional archive of legacy runtime state for a clean, machine-agnostic start.
	if plan.ResetLegacyState && plan.Scope == "system" {
		backupDir, bErr := archiveLegacyState()
		if bErr != nil {
			return fail("reset_legacy_state", bErr.Error())
		}
		if backupDir != "" {
			rep.Steps = append(rep.Steps, StepResult{Name: "reset_legacy_state", Status: "ok", Message: "Archived previous runtime state to " + backupDir})
		} else {
			rep.Steps = append(rep.Steps, StepResult{Name: "reset_legacy_state", Status: "skipped", Message: "No legacy runtime state files needed archiving"})
		}
	}

	// 6. Write /etc/romycore.conf + /etc/romycore.d/*.conf (or XDG user paths) and validate merge.
	confBase, confDir, err := writeConfHierarchy(plan, uid, gid)
	if err != nil {
		return fail("configuration", err.Error())
	}
	if _, err := config.LoadConfHierarchy(confBase, confDir); err != nil {
		return fail("configuration", fmt.Sprintf("post-write validation failed: %v", err))
	}
	rep.Steps = append(rep.Steps, StepResult{
		Name:    "configuration",
		Status:  "ok",
		Message: fmt.Sprintf("Wrote and validated %s and %s/{10-storage,20-memory,30-service}.conf", confBase, confDir),
	})

	// 7. Optional cleanup of obsolete per-machine drop-in.
	if plan.CleanupLegacyDropIn && plan.Scope == "system" {
		if _, statErr := os.Stat(legacyDropInPath); statErr == nil {
			if rmErr := os.Remove(legacyDropInPath); rmErr != nil {
				return fail("cleanup_legacy_dropin", fmt.Sprintf("remove %s: %v", legacyDropInPath, rmErr))
			}
			rep.Steps = append(rep.Steps, StepResult{Name: "cleanup_legacy_dropin", Status: "ok", Message: "Removed obsolete " + legacyDropInPath})
		}
	}

	// 8. Install/enable/restart portable romy.service (system scope).
	if plan.Scope == "system" {
		if err := activateSystemdService(ctx); err != nil {
			return fail("service", err.Error())
		}
		rep.Steps = append(rep.Steps, StepResult{Name: "service", Status: "ok", Message: "Reloaded systemd and started romy.service"})
	} else {
		rep.Steps = append(rep.Steps, StepResult{Name: "service", Status: "skipped", Message: "User-scoped install does not manage system romy.service"})
	}

	// 9. End-to-end verification before declaring complete.
	allPassed := true
	addCheck := func(name string, ok bool, msg string) {
		rep.Verifications = append(rep.Verifications, VerifyResult{Check: name, Passed: ok, Message: msg})
		if !ok {
			allPassed = false
		}
	}

	if plan.Scope == "system" {
		_, uErr := user.Lookup(DefaultServiceUser)
		addCheck("system_identity", uErr == nil, checkMsg(uErr, "romycore:romycore user/group active"))
	} else {
		addCheck("user_identity", true, fmt.Sprintf("user-scoped install (%s)", identityLabel))
	}

	_, hErr := config.LoadConfHierarchy(confBase, confDir)
	addCheck("config_hierarchy", hErr == nil, checkMsg(hErr, fmt.Sprintf("%s + %s/*.conf valid", confBase, confDir)))

	dirErr := verifyDirectoriesExist(dirs)
	addCheck("storage_directories", dirErr == nil, checkMsg(dirErr, fmt.Sprintf("all %d storage directories present", len(dirs))))

	if plan.MemoryTier.Enabled && plan.Scope == "system" {
		_, mErr := os.Stat(plan.MemoryTier.MountPoint)
		addCheck("volatile_memory_tier", mErr == nil, checkMsg(mErr, fmt.Sprintf("volatile %s working memory active at %s", plan.MemoryTier.Backend, plan.MemoryTier.MountPoint)))
	}

	if plan.Scope == "system" {
		svcErr := waitForServiceAndHealth(ctx, plan.ListenAddr, 15*time.Second)
		addCheck("core_service_health", svcErr == nil, checkMsg(svcErr, fmt.Sprintf("romy.service active and Core API healthy at http://%s/api/v1/health", plan.ListenAddr)))
	}

	rep.Success = true
	rep.Verified = allPassed
	if !allPassed {
		rep.Error = "provisioning completed with one or more failed verification checks"
	}
	return rep
}

func checkMsg(err error, okMsg string) string {
	if err != nil {
		return err.Error()
	}
	return okMsg
}

func ensureSystemIdentity(ctx context.Context, scope string) (int, int, string, error) {
	if scope == "user" {
		name := "current user"
		if u, err := user.Current(); err == nil && u.Username != "" {
			name = u.Username
		}
		return os.Getuid(), os.Getgid(), name, nil
	}
	if _, err := user.LookupGroup(DefaultServiceGroup); err != nil {
		if out, runErr := exec.CommandContext(ctx, "groupadd", "--system", DefaultServiceGroup).CombinedOutput(); runErr != nil {
			return 0, 0, "", fmt.Errorf("create group %s: %v (%s)", DefaultServiceGroup, runErr, strings.TrimSpace(string(out)))
		}
	}
	if _, err := user.Lookup(DefaultServiceUser); err != nil {
		if out, runErr := exec.CommandContext(ctx, "useradd", "--system", "--gid", DefaultServiceGroup, "--home-dir", "/nonexistent", "--shell", "/sbin/nologin", "--comment", "Romy Core service account", DefaultServiceUser).CombinedOutput(); runErr != nil {
			return 0, 0, "", fmt.Errorf("create user %s: %v (%s)", DefaultServiceUser, runErr, strings.TrimSpace(string(out)))
		}
	}
	for _, gpuGroup := range []string{"render", "video"} {
		if _, err := user.LookupGroup(gpuGroup); err == nil {
			_ = exec.CommandContext(ctx, "usermod", "-aG", gpuGroup, DefaultServiceUser).Run()
		}
	}
	u, err := user.Lookup(DefaultServiceUser)
	if err != nil {
		return 0, 0, "", fmt.Errorf("lookup %s after creation: %w", DefaultServiceUser, err)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return uid, gid, DefaultServiceUser + ":" + DefaultServiceGroup, nil
}

func prepareAndMountPartition(ctx context.Context, role string, p *PartitionMountPlan, dev BlockDevice) (string, error) {
	// If already formatted and already mounted at the target mountpoint, preserve non-destructively!
	if dev.MountPoint != "" && filepath.Clean(dev.MountPoint) == filepath.Clean(p.MountPoint) {
		return fmt.Sprintf("Preserved existing mounted %s partition %s at %s (%s)", role, dev.Path, dev.MountPoint, dev.FSType), nil
	}

	if dev.FSType == "" {
		if !p.FormatApproved {
			return "", fmt.Errorf("%s partition %s is unformatted and format_approved is false", role, dev.Path)
		}
		mkfsBin := "mkfs." + p.Filesystem
		args := []string{dev.Path}
		if p.Filesystem == "ext4" {
			args = []string{"-F", dev.Path}
		} else if p.Filesystem == "xfs" || p.Filesystem == "btrfs" {
			args = []string{"-f", dev.Path}
		}
		if out, err := exec.CommandContext(ctx, mkfsBin, args...).CombinedOutput(); err != nil {
			return "", fmt.Errorf("format %s (%s): %v (%s)", dev.Path, mkfsBin, err, strings.TrimSpace(string(out)))
		}
		// Refresh UUID after mkfs.
		if refreshed, rErr := DiscoverBlockDevices(ctx); rErr == nil {
			if updated, uErr := ValidatePartitionSelection(dev.Path, refreshed); uErr == nil {
				dev = updated
			}
		}
	}

	if err := os.MkdirAll(p.MountPoint, 0o755); err != nil {
		return "", fmt.Errorf("create mount point %s: %w", p.MountPoint, err)
	}

	unitName := SystemdMountUnitName(p.MountPoint)
	unitPath := filepath.Join(systemdSystemDir, unitName)
	unitContent := RenderPartitionMountUnit(p.MountPoint, dev, p.Filesystem)
	if err := os.WriteFile(unitPath, []byte(unitContent), 0o644); err != nil {
		return "", fmt.Errorf("write mount unit %s: %w", unitPath, err)
	}
	if out, err := exec.CommandContext(ctx, "systemctl", "daemon-reload").CombinedOutput(); err != nil {
		return "", fmt.Errorf("systemctl daemon-reload: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.CommandContext(ctx, "systemctl", "enable", "--now", unitName).CombinedOutput(); err != nil {
		return "", fmt.Errorf("enable/start %s: %v (%s)", unitName, err, strings.TrimSpace(string(out)))
	}
	return fmt.Sprintf("Mounted %s partition %s at %s via %s", role, dev.Path, p.MountPoint, unitName), nil
}

func createStorageHierarchy(plan ProvisionPlan, uid, gid int) ([]string, error) {
	primary := filepath.Clean(plan.PrimaryRoot)
	fastRoot := primary
	if plan.FastSSD != nil && strings.TrimSpace(plan.FastSSD.MountPoint) != "" {
		fastRoot = filepath.Clean(plan.FastSSD.MountPoint)
	}

	dirs := []string{
		primary,
		fastRoot,
		filepath.Join(fastRoot, "models"),
		filepath.Join(fastRoot, "models", "providers", "ollama", "models"),
		filepath.Join(fastRoot, "models", "providers", "llama.cpp", "models"),
		filepath.Join(fastRoot, "models", "providers", "comfyui", "models"),
		filepath.Join(fastRoot, "contexts"),
		filepath.Join(fastRoot, "contexts", "warm"),
		filepath.Join(fastRoot, "contexts", "checkpoints"),
		filepath.Join(fastRoot, "comfyui"),
		filepath.Join(fastRoot, "runtimes"),
		filepath.Join(fastRoot, "workspace"),
		filepath.Join(fastRoot, "workspace", "fast"),
		filepath.Join(fastRoot, "workspace", "render-staging"),
		filepath.Join(fastRoot, "workspace", "projects"),
		filepath.Join(fastRoot, "workspace", "document-intake"),
		filepath.Join(fastRoot, "knowledge"),
	}
	if plan.DeepHDD != nil && strings.TrimSpace(plan.DeepHDD.MountPoint) != "" {
		deepMount := filepath.Clean(plan.DeepHDD.MountPoint)
		dirs = append(dirs,
			deepMount,
			filepath.Join(deepMount, "romy-archive"),
			filepath.Join(deepMount, "romy-archive", "contexts-deep"),
			filepath.Join(deepMount, "romy-archive", "assets"),
		)
	}

	seen := map[string]bool{}
	unique := make([]string, 0, len(dirs))
	for _, d := range dirs {
		clean := filepath.Clean(d)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		if err := os.MkdirAll(clean, 0o750); err != nil {
			return nil, fmt.Errorf("create directory %s: %w", clean, err)
		}
		if os.Geteuid() == 0 {
			if err := os.Chown(clean, uid, gid); err != nil {
				return nil, fmt.Errorf("chown %s to %d:%d: %w", clean, uid, gid, err)
			}
			_ = os.Chmod(clean, 0o750)
		}
		unique = append(unique, clean)
	}
	return unique, nil
}

func setupMemoryTier(ctx context.Context, mt MemoryTierPlan, uid, gid int) (string, error) {
	if err := os.MkdirAll(mt.MountPoint, 0o750); err != nil {
		return "", fmt.Errorf("create working-memory mount point %s: %w", mt.MountPoint, err)
	}
	_ = os.Chown(mt.MountPoint, uid, gid)

	unitName := SystemdMountUnitName(mt.MountPoint)
	unitPath := filepath.Join(systemdSystemDir, unitName)
	content := RenderTmpfsMountUnit(mt.MountPoint, mt.MaxSizeMB, DefaultServiceUser, DefaultServiceGroup)
	if err := os.WriteFile(unitPath, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write tmpfs mount unit %s: %w", unitPath, err)
	}
	if out, err := exec.CommandContext(ctx, "systemctl", "daemon-reload").CombinedOutput(); err != nil {
		return "", fmt.Errorf("systemctl daemon-reload: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.CommandContext(ctx, "systemctl", "enable", "--now", unitName).CombinedOutput(); err != nil {
		return "", fmt.Errorf("enable/start %s: %v (%s)", unitName, err, strings.TrimSpace(string(out)))
	}
	return fmt.Sprintf("Active volatile %d MiB tmpfs working-memory tier at %s (%s)", mt.MaxSizeMB, mt.MountPoint, unitName), nil
}

func archiveLegacyState() (string, error) {
	candidates := []string{
		"/etc/romycore/config.json",
		"/var/lib/romycore/ownership-ledger.json",
		"/var/lib/romycore/jobs.json",
	}
	var existing []string
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			existing = append(existing, p)
		}
	}
	if len(existing) == 0 {
		return "", nil
	}
	backupDir := filepath.Join("/etc/romycore/backups", time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		return "", fmt.Errorf("create backup directory %s: %w", backupDir, err)
	}
	for _, src := range existing {
		dst := filepath.Join(backupDir, filepath.Base(src))
		if err := os.Rename(src, dst); err != nil {
			// Cross-device fallback (copy + remove).
			b, rErr := os.ReadFile(src)
			if rErr != nil {
				return "", fmt.Errorf("backup read %s: %w", src, rErr)
			}
			if wErr := os.WriteFile(dst, b, 0o640); wErr != nil {
				return "", fmt.Errorf("backup write %s: %w", dst, wErr)
			}
			if rmErr := os.Remove(src); rmErr != nil {
				return "", fmt.Errorf("remove archived %s: %w", src, rmErr)
			}
		}
	}
	return backupDir, nil
}

func writeConfHierarchy(plan ProvisionPlan, uid, gid int) (string, string, error) {
	confFile := config.DefaultSystemConfFile
	confDir := config.DefaultSystemConfDir
	if plan.Scope == "user" {
		baseDir := config.DefaultConfigDir()
		confFile = filepath.Join(baseDir, "romycore.conf")
		confDir = filepath.Join(baseDir, "romycore.d")
	}

	if err := os.MkdirAll(confDir, 0o755); err != nil {
		return "", "", fmt.Errorf("create %s: %w", confDir, err)
	}
	if plan.Scope == "system" {
		if err := os.MkdirAll("/etc/romycore", 0o750); err != nil {
			return "", "", fmt.Errorf("create /etc/romycore: %w", err)
		}
		if os.Geteuid() == 0 {
			if err := os.Chown("/etc/romycore", uid, gid); err != nil {
				return "", "", fmt.Errorf("chown /etc/romycore: %w", err)
			}
		}
	}

	if err := writeFileAtomic(confFile, []byte(RenderBaseConf(plan)), 0o644); err != nil {
		return "", "", fmt.Errorf("write %s: %w", confFile, err)
	}
	snippets := RenderSnippets(plan)
	names := make([]string, 0, len(snippets))
	for k := range snippets {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		dst := filepath.Join(confDir, name)
		if err := writeFileAtomic(dst, []byte(snippets[name]), 0o644); err != nil {
			return "", "", fmt.Errorf("write %s: %w", dst, err)
		}
	}
	return confFile, confDir, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func activateSystemdService(ctx context.Context) error {
	if out, err := exec.CommandContext(ctx, "systemctl", "daemon-reload").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.CommandContext(ctx, "systemctl", "enable", "romy.service").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl enable romy.service: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.CommandContext(ctx, "systemctl", "restart", "romy.service").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl restart romy.service: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func verifyDirectoriesExist(dirs []string) error {
	for _, d := range dirs {
		info, err := os.Stat(d)
		if err != nil {
			return fmt.Errorf("directory %s missing: %w", d, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("path %s is not a directory", d)
		}
	}
	return nil
}

func waitForServiceAndHealth(ctx context.Context, listenAddr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		if err := checkCoreHealth(ctx, listenAddr); err == nil {
			return nil
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	if lastErr == nil {
		lastErr = errors.New("timed out waiting for Core health")
	}
	return lastErr
}

func checkCoreHealth(ctx context.Context, listenAddr string) error {
	if strings.TrimSpace(listenAddr) == "" {
		listenAddr = defaultHealthAddr
	}
	url := "http://" + listenAddr + "/api/v1/health"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func detectHostRAMMB() int {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "MemTotal:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, err := strconv.Atoi(fields[1])
				if err == nil {
					return kb / 1024
				}
			}
			break
		}
	}
	return 0
}
