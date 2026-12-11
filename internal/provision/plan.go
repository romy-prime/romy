package provision

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"romy/internal/config"
)

const (
	TopologySingleSSD         = "single_ssd"
	TopologySSDFastSSD        = "ssd_plus_fast_ssd"
	TopologySSDHDD            = "ssd_plus_hdd"
	TopologySSDFastSSDAndHDD  = "ssd_plus_fast_ssd_and_hdd"
	DefaultServiceUser        = "romycore"
	DefaultServiceGroup       = "romycore"
	DefaultListenAddr         = "127.0.0.1:8092"
	DefaultWorkingMemoryMount = "/run/romycore/working-memory"
)

// PartitionMountPlan specifies one dedicated partition (never a whole disk)
// for either the fast SSD tier or the deep HDD retention tier.
type PartitionMountPlan struct {
	PartitionDevice    string `json:"partition_device"`
	MountPoint         string `json:"mount_point"`
	Filesystem         string `json:"filesystem,omitempty"`      // ext4, btrfs, xfs (used only when FormatApproved=true)
	FormatApproved     bool   `json:"format_approved,omitempty"` // explicit opt-in; never formats by default
	CreateSystemdMount bool   `json:"create_systemd_mount"`
}

// MemoryTierPlan configures the volatile RAM working-memory tier.
type MemoryTierPlan struct {
	Enabled    bool   `json:"enabled"`
	Backend    string `json:"backend"`     // tmpfs (default) or zram
	MountPoint string `json:"mount_point"` // e.g. /run/romycore/working-memory
	MaxSizeMB  int    `json:"max_size_mb"`
}

// ProvisionPlan is the complete, auditable installation plan passed from
// Romy Manager (or CLI) to romy-provision validate / apply.
type ProvisionPlan struct {
	Scope               string              `json:"scope"` // system (default) or user
	Topology            string              `json:"topology"`
	PrimaryRoot         string              `json:"primary_root"`
	FastSSD             *PartitionMountPlan `json:"fast_ssd,omitempty"`
	DeepHDD             *PartitionMountPlan `json:"deep_hdd,omitempty"`
	MemoryTier          MemoryTierPlan      `json:"memory_tier"`
	ListenAddr          string              `json:"listen_addr,omitempty"`
	CleanupLegacyDropIn bool                `json:"cleanup_legacy_dropin,omitempty"`
	ResetLegacyState    bool                `json:"reset_legacy_state,omitempty"`
}

// InspectReport summarizes current host installation status and available
// storage partitions for the offline-capable first-run installer wizard.
type InspectReport struct {
	Installed               bool          `json:"installed"`
	UserExists              bool          `json:"user_exists"`
	GroupExists             bool          `json:"group_exists"`
	ConfBaseExists          bool          `json:"conf_base_exists"`
	ConfSnippets            []string      `json:"conf_snippets"`
	ServiceInstalled        bool          `json:"service_installed"`
	ServiceActive           bool          `json:"service_active"`
	CoreReachable           bool          `json:"core_reachable"`
	CoreHealthy             bool          `json:"core_healthy"`
	LegacyDropInPresent     bool          `json:"legacy_dropin_present"`
	LegacyConfigPresent     bool          `json:"legacy_config_present"`
	HostRAMMB               int           `json:"host_ram_mb"`
	RecommendedMemoryTierMB int           `json:"recommended_memory_tier_mb"`
	DefaultSystemRoot       string        `json:"default_system_root"`
	DefaultUserRoot         string        `json:"default_user_root"`
	Devices                 []BlockDevice `json:"devices"`
	Notes                   []string      `json:"notes,omitempty"`
}

// ValidationReport is the read-only dry-run output showing every file, mount
// unit, and action that apply will perform, or any safety errors blocking it.
type ValidationReport struct {
	Valid               bool              `json:"valid"`
	Errors              []string          `json:"errors,omitempty"`
	Warnings            []string          `json:"warnings,omitempty"`
	Actions             []string          `json:"actions,omitempty"`
	GeneratedBaseConf   string            `json:"generated_base_conf,omitempty"`
	GeneratedSnippets   map[string]string `json:"generated_snippets,omitempty"`
	GeneratedMountUnits map[string]string `json:"generated_mount_units,omitempty"`
}

type StepResult struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // ok, skipped, failed
	Message string `json:"message"`
}

type VerifyResult struct {
	Check   string `json:"check"`
	Passed  bool   `json:"passed"`
	Message string `json:"message"`
}

