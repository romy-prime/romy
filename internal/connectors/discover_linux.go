//go:build linux

package connectors

import (
	"bufio"
	"os"
	"sort"
	"strconv"
	"strings"
)

// localListeningPorts parses Linux /proc/net/tcp and /proc/net/tcp6 for
// non-privileged local TCP listeners (state 0A = LISTEN) bound to loopback or
// wildcard addresses. Strictly read-only.
func localListeningPorts() []int {
	ports := make(map[int]struct{})
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		for _, p := range parseProcNetTCP(path) {
			if p >= 1024 && p <= 65535 {
				ports[p] = struct{}{}
			}
		}
	}
	out := make([]int, 0, len(ports))
	for p := range ports {
		out = append(out, p)
	}
	sort.Ints(out)
	return out
}

func parseProcNetTCP(path string) []int {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var ports []int
	scanner := bufio.NewScanner(f)
	first := true
	for scanner.Scan() {
		if first {
			first = false
			continue
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 {
			continue
		}
		// 0A = TCP_LISTEN
		if fields[3] != "0A" {
			continue
		}
		addrHex, portHex, ok := strings.Cut(fields[1], ":")
		if !ok || !isLocalOrWildcardHexAddr(addrHex) {
			continue
		}
		port, err := strconv.ParseInt(portHex, 16, 32)
		if err != nil || port <= 0 || port > 65535 {
			continue
		}
		ports = append(ports, int(port))
	}
	return ports
}

func isLocalOrWildcardHexAddr(hexAddr string) bool {
	switch len(hexAddr) {
	case 8:
		// IPv4 little-endian: 0.0.0.0 or 127.x.x.x (lowest byte == 7F)
		return hexAddr == "00000000" || strings.HasSuffix(strings.ToUpper(hexAddr), "7F")
	case 32:
		upper := strings.ToUpper(hexAddr)
		// IPv6 wildcard :: or ::1 (in /proc/net/tcp6 host-order 32-bit words: 00000000000000000000000001000000)
		// or IPv4-mapped ::ffff:127.0.0.1
		return upper == "00000000000000000000000000000000" ||
			upper == "00000000000000000000000001000000" ||
			upper == "0000000000000000FFFF00000100007F"
	default:
		return false
	}
}
