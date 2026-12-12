package webacquire

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// WireGuardInterface describes one host-level WireGuard or tunnel network
// interface detected on the Linux workstation.
type WireGuardInterface struct {
	Name        string   `json:"name"`
	LinkType    string   `json:"link_type"` // wireguard, tunnel
	IsWireGuard bool     `json:"is_wireguard"`
	Up          bool     `json:"up"`
	MTU         int      `json:"mtu,omitempty"`
	Addresses   []string `json:"addresses,omitempty"`
}

// HostWireGuardStatus summarizes live host WireGuard interfaces and installed
// Gentoo/Linux WireGuard utilities so Romy-Face can offer fail-closed routing.
type HostWireGuardStatus struct {
	Interfaces   []WireGuardInterface `json:"interfaces"`
	ActiveCount  int                  `json:"active_count"`
	HasWG        bool                 `json:"has_wg"`
	HasWGQuick   bool                 `json:"has_wg_quick"`
	HasHideMeCLI bool                 `json:"has_hideme_cli"`
	Hint         string               `json:"hint"`
}

// DetectHostWireGuard inspects local Linux network interfaces (read-only,
// unprivileged) to discover active WireGuard interfaces such as wg0 or hide0.
func DetectHostWireGuard(ctx context.Context) HostWireGuardStatus {
	st := HostWireGuardStatus{
		Interfaces: []WireGuardInterface{},
	}
	if _, err := exec.LookPath("wg"); err == nil {
		st.HasWG = true
	}
	if _, err := exec.LookPath("wg-quick"); err == nil {
		st.HasWGQuick = true
	}
	if _, err := exec.LookPath("hide.me"); err == nil {
		st.HasHideMeCLI = true
	}

	wgNames := detectKernelWireGuardNames(ctx)
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, nif := range ifaces {
			isWG := wgNames[nif.Name]
			isTunnel := isWG || looksLikeTunnelInterface(nif.Name)
			if !isTunnel {
				continue
			}
			addrs := interfaceUnicastIPs(&nif)
			up := nif.Flags&net.FlagUp != 0
			linkType := "tunnel"
			if isWG {
				linkType = "wireguard"
			}
			st.Interfaces = append(st.Interfaces, WireGuardInterface{
				Name:        nif.Name,
				LinkType:    linkType,
				IsWireGuard: isWG,
				Up:          up,
				MTU:         nif.MTU,
				Addresses:   addrs,
			})
			if up && len(addrs) > 0 {
				st.ActiveCount++
			}
		}
	}

	sort.Slice(st.Interfaces, func(i, j int) bool {
		if st.Interfaces[i].IsWireGuard != st.Interfaces[j].IsWireGuard {
			return st.Interfaces[i].IsWireGuard
		}
		if st.Interfaces[i].Up != st.Interfaces[j].Up {
			return st.Interfaces[i].Up
		}
		return st.Interfaces[i].Name < st.Interfaces[j].Name
	})

	switch {
	case st.ActiveCount > 0:
		names := make([]string, 0, st.ActiveCount)
		for _, item := range st.Interfaces {
			if item.Up && len(item.Addresses) > 0 {
				names = append(names, fmt.Sprintf("%s (%s)", item.Name, item.Addresses[0]))
			}
		}
		st.Hint = "Active host WireGuard/VPN interface ready (fail-closed): " + strings.Join(names, ", ")
	case len(st.Interfaces) > 0:
		st.Hint = "WireGuard interface detected but currently down. Bring it up (e.g. sudo wg-quick up hide) and click Refresh."
	case st.HasWGQuick || st.HasHideMeCLI:
		st.Hint = "No active WireGuard interface detected yet. Start your hide.me tunnel (e.g. sudo wg-quick up hide or hide.me CLI), then click Refresh."
	default:
		st.Hint = "No active WireGuard interface detected. On Gentoo, install net-vpn/wireguard-tools (or hide.client.linux), bring up your hide.me static WireGuard .conf (sudo wg-quick up hide), and Romy will bind web crawls fail-closed to that interface."
	}

	return st
}

func detectKernelWireGuardNames(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	ipPath, err := exec.LookPath("ip")
	if err != nil {
		return out
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(cctx, ipPath, "-o", "link", "show", "type", "wireguard").Output()
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Format: "4: wg0: <POINTOPOINT,NOARP,UP,LOWER_UP> mtu 1420 ..."
		parts := strings.SplitN(line, ":", 3)
		if len(parts) < 2 {
			continue
		}
		name := strings.TrimSpace(parts[1])
		if at := strings.IndexByte(name, '@'); at > 0 {
			name = name[:at]
		}
		if name != "" {
			out[name] = true
		}
	}
	return out
}

func looksLikeTunnelInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" || lower == "lo" {
		return false
	}
	// Check Linux sysfs link type: 65534 (ARPHRD_NONE) is used by WireGuard and L3 tunnels.
	rawType, err := os.ReadFile(filepath.Join("/sys/class/net", name, "type"))
	if err == nil && strings.TrimSpace(string(rawType)) == "65534" {
		return true
	}
	for _, pfx := range []string{"wg", "hide", "vpn", "tun"} {
		if strings.HasPrefix(lower, pfx) {
			return true
		}
	}
	return false
}

func interfaceUnicastIPs(nif *net.Interface) []string {
	addrs, err := nif.Addrs()
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip == nil || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			continue
		}
		out = append(out, ip.String())
	}
	return out
}

// resolveInterfaceIPs verifies that the named Linux interface exists, is UP,
// and has at least one usable IPv4 or IPv6 address. Fails closed otherwise.
func resolveInterfaceIPs(ifaceName string) (ipv4 net.IP, ipv6 net.IP, err error) {
	ifaceName = strings.TrimSpace(ifaceName)
	if ifaceName == "" {
		return nil, nil, errors.New("WireGuard interface name is empty")
	}
	nif, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return nil, nil, fmt.Errorf("WireGuard interface %q not found — refusing to leak traffic directly: %w", ifaceName, err)
	}
	if nif.Flags&net.FlagUp == 0 {
		return nil, nil, fmt.Errorf("WireGuard interface %q is DOWN — refusing to leak traffic directly", ifaceName)
	}
	addrs, err := nif.Addrs()
	if err != nil {
		return nil, nil, fmt.Errorf("read addresses for WireGuard interface %q: %w", ifaceName, err)
	}
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip == nil || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			continue
		}
		if v4 := ip.To4(); v4 != nil {
			if ipv4 == nil {
				ipv4 = v4
			}
		} else if ipv6 == nil {
			ipv6 = ip
		}
	}
	if ipv4 == nil && ipv6 == nil {
		return nil, nil, fmt.Errorf("WireGuard interface %q has no IP address assigned — refusing to leak traffic directly", ifaceName)
	}
	return ipv4, ipv6, nil
}

// dialViaWireGuardInterface establishes an outbound TCP connection pinned
// strictly to the named host WireGuard interface's tunnel IP (and SO_BINDTODEVICE
// when permitted by kernel capabilities). If the interface is missing, DOWN, or
// lacks an IP for the target address family, it fails closed rather than leaking
// traffic over the workstation's default WAN interface.
func dialViaWireGuardInterface(ctx context.Context, ifaceName, network, targetAddr string) (net.Conn, error) {
	ipv4, ipv6, err := resolveInterfaceIPs(ifaceName)
	if err != nil {
		return nil, err
	}

	host, _, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, fmt.Errorf("invalid target address %q: %w", targetAddr, err)
	}

	// Pin address family strictly to what the WireGuard interface carries so Go's
	// Happy Eyeballs never leaks IPv6 traffic over a non-VPN interface when the
	// WireGuard tunnel is IPv4-only (or vice versa).
	var localIP net.IP
	dialNet := network
	if parsed := net.ParseIP(host); parsed != nil {
		if parsed.To4() != nil {
			if ipv4 == nil {
				return nil, fmt.Errorf("WireGuard interface %q has no IPv4 address for %s", ifaceName, targetAddr)
			}
			localIP = ipv4
			dialNet = "tcp4"
		} else {
			if ipv6 == nil {
				return nil, fmt.Errorf("WireGuard interface %q has no IPv6 address for %s", ifaceName, targetAddr)
			}
			localIP = ipv6
			dialNet = "tcp6"
		}
	} else {
		switch {
		case network == "tcp6" && ipv6 != nil:
			localIP = ipv6
			dialNet = "tcp6"
		case ipv4 != nil:
			localIP = ipv4
			dialNet = "tcp4"
		default:
			localIP = ipv6
			dialNet = "tcp6"
		}
	}

	d := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
		LocalAddr: &net.TCPAddr{IP: localIP},
		Control: func(netName, address string, c syscall.RawConn) error {
			// Best-effort SO_BINDTODEVICE; ignore EPERM/EACCES when running
			// unprivileged because LocalAddr already pins the socket to the
			// WireGuard interface's source IP.
			var sockErr error
			if err := c.Control(func(fd uintptr) {
				sockErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, ifaceName)
			}); err != nil {
				return err
			}
			if sockErr != nil && !errors.Is(sockErr, syscall.EPERM) && !errors.Is(sockErr, syscall.EACCES) {
				return sockErr
			}
			return nil
		},
	}
	return d.DialContext(ctx, dialNet, targetAddr)
}