type ApplyReport struct {
	Success       bool           `json:"success"`
	Verified      bool           `json:"verified"`
	Steps         []StepResult   `json:"steps"`
	Verifications []VerifyResult `json:"verifications"`
	Error         string         `json:"error,omitempty"`
}

// RecommendedMemoryTierMB computes a hardware-aware volatile RAM working-memory
// ceiling (targeting ~10% of host RAM, capped at 4096 MiB, rounded to 512 MiB).
func RecommendedMemoryTierMB(hostRAMMB int) int {
	if hostRAMMB < 2048 {
		return 0
	}
	target := hostRAMMB / 10
	if target > 4096 {
		target = 4096
	}
	if target < 512 {
		target = 512
	}
	// Round to nearest 512 MiB step.
	rounded := ((target + 256) / 512) * 512
	if rounded < 512 {
		rounded = 512
	}
	if rounded > 4096 {
		rounded = 4096
	}
	return rounded
}

// NormalizePlan fills safe defaults on a ProvisionPlan without mutating disk.
func NormalizePlan(p ProvisionPlan) ProvisionPlan {
	if strings.TrimSpace(p.Scope) == "" {
		p.Scope = "system"
	}
	p.Scope = strings.ToLower(strings.TrimSpace(p.Scope))
	if strings.TrimSpace(p.Topology) == "" {
		p.Topology = TopologySingleSSD
	}
	p.Topology = strings.ToLower(strings.TrimSpace(p.Topology))
	if strings.TrimSpace(p.PrimaryRoot) == "" {
		if p.Scope == "user" {
			p.PrimaryRoot = filepath.Join("~", ".local", "share", "romycore")
		} else {
			p.PrimaryRoot = config.DefaultSystemRoot
		}
	}
	if strings.TrimSpace(p.ListenAddr) == "" {
		p.ListenAddr = DefaultListenAddr
	}
	if strings.TrimSpace(p.MemoryTier.Backend) == "" {
		p.MemoryTier.Backend = "tmpfs"
	}
	p.MemoryTier.Backend = strings.ToLower(strings.TrimSpace(p.MemoryTier.Backend))
	if strings.TrimSpace(p.MemoryTier.MountPoint) == "" {
		p.MemoryTier.MountPoint = DefaultWorkingMemoryMount
	}
	return p
}

