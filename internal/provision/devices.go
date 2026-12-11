package provision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// BlockDevice describes one physical disk or partition discovered via lsblk.
// Whole physical disks are always marked Selectable=false with an explicit
// safety reason so the installer only ever accepts specific partitions.
type BlockDevice struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	Type         string `json:"type"` // disk, part, lvm, crypt, loop, rom
	SizeBytes    uint64 `json:"size_bytes"`
	FSType       string `json:"fstype,omitempty"`
	UUID         string `json:"uuid,omitempty"`
	MountPoint   string `json:"mount_point,omitempty"`
	Label        string `json:"label,omitempty"`
	Model        string `json:"model,omitempty"`
	MediaClass   string `json:"media_class"` // ssd, hdd, unknown
	ParentName   string `json:"parent_name,omitempty"`
	Removable    bool   `json:"removable"`
	Selectable   bool   `json:"selectable"`
	RejectReason string `json:"reject_reason,omitempty"`
}

type lsblkOutput struct {
	BlockDevices []lsblkNode `json:"blockdevices"`
}

type lsblkNode struct {
	Name       string      `json:"name"`
	Path       string      `json:"path"`
	Type       string      `json:"type"`
	Size       json.Number `json:"size"`
	FSType     *string     `json:"fstype"`
	UUID       *string     `json:"uuid"`
	MountPoint *string     `json:"mountpoint"`
	Label      *string     `json:"label"`
	Model      *string     `json:"model"`
	Rota       any         `json:"rota"`
	PKName     *string     `json:"pkname"`
	RM         any         `json:"rm"`
	Children   []lsblkNode `json:"children"`
}

// DiscoverBlockDevices inspects host block devices strictly read-only via lsblk.
func DiscoverBlockDevices(ctx context.Context) ([]BlockDevice, error) {
	cmd := exec.CommandContext(
		ctx,
		"lsblk", "-J", "-b",
		"-o", "NAME,PATH,TYPE,SIZE,FSTYPE,UUID,MOUNTPOINT,LABEL,MODEL,ROTA,PKNAME,RM",
	)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("lsblk discovery failed: %w", err)
	}
	return ParseLsblkJSON(out)
}

// ParseLsblkJSON flattens lsblk JSON output and enforces partition-only safety rules.
func ParseLsblkJSON(data []byte) ([]BlockDevice, error) {
	var parsed lsblkOutput
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("parse lsblk json: %w", err)
	}

	var result []BlockDevice
	var walk func(nodes []lsblkNode, parentModel string, parentMedia string)
	walk = func(nodes []lsblkNode, parentModel string, parentMedia string) {
		for _, n := range nodes {
			typ := strings.ToLower(strings.TrimSpace(n.Type))
			if typ == "loop" || typ == "rom" || typ == "zram" {
				continue
			}
			nameLower := strings.ToLower(strings.TrimSpace(n.Name))
			if strings.HasPrefix(nameLower, "nbd") || strings.HasPrefix(nameLower, "ram") || strings.HasPrefix(nameLower, "fd") {
				continue
			}

			path := strings.TrimSpace(n.Path)
			if path == "" && strings.TrimSpace(n.Name) != "" {
				path = "/dev/" + strings.TrimSpace(n.Name)
			}
			sizeBytes, _ := strconv.ParseUint(strings.TrimSpace(n.Size.String()), 10, 64)
			if sizeBytes == 0 && len(n.Children) == 0 {
				continue
			}
			fsType := derefTrim(n.FSType)
			uuid := derefTrim(n.UUID)
			mountPoint := derefTrim(n.MountPoint)
			label := derefTrim(n.Label)
			model := derefTrim(n.Model)
			if model == "" {
				model = parentModel
			}
			pkName := derefTrim(n.PKName)

			mediaClass := mediaClassFromRota(n.Rota)
			if mediaClass == "unknown" && parentMedia != "" {
				mediaClass = parentMedia
			}

			dev := BlockDevice{
				Name:       strings.TrimSpace(n.Name),
				Path:       path,
				Type:       typ,
				SizeBytes:  sizeBytes,
				FSType:     fsType,
				UUID:       uuid,
				MountPoint: mountPoint,
				Label:      label,
				Model:      model,
				MediaClass: mediaClass,
				ParentName: pkName,
				Removable:  anyToBool(n.RM),
			}
			dev.Selectable, dev.RejectReason = evaluateDeviceSafety(dev)
			result = append(result, dev)

			if len(n.Children) > 0 {
				walk(n.Children, model, mediaClass)
			}
		}
	}
	walk(parsed.BlockDevices, "", "")
	return result, nil
}

