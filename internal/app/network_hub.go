package app

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"romy/internal/webacquire"
)

// AdminWireGuardPeer contains public, operational peer data only. Private keys
// are never read into or returned by this status API.
type AdminWireGuardPeer struct {
	PublicKey       string `json:"public_key"`
	Endpoint        string `json:"endpoint,omitempty"`
	AllowedIPs      string `json:"allowed_ips,omitempty"`
	LatestHandshake string `json:"latest_handshake,omitempty"`
	Transfer        string `json:"transfer,omitempty"`
	Keepalive       string `json:"persistent_keepalive,omitempty"`
}

type AdminWireGuardStatus struct {
	Present         bool                     `json:"present"`
	Interface       *webacquire.WireGuardInterface `json:"interface,omitempty"`
	PublicKey       string                   `json:"public_key,omitempty"`
	ListenPort      int                      `json:"listen_port,omitempty"`
	Peers           []AdminWireGuardPeer     `json:"peers"`
	DetailsAvailable bool                    `json:"details_available"`
	DetailsNote     string                   `json:"details_note,omitempty"`
}

// NetworkHubStatus is a read-only snapshot for the Manager Connections page.
// It reports the inbound admin tunnel separately from the Romy-managed outbound
// WireGuard pool, plus the host's current forwarding and routing state.
type NetworkHubStatus struct {
	IPv4Forwarding bool                              `json:"ipv4_forwarding"`
	Interfaces     []webacquire.WireGuardInterface   `json:"interfaces"`
	AdminWireGuard AdminWireGuardStatus              `json:"admin_wireguard"`
	OutboundRouter webacquire.WGPoolProxyStatus       `json:"outbound_router"`
	IPv4Routes     []string                          `json:"ipv4_routes"`
	IPv4Rules      []string                          `json:"ipv4_rules"`
	Notes          []string                          `json:"notes,omitempty"`
}

// NetworkHubStatus gathers non-mutating Linux network diagnostics. It does not
// add routes, alter firewall rules, or bring interfaces up/down.
func (s *Service) NetworkHubStatus(ctx context.Context) NetworkHubStatus {
	wg := s.HostWireGuardStatus(ctx)
	out := NetworkHubStatus{
		Interfaces:     wg.Interfaces,
		IPv4Routes:     []string{},
		IPv4Rules:      []string{},
		AdminWireGuard: AdminWireGuardStatus{Peers: []AdminWireGuardPeer{}},
		OutboundRouter: s.OutboundProxyStatus(ctx),
	}
	if raw, err := os.ReadFile("/proc/sys/net/ipv4/ip_forward"); err == nil {
		out.IPv4Forwarding = strings.TrimSpace(string(raw)) == "1"
	} else {
		out.Notes = append(out.Notes, "Could not read IPv4 forwarding state: "+err.Error())
	}
	for i := range wg.Interfaces {
		if wg.Interfaces[i].Name == "wg-admin" {
			iface := wg.Interfaces[i]
			out.AdminWireGuard.Present = true
			out.AdminWireGuard.Interface = &iface
			break
		}
	}
	out.IPv4Routes = networkCommandLines(ctx, "ip", "-4", "route", "show", "table", "all", &out.Notes)
	out.IPv4Rules = networkCommandLines(ctx, "ip", "-4", "rule", "show", &out.Notes)
	if out.AdminWireGuard.Present {
		out.AdminWireGuard = inspectAdminWireGuard(ctx, out.AdminWireGuard)
	}
	return out
}

func networkCommandLines(ctx context.Context, name string, args ...any) []string {
	path, err := exec.LookPath(name)
	if err != nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, args...)
	raw, err := cmd.Output()
	if err != nil {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(string(raw), "\\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func inspectAdminWireGuard(ctx context.Context, status AdminWireGuardStatus) AdminWireGuardStatus {
	wgPath, err := exec.LookPath("wg")
	if err != nil {
		status.DetailsNote = "WireGuard tools are not installed; interface link/address status is still available."
		return status
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, wgPath, "show", "wg-admin")
	raw, err := cmd.Output()
	if err != nil {
		status.DetailsNote = "Peer details unavailable to the Romy Core service account: " + err.Error()
		return status
	}
	status.DetailsAvailable = true
	return parseAdminWireGuardStatus(status, string(raw))
}

func parseAdminWireGuardStatus(status AdminWireGuardStatus, raw string) AdminWireGuardStatus {
	status.DetailsAvailable = true
	var current *AdminWireGuardPeer
	for _, rawLine := range strings.Split(raw, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "private key:") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "public key":
			status.PublicKey = value
		case "listening port":
			status.ListenPort, _ = strconv.Atoi(value)
		case "peer":
			status.Peers = append(status.Peers, AdminWireGuardPeer{PublicKey: value})
			current = &status.Peers[len(status.Peers)-1]
		default:
			if current == nil {
				continue
			}
			switch key {
			case "endpoint":
				current.Endpoint = value
			case "allowed ips":
				current.AllowedIPs = value
			case "latest handshake":
				current.LatestHandshake = value
			case "transfer":
				current.Transfer = value
			case "persistent keepalive":
				current.Keepalive = value
			}
		}
	}
	return status
}