// ValidatePlan validates all safety constraints (including strict partition-only
// enforcement) and previews all generated Linux .conf files and systemd mount units.
func ValidatePlan(raw ProvisionPlan, inventory []BlockDevice, hostRAMMB int) ValidationReport {
	plan := NormalizePlan(raw)
	rep := ValidationReport{
		GeneratedSnippets:   map[string]string{},
		GeneratedMountUnits: map[string]string{},
	}

	if plan.Scope != "system" && plan.Scope != "user" {
		rep.Errors = append(rep.Errors, fmt.Sprintf("scope must be 'system' or 'user', got %q", plan.Scope))
	}

	switch plan.Topology {
	case TopologySingleSSD, TopologySSDFastSSD, TopologySSDHDD, TopologySSDFastSSDAndHDD:
	default:
		rep.Errors = append(rep.Errors, fmt.Sprintf("unsupported storage topology %q", plan.Topology))
	}

	primaryRoot, err := validateRootPath(plan.PrimaryRoot, "primary storage root")
	if err != nil {
		rep.Errors = append(rep.Errors, err.Error())
	} else {
		plan.PrimaryRoot = primaryRoot
	}

	var fastDev, deepDev *BlockDevice
	needsFast := plan.Topology == TopologySSDFastSSD || plan.Topology == TopologySSDFastSSDAndHDD
	needsDeep := plan.Topology == TopologySSDHDD || plan.Topology == TopologySSDFastSSDAndHDD

	if needsFast {
		if plan.FastSSD == nil {
			rep.Errors = append(rep.Errors, "dedicated fast SSD topology requires a fast_ssd partition selection")
		} else {
			dev, vErr := validatePartitionPlan("fast SSD", plan.FastSSD, inventory, &rep.Warnings)
			if vErr != nil {
				rep.Errors = append(rep.Errors, vErr.Error())
			} else {
				fastDev = &dev
			}
		}
	}
	if needsDeep {
		if plan.DeepHDD == nil {
			rep.Errors = append(rep.Errors, "deep HDD topology requires a deep_hdd partition selection")
		} else {
			dev, vErr := validatePartitionPlan("deep HDD", plan.DeepHDD, inventory, &rep.Warnings)
			if vErr != nil {
				rep.Errors = append(rep.Errors, vErr.Error())
			} else {
				deepDev = &dev
			}
		}
	}

	if fastDev != nil && deepDev != nil {
		if filepath.Clean(fastDev.Path) == filepath.Clean(deepDev.Path) {
			rep.Errors = append(rep.Errors, fmt.Sprintf("fast SSD and deep HDD cannot use the same partition (%s)", fastDev.Path))
		}
		if filepath.Clean(plan.FastSSD.MountPoint) == filepath.Clean(plan.DeepHDD.MountPoint) {
			rep.Errors = append(rep.Errors, fmt.Sprintf("fast SSD and deep HDD cannot share the same mount point (%s)", plan.FastSSD.MountPoint))
		}
	}

	if plan.MemoryTier.Enabled {
		if plan.MemoryTier.Backend != "tmpfs" && plan.MemoryTier.Backend != "zram" {
			rep.Errors = append(rep.Errors, fmt.Sprintf("memory_tier.backend must be 'tmpfs' or 'zram', got %q", plan.MemoryTier.Backend))
		}
		if plan.MemoryTier.MaxSizeMB < 256 {
			rep.Errors = append(rep.Errors, "memory_tier.max_size_mb must be at least 256 MiB when enabled")
		}
		if hostRAMMB > 0 && plan.MemoryTier.MaxSizeMB > hostRAMMB/2 {
			rep.Errors = append(rep.Errors, fmt.Sprintf("memory_tier.max_size_mb (%d MiB) exceeds 50%% of detected host RAM (%d MiB)", plan.MemoryTier.MaxSizeMB, hostRAMMB))
		}
		if _, err := validateRootPath(plan.MemoryTier.MountPoint, "working-memory mount point"); err != nil {
			rep.Errors = append(rep.Errors, err.Error())
		}
	}

	if len(rep.Errors) > 0 {
		rep.Valid = false
		return rep
	}

	// Build actions and rendered config/mount previews.
	if plan.Scope == "system" {
		rep.Actions = append(rep.Actions, "Ensure dedicated system user & group romycore:romycore (plus render/video GPU groups)")
	}
	if fastDev != nil {
		if fastDev.MountPoint == filepath.Clean(plan.FastSSD.MountPoint) {
			rep.Actions = append(rep.Actions, fmt.Sprintf("Use existing mounted fast SSD partition %s at %s (%s)", fastDev.Path, fastDev.MountPoint, fastDev.FSType))
		} else {
			if fastDev.FSType == "" && plan.FastSSD.FormatApproved {
				rep.Actions = append(rep.Actions, fmt.Sprintf("Format partition %s as %s (explicitly approved)", fastDev.Path, plan.FastSSD.Filesystem))
			}
			rep.Actions = append(rep.Actions, fmt.Sprintf("Mount partition %s at %s via systemd mount unit", fastDev.Path, plan.FastSSD.MountPoint))
			unitName := SystemdMountUnitName(plan.FastSSD.MountPoint)
			rep.GeneratedMountUnits[unitName] = RenderPartitionMountUnit(plan.FastSSD.MountPoint, *fastDev, plan.FastSSD.Filesystem)
		}
	}
	if deepDev != nil {
		if deepDev.MountPoint == filepath.Clean(plan.DeepHDD.MountPoint) {
			rep.Actions = append(rep.Actions, fmt.Sprintf("Use existing mounted deep HDD partition %s at %s (%s)", deepDev.Path, deepDev.MountPoint, deepDev.FSType))
		} else {
			if deepDev.FSType == "" && plan.DeepHDD.FormatApproved {
				rep.Actions = append(rep.Actions, fmt.Sprintf("Format partition %s as %s (explicitly approved)", deepDev.Path, plan.DeepHDD.Filesystem))
			}
			rep.Actions = append(rep.Actions, fmt.Sprintf("Mount partition %s at %s via systemd mount unit", deepDev.Path, plan.DeepHDD.MountPoint))
			unitName := SystemdMountUnitName(plan.DeepHDD.MountPoint)
			rep.GeneratedMountUnits[unitName] = RenderPartitionMountUnit(plan.DeepHDD.MountPoint, *deepDev, plan.DeepHDD.Filesystem)
		}
	}

	effectiveFastRoot := plan.PrimaryRoot
	if plan.FastSSD != nil && strings.TrimSpace(plan.FastSSD.MountPoint) != "" {
		effectiveFastRoot = filepath.Clean(plan.FastSSD.MountPoint)
	}
	rep.Actions = append(rep.Actions, fmt.Sprintf("Create Romy directory hierarchy under %s (models, contexts, comfyui, runtimes, workspace, knowledge) owned by romycore:romycore", effectiveFastRoot))
	if plan.DeepHDD != nil && strings.TrimSpace(plan.DeepHDD.MountPoint) != "" {
		rep.Actions = append(rep.Actions, fmt.Sprintf("Create deep retention archive directory under %s owned by romycore:romycore", filepath.Clean(plan.DeepHDD.MountPoint)))
	}

	if plan.MemoryTier.Enabled {
		unitName := SystemdMountUnitName(plan.MemoryTier.MountPoint)
		rep.GeneratedMountUnits[unitName] = RenderTmpfsMountUnit(plan.MemoryTier.MountPoint, plan.MemoryTier.MaxSizeMB, DefaultServiceUser, DefaultServiceGroup)
		rep.Actions = append(rep.Actions, fmt.Sprintf("Configure volatile %d MiB %s working-memory tier at %s (unit %s)", plan.MemoryTier.MaxSizeMB, plan.MemoryTier.Backend, plan.MemoryTier.MountPoint, unitName))
	}

	rep.GeneratedBaseConf = RenderBaseConf(plan)
	rep.GeneratedSnippets = RenderSnippets(plan)
	if _, err := config.ParseConf(strings.NewReader(rep.GeneratedBaseConf), config.DefaultSystemConfFile); err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("internal error: generated base conf failed validation: %v", err))
		rep.Valid = false
		return rep
	}
	for name, content := range rep.GeneratedSnippets {
		if _, err := config.ParseConf(strings.NewReader(content), name); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("internal error: generated snippet %s failed validation: %v", name, err))
			rep.Valid = false
			return rep
		}
	}

	rep.Actions = append(rep.Actions,
		"Write universal baseline /etc/romycore.conf and modular /etc/romycore.d/{10-storage,20-memory,30-service}.conf",
		"Install/verify portable romy.service, reload systemd, start romy.service, and verify live Core API health",
	)
	if plan.CleanupLegacyDropIn {
		rep.Actions = append(rep.Actions, "Remove obsolete per-machine drop-in /etc/systemd/system/romy.service.d/storage.conf")
	}
	if plan.ResetLegacyState {
		rep.Actions = append(rep.Actions, "Archive existing /etc/romycore/config.json and old runtime state to /etc/romycore/backups/ for a clean start")
	}

	rep.Valid = true
	return rep
}

