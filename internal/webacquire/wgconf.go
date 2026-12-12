package webacquire

import (
	"errors"
	"fmt"
	"net"
	"strings"
)

// SplitTunnelConvertRequest converts a standard provider WireGuard .conf (such
// as a hide.me Static WireGuard config) into a strict Romy-only split-tunnel
// wg-quick config that NEVER alters the host workstation's default route or
// /etc/resolv.conf. Processed strictly in memory — private keys are never saved
// to disk or logged.
type SplitTunnelConvertRequest struct {
	RawConfig     string `json:"raw_config"`
	InterfaceName string `json:"interface_name,omitempty"` // default: romy-wg0
	RoutingTable  int    `json:"routing_table,omitempty"`  // default: 51820
}

// SplitTunnelConvertResult holds the generated split-tunnel-only wg-quick file
// and extracted tunnel metadata (without ever logging the private key).
type SplitTunnelConvertResult struct {
	InterfaceName   string   `json:"interface_name"`
	RoutingTable    int      `json:"routing_table"`
	Addresses       []string `json:"addresses"`
	ExtractedDNS    []string `json:"extracted_dns"`
	PrimaryDNS      string   `json:"primary_dns"`
	Endpoint        string   `json:"endpoint"`
	ConfigText      string   `json:"config_text"`
	InstallCommands []string `json:"install_commands"`
}