func evaluateDeviceSafety(dev BlockDevice) (bool, string) {
	switch dev.Type {
	case "disk":
		return false, "Whole physical drive cannot be selected — choose a specific partition (for example /dev/nvme0n1p1 or /dev/sda3) to protect your operating system and personal data."
	case "part", "lvm", "crypt":
		// Allowed partition types; check OS/system constraints below.
	default:
		return false, fmt.Sprintf("Device type %q is not a selectable storage partition.", dev.Type)
	}

	if strings.EqualFold(dev.FSType, "swap") || strings.EqualFold(dev.MountPoint, "[SWAP]") {
		return false, "Active swap partition cannot be dedicated to Romy storage."
	}

	if isProtectedSystemMount(dev.MountPoint) {
		return false, fmt.Sprintf("System/OS partition mounted at %q cannot be dedicated to Romy storage.", dev.MountPoint)
	}

	if dev.SizeBytes > 0 && dev.SizeBytes < 1<<30 {
		return false, "Partition is smaller than 1 GiB and cannot hold Romy storage."
	}
	return true, ""
}

func isProtectedSystemMount(mp string) bool {
	mp = strings.TrimSpace(mp)
	if mp == "" {
		return false
	}
	clean := filepath.Clean(mp)
	switch clean {
	case "/", "/boot", "/boot/efi", "/efi", "/usr", "/etc", "/var", "/home", "/root", "/opt", "/tmp", "/run":
		return true
	}
	if strings.HasPrefix(clean, "/boot/") ||
		strings.HasPrefix(clean, "/usr/") ||
		strings.HasPrefix(clean, "/etc/") ||
		strings.HasPrefix(clean, "/var/cache/") ||
		strings.HasPrefix(clean, "/var/db/") ||
		strings.HasPrefix(clean, "/var/log") ||
		strings.HasPrefix(clean, "/var/tmp") ||
		strings.HasPrefix(clean, "/var/spool") {
		return true
	}
	return false
}

// ValidatePartitionSelection enforces the strict partition-only safety rule.
func ValidatePartitionSelection(devicePath string, inventory []BlockDevice) (BlockDevice, error) {
	clean := filepath.Clean(strings.TrimSpace(devicePath))
	if clean == "" || clean == "." {
		return BlockDevice{}, errors.New("partition device path is required")
	}
	if !strings.HasPrefix(clean, "/dev/") {
		return BlockDevice{}, fmt.Errorf("partition path %q must be a block device under /dev/", clean)
	}
	for _, dev := range inventory {
		if filepath.Clean(dev.Path) == clean {
			if !dev.Selectable {
				return dev, fmt.Errorf("refusing %s: %s", clean, dev.RejectReason)
			}
			return dev, nil
		}
	}
	return BlockDevice{}, fmt.Errorf("partition %q was not found in host block device inventory", clean)
}

func derefTrim(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

func anyToBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		x = strings.TrimSpace(strings.ToLower(x))
		return x == "1" || x == "true" || x == "yes"
	case json.Number:
		return x.String() != "0" && x.String() != ""
	default:
		return false
	}
}

func mediaClassFromRota(v any) string {
	if v == nil {
		return "unknown"
	}
	if anyToBool(v) {
		return "hdd"
	}
	return "ssd"
}