func validatePartitionPlan(role string, p *PartitionMountPlan, inventory []BlockDevice, warnings *[]string) (BlockDevice, error) {
	dev, err := ValidatePartitionSelection(p.PartitionDevice, inventory)
	if err != nil {
		return BlockDevice{}, fmt.Errorf("%s: %w", role, err)
	}
	if strings.TrimSpace(p.MountPoint) == "" {
		if dev.MountPoint != "" {
			p.MountPoint = dev.MountPoint
		} else {
			return BlockDevice{}, fmt.Errorf("%s: mount_point is required for partition %s", role, dev.Path)
		}
	}
	mp, err := validateRootPath(p.MountPoint, role+" mount point")
	if err != nil {
		return BlockDevice{}, err
	}
	p.MountPoint = mp

	if dev.MountPoint != "" && filepath.Clean(dev.MountPoint) != mp {
		return BlockDevice{}, fmt.Errorf("%s: partition %s is already mounted at %s (requested %s); use its existing mount point or unmount it first", role, dev.Path, dev.MountPoint, mp)
	}
	if dev.FSType == "" {
		if !p.FormatApproved {
			return BlockDevice{}, fmt.Errorf("%s: partition %s has no filesystem; explicit format approval is required before preparing it", role, dev.Path)
		}
		fs := strings.ToLower(strings.TrimSpace(p.Filesystem))
		if fs == "" {
			fs = "ext4"
			p.Filesystem = fs
		}
		switch fs {
		case "ext4", "btrfs", "xfs":
		default:
			return BlockDevice{}, fmt.Errorf("%s: unsupported filesystem %q (allowed: ext4, btrfs, xfs)", role, fs)
		}
	} else if p.FormatApproved {
		*warnings = append(*warnings, fmt.Sprintf("%s partition %s already has a %s filesystem; existing filesystem will be preserved without reformatting.", role, dev.Path, dev.FSType))
	}

	if role == "fast SSD" && dev.MediaClass == "hdd" {
		*warnings = append(*warnings, fmt.Sprintf("Selected fast-storage partition %s appears to be a rotational HDD rather than an SSD.", dev.Path))
	}
	return dev, nil
}

