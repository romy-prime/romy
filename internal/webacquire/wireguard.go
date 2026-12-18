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

// IsManagedOutboundWireGuard reports whether an interface belongs to
// Romy's outbound split-tunnel pool. Inbound administration interfaces such as
// wg-admin are deliberately excluded, even when they are active WireGuard links.
func IsManagedOutboundWireGuard(name string) bool {
	if !strings.HasPrefix(name, "romy-wg") {
		return false
	}
	suffix := strings.TrimPrefix(name, "romy-wg")
	if len(suffix) < 1 || len(suffix) > 2 {
		return false
	}
	for _, r := range suffix {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// WireGuardInterface describes one host-level WireGuard or tunnel network
// interface detected on the Linux workstation.
type WireGuardInterface struct {
	Name           string   `json:"name"`
	LinkType       string   `json:"link_type"` // wireguard, tunnel
	IsWireGuard    bool     `json:"is_wireguard"`
	Up             bool     `json:"up"`
	IsDefaultRoute bool     `json:"is_default_route"`
	MTU            int      `json:"mtu,omitempty"`
	Addresses      []string `json:"addresses,omitempty"`
}

// HostWireGuardStatus summarizes live host WireGuard interfaces and installed
// Gentoo/Linux WireGuard utilities so Romy-Face can offer fail-closed routing.
type HostWireGuardStatus struct {
	Interfaces     []WireGuardInterface `json:"interfaces"`
	ActiveCount    int                  `json:"active_count"`
	HasWG          bool                 `json:"has_wg"`
	HasWGQuick     bool                 `json:"has_wg_quick"`
	HasHideMeCLI   bool                 `json:"has_hideme_cli"`
	AutoSyncActive bool                 `json:"auto_sync_active"`
	PendingStaged  int                  `json:"pending_staged"`
	LastSyncNote   string               `json:"last_sync_note,omitempty"`
	Hint           string               `json:"hint"`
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
	if scPath, err := exec.LookPath("systemctl"); err == nil {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		out, err := exec.CommandContext(cctx, scPath, "is-active", "romy-wg-sync.path").Output()
		cancel()
		if err == nil && strings.TrimSpace(string(out)) == "active" {
			st.AutoSyncActive = true
		}
	}

	wgNames := detectKernelWireGuardNames(ctx)
	defaultRouteDevs := detectDefaultRouteDevs(ctx)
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
				Name:           nif.Name,
				LinkType:       linkType,
				IsWireGuard:    isWG,
				Up:             up,
				IsDefaultRoute: defaultRouteDevs[nif.Name],
				MTU:            nif.MTU,
				Addresses:      addrs,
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
		st.Hint = "No active WireGuard interface detected. Use the Split-Tunnel Converter below with your hide.me Static WireGuard .conf so your workstation stays 100% off the VPN while Romy crawls strictly through romy-wg0."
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

func detectDefaultRouteDevs(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	ipPath, err := exec.LookPath("ip")
	if err != nil {
		return out
	}
	for _, flag := range []string{"-4", "-6"} {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		raw, err := exec.CommandContext(cctx, ipPath, flag, "route", "show", "default").Output()
		cancel()
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			for i := 0; i < len(fields)-1; i++ {
				if fields[i] == "dev" {
					out[fields[i+1]] = true
				}
			}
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

func bindToDeviceControl(ifaceName string) func(netName, address string, c syscall.RawConn) error {
	return func(netName, address string, c syscall.RawConn) error {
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
	}
}

func normalizeTunnelDNSServer(tunnelDNS string, hasIPv4 bool) string {
	dns := strings.TrimSpace(tunnelDNS)
	if dns == "" {
		if hasIPv4 {
			return "1.1.1.1:53"
		}
		return "[2606:4700:4700::1111]:53"
	}
	if _, _, err := net.SplitHostPort(dns); err == nil {
		return dns
	}
	return net.JoinHostPort(dns, "53")
}

// dialViaWireGuardInterface establishes an outbound TCP connection pinned
// strictly to the named host WireGuard interface's tunnel IP (and SO_BINDTODEVICE
// when permitted by kernel capabilities). Hostnames are resolved using a pure-Go
// DNS resolver also pinned strictly to the WireGuard interface so DNS never
// leaks to the workstation's /etc/resolv.conf. If the interface is missing, DOWN,
// or lacks an IP for the target address family, it fails closed immediately.
func dialViaWireGuardInterface(ctx context.Context, ifaceName, tunnelDNS, network, targetAddr string) (net.Conn, error) {
	ipv4, ipv6, err := resolveInterfaceIPs(ifaceName)
	if err != nil {
		return nil, err
	}

	host, port, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, fmt.Errorf("invalid target address %q: %w", targetAddr, err)
	}

	ctrl := bindToDeviceControl(ifaceName)

	// If host is not already an IP literal, resolve it strictly inside the
	// WireGuard tunnel using Go's stdlib pure-Go DNS resolver.
	resolvedTarget := targetAddr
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
		dnsServer := normalizeTunnelDNSServer(tunnelDNS, ipv4 != nil)
		dnsHost, _, _ := net.SplitHostPort(dnsServer)
		dnsIP := net.ParseIP(dnsHost)
		dnsLocalIP := ipv4
		dnsIsV6 := dnsIP != nil && dnsIP.To4() == nil
		if dnsIsV6 || dnsLocalIP == nil {
			dnsLocalIP = ipv6
		}
		if dnsLocalIP == nil {
			return nil, fmt.Errorf("WireGuard interface %q has no matching IP for tunnel DNS %s", ifaceName, dnsServer)
		}

		resolver := &net.Resolver{
			PreferGo: true,
			Dial: func(rctx context.Context, rnet, _ string) (net.Conn, error) {
				var laddr net.Addr
				proto := rnet
				if strings.HasPrefix(rnet, "udp") {
					laddr = &net.UDPAddr{IP: dnsLocalIP}
					if dnsLocalIP.To4() != nil {
						proto = "udp4"
					} else {
						proto = "udp6"
					}
				} else {
					laddr = &net.TCPAddr{IP: dnsLocalIP}
					if dnsLocalIP.To4() != nil {
						proto = "tcp4"
					} else {
						proto = "tcp6"
					}
				}
				d := &net.Dialer{
					Timeout:   6 * time.Second,
					LocalAddr: laddr,
					Control:   ctrl,
				}
				return d.DialContext(rctx, proto, dnsServer)
			},
		}

		ipFamily := "ip4"
		if ipv4 == nil && ipv6 != nil {
			ipFamily = "ip6"
		}
		ips, err := resolver.LookupIP(ctx, ipFamily, host)
		if err != nil || len(ips) == 0 {
			return nil, fmt.Errorf("in-tunnel DNS lookup for %q via %s (%s) failed: %w", host, ifaceName, dnsServer, err)
		}
		chosen := ips[0]
		if chosen.To4() != nil && ipv4 != nil {
			localIP = ipv4
			dialNet = "tcp4"
		} else if ipv6 != nil {
			localIP = ipv6
			dialNet = "tcp6"
		} else {
			return nil, fmt.Errorf("WireGuard interface %q has no matching address family for resolved IP %s", ifaceName, chosen.String())
		}
		resolvedTarget = net.JoinHostPort(chosen.String(), port)
	}

	d := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
		LocalAddr: &net.TCPAddr{IP: localIP},
		Control:   ctrl,
	}
	return d.DialContext(ctx, dialNet, resolvedTarget)
}