// ConvertToRomySplitTunnelConfig transforms a standard WireGuard .conf into a
// forced split-tunnel-always wg-quick config:
//   - Strips `DNS =` so wg-quick never modifies /etc/resolv.conf on the workstation
//     (Romy instead resolves DNS in-tunnel via its pure-Go net.Resolver).
//   - Forces `Table = <routing_table>` (default 51820) so the host's main
//     routing table and default route remain 100% untouched.
//   - Appends strict `PostUp` / `PreDown` source-IP policy rules so ONLY sockets
//     explicitly bound to this WireGuard interface's IP enter the tunnel.
func ConvertToRomySplitTunnelConfig(req SplitTunnelConvertRequest) (SplitTunnelConvertResult, error) {
	raw := strings.ReplaceAll(req.RawConfig, "\r\n", "\n")
	if strings.TrimSpace(raw) == "" {
		return SplitTunnelConvertResult{}, errors.New("raw WireGuard .conf text is required")
	}

	ifaceName := strings.TrimSpace(req.InterfaceName)
	if ifaceName == "" {
		ifaceName = "romy-wg0"
	}
	if len(ifaceName) > 15 {
		return SplitTunnelConvertResult{}, errors.New("interface_name must be 15 characters or fewer")
	}
	for _, r := range ifaceName {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return SplitTunnelConvertResult{}, fmt.Errorf("invalid interface_name %q", ifaceName)
		}
	}

	table := req.RoutingTable
	if table <= 0 {
		// Auto-offset routing table by trailing digits in interface name (e.g.
		// romy-wg0 -> 51820, romy-wg1 -> 51821 ... romy-wg9 -> 51829) so up to
		// 10+ simultaneous split-tunnel WireGuard configs never collide.
		offset := trailingNumber(ifaceName)
		table = 51820 + offset
	}
	if table == 254 || table == 255 || table == 253 {
		return SplitTunnelConvertResult{}, fmt.Errorf("routing_table %d is reserved by Linux (main/local/default); use e.g. 51820", table)
	}
	priority := 10010
	if table >= 51820 && table < 52820 {
		priority = 10010 + (table - 51820)
	}

	type kv struct {
		key string
		val string
	}
	var ifaceLines []kv
	var peerLines []kv
	var addresses []string
	var ipv4Rules []string
	var ipv6Rules []string
	var extractedDNS []string
	var hasPrivKey, hasPubKey, hasEndpoint, hasKeepalive bool
	var endpointVal string

	section := ""
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			section = strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			continue
		}
		eq := strings.IndexByte(trimmed, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(trimmed[:eq])
		v := strings.TrimSpace(trimmed[eq+1:])
		lk := strings.ToLower(k)

		switch section {
		case "interface":
			switch lk {
			case "dns":
				for _, part := range strings.Split(v, ",") {
					d := strings.TrimSpace(part)
					if d != "" {
						extractedDNS = append(extractedDNS, d)
					}
				}
				// Intentionally omitted from output wg-quick config so host /etc/resolv.conf is never modified!
			case "table", "postup", "predown", "postdown", "preup", "saveconfig":
				// Intentionally stripped; we unconditionally enforce split-tunnel-always rules below.
			case "address":
				ifaceLines = append(ifaceLines, kv{key: "Address", val: v})
				for _, part := range strings.Split(v, ",") {
					token := strings.TrimSpace(part)
					if token == "" {
						continue
					}
					addresses = append(addresses, token)
					ipStr := token
					if slash := strings.IndexByte(token, '/'); slash >= 0 {
						ipStr = token[:slash]
					}
					ip := net.ParseIP(strings.TrimSpace(ipStr))
					if ip == nil {
						continue
					}
					if v4 := ip.To4(); v4 != nil {
						ipv4Rules = append(ipv4Rules, v4.String()+"/32")
					} else {
						ipv6Rules = append(ipv6Rules, ip.String()+"/128")
					}
				}
			case "privatekey":
				if v != "" {
					hasPrivKey = true
					ifaceLines = append(ifaceLines, kv{key: "PrivateKey", val: v})
				}
			default:
				ifaceLines = append(ifaceLines, kv{key: k, val: v})
			}

		case "peer":
			switch lk {
			case "publickey":
				if v != "" {
					hasPubKey = true
					peerLines = append(peerLines, kv{key: "PublicKey", val: v})
				}
			case "endpoint":
				if v != "" {
					hasEndpoint = true
					endpointVal = v
					peerLines = append(peerLines, kv{key: "Endpoint", val: v})
				}
			case "persistentkeepalive":
				hasKeepalive = true
				peerLines = append(peerLines, kv{key: "PersistentKeepalive", val: v})
			default:
				peerLines = append(peerLines, kv{key: k, val: v})
			}
		}
	}

	if !hasPrivKey {
		return SplitTunnelConvertResult{}, errors.New("WireGuard .conf is missing [Interface] PrivateKey")
	}
	if len(ipv4Rules) == 0 && len(ipv6Rules) == 0 {
		return SplitTunnelConvertResult{}, errors.New("WireGuard .conf is missing a valid [Interface] Address")
	}
	if !hasPubKey {
		return SplitTunnelConvertResult{}, errors.New("WireGuard .conf is missing [Peer] PublicKey")
	}
	if !hasEndpoint {
		return SplitTunnelConvertResult{}, errors.New("WireGuard .conf is missing [Peer] Endpoint")
	}

	var out strings.Builder
	out.WriteString("# Generated by Romy — STRICT SPLIT-TUNNEL-ALWAYS WireGuard config\n")
	out.WriteString("# Your workstation's default route and /etc/resolv.conf are NEVER modified.\n")
	out.WriteString("# Only sockets explicitly bound to this tunnel IP (Romy web crawls) use this interface.\n\n")
	out.WriteString("[Interface]\n")
	for _, item := range ifaceLines {
		out.WriteString(item.key + " = " + item.val + "\n")
	}
	out.WriteString(fmt.Sprintf("Table = %d\n", table))
	out.WriteString("PostUp = sysctl -qw net.ipv4.conf.%i.rp_filter=2\n")
	for _, cidr := range ipv4Rules {
		out.WriteString(fmt.Sprintf("PostUp = ip -4 rule add from %s lookup %d priority %d\n", cidr, table, priority))
		out.WriteString(fmt.Sprintf("PreDown = ip -4 rule del from %s lookup %d priority %d\n", cidr, table, priority))
	}
	for _, cidr := range ipv6Rules {
		out.WriteString(fmt.Sprintf("PostUp = ip -6 rule add from %s lookup %d priority %d\n", cidr, table, priority))
		out.WriteString(fmt.Sprintf("PreDown = ip -6 rule del from %s lookup %d priority %d\n", cidr, table, priority))
	}

	out.WriteString("\n[Peer]\n")
	for _, item := range peerLines {
		out.WriteString(item.key + " = " + item.val + "\n")
	}
	if !hasKeepalive {
		out.WriteString("PersistentKeepalive = 25\n")
	}

	primaryDNS := ""
	if len(extractedDNS) > 0 {
		primaryDNS = extractedDNS[0]
	}

	targetPath := fmt.Sprintf("/etc/wireguard/%s.conf", ifaceName)
	cmds := []string{
		fmt.Sprintf("sudo install -m 600 ~/Downloads/%s.conf %s", ifaceName, targetPath),
		fmt.Sprintf("sudo wg-quick up %s", ifaceName),
		"ip route show default  # Verify your workstation default route is unchanged!",
	}

	return SplitTunnelConvertResult{
		InterfaceName:   ifaceName,
		RoutingTable:    table,
		Addresses:       addresses,
		ExtractedDNS:    extractedDNS,
		PrimaryDNS:      primaryDNS,
		Endpoint:        endpointVal,
		ConfigText:      out.String(),
		InstallCommands: cmds,
	}, nil
}

func trailingNumber(name string) int {
	i := len(name)
	for i > 0 && name[i-1] >= '0' && name[i-1] <= '9' {
		i--
	}
	if i == len(name) {
		return 0
	}
	n := 0
	for _, ch := range name[i:] {
		n = n*10 + int(ch-'0')
	}
	if n > 900 {
		return 0
	}
	return n
}