func validateRootPath(raw, label string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%s is required", label)
	}
	abs, err := config.ExpandUserPath(trimmed)
	if err != nil {
		return "", fmt.Errorf("%s: %w", label, err)
	}
	clean := filepath.Clean(abs)
	forbidden := map[string]bool{
		"/": true, "/bin": true, "/boot": true, "/dev": true, "/etc": true,
		"/lib": true, "/lib64": true, "/proc": true, "/root": true,
		"/sbin": true, "/sys": true, "/usr": true,
	}
	if forbidden[clean] {
		return "", fmt.Errorf("%s cannot be system path %q", label, clean)
	}
	for _, prefix := range []string{"/usr/", "/etc/", "/boot/", "/proc/", "/sys/", "/dev/"} {
		if strings.HasPrefix(clean, prefix) {
			return "", fmt.Errorf("%s cannot be inside protected OS path %q", label, clean)
		}
	}
	return clean, nil
}

// SystemdMountUnitName converts an absolute mount point into the exact systemd
// .mount unit filename required by systemd (matching systemd-escape --path).
func SystemdMountUnitName(mountPoint string) string {
	clean := filepath.Clean(strings.TrimSpace(mountPoint))
	trimmed := strings.TrimPrefix(clean, "/")
	if trimmed == "" {
		return "-.mount"
	}
	var b strings.Builder
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		switch {
		case ch == '/':
			b.WriteByte('-')
		case ch == '-':
			b.WriteString(`\x2d`)
		case (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '.':
			b.WriteByte(ch)
		default:
			fmt.Fprintf(&b, `\x%02x`, ch)
		}
	}
	b.WriteString(".mount")
	return b.String()
}

// RenderBaseConf generates the universal /etc/romycore.conf default baseline.
func RenderBaseConf(plan ProvisionPlan) string {
	plan = NormalizePlan(plan)
	return config.RenderConfFile(
		"Romy Core universal default configuration (/etc/romycore.conf)\n"+
			"Managed by Romy Manager. Extend or override via modular snippets in /etc/romycore.d/*.conf.\n"+
			"Precedence: /etc/romycore.conf is loaded first, then /etc/romycore.d/*.conf in strict lexical order.",
		[]config.ConfSection{
			{
				Name:    "core",
				Comment: "Core service defaults",
				Entries: []config.ConfEntry{
					{Key: "listen_addr", Value: DefaultListenAddr},
					{Key: "runtime_mode", Value: "system"},
					{Key: "state_dir", Value: config.DefaultSystemRoot},
					{Key: "data_dir", Value: config.DefaultSystemRoot},
				},
			},
			{
				Name:    "storage",
				Comment: "Default single-SSD storage layout (overridden by /etc/romycore.d/10-storage.conf when customized)",
				Entries: []config.ConfEntry{
					{Key: "root", Value: config.DefaultSystemRoot},
					{Key: "staging_cleanup_policy", Value: "manual"},
					{Key: "asset_archive_enabled", Value: "false"},
					{Key: "stage_archive_on_demand", Value: "false"},
				},
			},
			{
				Name:    "memory_tier",
				Comment: "Volatile RAM working-memory tier (deliberately volatile; persistent data remains on SSD)",
				Entries: []config.ConfEntry{
					{Key: "enabled", Value: "false"},
					{Key: "backend", Value: "tmpfs"},
					{Key: "mount_point", Value: DefaultWorkingMemoryMount},
					{Key: "max_size_mb", Value: "4096"},
					{Key: "volatile", Value: "true"},
				},
			},
		},
	)
}

// RenderSnippets generates the modular /etc/romycore.d/*.conf override files.
func RenderSnippets(plan ProvisionPlan) map[string]string {
	plan = NormalizePlan(plan)
	snippets := map[string]string{}

	storageEntries := []config.ConfEntry{
		{Key: "topology", Value: plan.Topology},
		{Key: "root", Value: plan.PrimaryRoot},
	}
	if plan.FastSSD != nil && strings.TrimSpace(plan.FastSSD.MountPoint) != "" {
		storageEntries = append(storageEntries,
			config.ConfEntry{Key: "fast_root", Value: filepath.Clean(plan.FastSSD.MountPoint)},
			config.ConfEntry{Key: "fast_partition", Value: filepath.Clean(plan.FastSSD.PartitionDevice)},
		)
	}
	if plan.DeepHDD != nil && strings.TrimSpace(plan.DeepHDD.MountPoint) != "" {
		archiveDir := filepath.Join(filepath.Clean(plan.DeepHDD.MountPoint), "romy-archive")
		storageEntries = append(storageEntries,
			config.ConfEntry{Key: "asset_archive", Value: archiveDir},
			config.ConfEntry{Key: "asset_archive_enabled", Value: "true"},
			config.ConfEntry{Key: "deep_partition", Value: filepath.Clean(plan.DeepHDD.PartitionDevice)},
		)
	} else {
		storageEntries = append(storageEntries,
			config.ConfEntry{Key: "asset_archive_enabled", Value: "false"},
		)
	}
	snippets["10-storage.conf"] = config.RenderConfFile(
		"Modular storage topology configuration generated by Romy Manager.",
		[]config.ConfSection{
			{Name: "storage", Entries: storageEntries},
		},
	)

	snippets["20-memory.conf"] = config.RenderConfFile(
		"Volatile RAM working-memory tier configuration generated by Romy Manager.\n"+
			"This tier accelerates active context retrieval without continuous SSD write amplification.",
		[]config.ConfSection{
			{
				Name: "memory_tier",
				Entries: []config.ConfEntry{
					{Key: "enabled", Value: strconv.FormatBool(plan.MemoryTier.Enabled)},
					{Key: "backend", Value: plan.MemoryTier.Backend},
					{Key: "mount_point", Value: plan.MemoryTier.MountPoint},
					{Key: "max_size_mb", Value: strconv.Itoa(plan.MemoryTier.MaxSizeMB)},
					{Key: "volatile", Value: "true"},
				},
			},
		},
	)

	runtimeMode := "system"
	if plan.Scope == "user" {
		runtimeMode = "single-user"
	}
	snippets["30-service.conf"] = config.RenderConfFile(
		"Core service runtime configuration generated by Romy Manager.",
		[]config.ConfSection{
			{
				Name: "core",
				Entries: []config.ConfEntry{
					{Key: "listen_addr", Value: plan.ListenAddr},
					{Key: "runtime_mode", Value: runtimeMode},
				},
			},
		},
	)

	return snippets
}

// RenderPartitionMountUnit creates a persistent systemd .mount unit keyed by
// partition UUID (falling back to device path only before format assigns UUID).
func RenderPartitionMountUnit(mountPoint string, dev BlockDevice, fsOverride string) string {
	what := dev.Path
	if strings.TrimSpace(dev.UUID) != "" {
		what = "UUID=" + strings.TrimSpace(dev.UUID)
	}
	fsType := strings.TrimSpace(dev.FSType)
	if fsType == "" {
		fsType = strings.TrimSpace(fsOverride)
	}
	if fsType == "" {
		fsType = "auto"
	}
	return fmt.Sprintf(`[Unit]
Description=Romy Dedicated Storage Mount (%s)
Before=romy.service

[Mount]
What=%s
Where=%s
Type=%s
Options=defaults,noatime

[Install]
WantedBy=local-fs.target
`, dev.Path, what, filepath.Clean(mountPoint), fsType)
}

// RenderTmpfsMountUnit creates a bounded, volatile RAM tmpfs mount unit for
// Romy's working-memory tier.
func RenderTmpfsMountUnit(mountPoint string, maxSizeMB int, userName, groupName string) string {
	if maxSizeMB < 256 {
		maxSizeMB = 256
	}
	return fmt.Sprintf(`[Unit]
Description=Romy Volatile RAM Working-Memory Tier (%d MiB tmpfs)
Before=romy.service

[Mount]
What=tmpfs
Where=%s
Type=tmpfs
Options=mode=0750,uid=%s,gid=%s,size=%dM,nosuid,nodev,noexec

[Install]
WantedBy=local-fs.target
`, maxSizeMB, filepath.Clean(mountPoint), userName, groupName, maxSizeMB)
}

var _ = errors.New
