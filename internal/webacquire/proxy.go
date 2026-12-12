package webacquire

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"romy/internal/credentials"
)

// BuildHTTPClient returns an http.Client configured either for direct access or
// routed through a stored SOCKS5 or HTTP/HTTPS proxy credential profile (such
// as a hide.me VPN SOCKS5 account). Credentials are never logged.
func BuildHTTPClient(proxyProfile *credentials.ResolvedProfile, timeout time.Duration) (*http.Client, string, error) {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	baseDialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	tr := &http.Transport{
		DialContext:           baseDialer.DialContext,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       45 * time.Second,
		TLSHandshakeTimeout:   12 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
	}

	if proxyProfile == nil {
		return &http.Client{Transport: tr, Timeout: timeout}, "direct", nil
	}

	endpoint := strings.TrimSpace(proxyProfile.Endpoint)
	if endpoint == "" {
		return nil, "", errors.New("proxy profile has no endpoint")
	}

	switch proxyProfile.Kind {
	case credentials.KindHTTPProxy:
		rawURL := endpoint
		if !strings.Contains(rawURL, "://") {
			rawURL = "http://" + rawURL
		}
		u, err := url.Parse(rawURL)
		if err != nil {
			return nil, "", fmt.Errorf("invalid HTTP proxy URL: %w", err)
		}
		if proxyProfile.Username != "" || proxyProfile.Secret != "" {
			u.User = url.UserPassword(proxyProfile.Username, proxyProfile.Secret)
		}
		tr.Proxy = http.ProxyURL(u)
		label := fmt.Sprintf("http-proxy:%s (%s)", proxyProfile.Provider, u.Host)
		return &http.Client{Transport: tr, Timeout: timeout}, label, nil

	case credentials.KindSOCKS5Proxy:
		hostPort := stripScheme(endpoint)
		if _, _, err := net.SplitHostPort(hostPort); err != nil {
			hostPort = net.JoinHostPort(hostPort, "1080")
		}
		user := proxyProfile.Username
		pass := proxyProfile.Secret
		tr.Proxy = nil
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialSOCKS5(ctx, baseDialer, hostPort, user, pass, network, addr)
		}
		label := fmt.Sprintf("socks5-proxy:%s (%s)", proxyProfile.Provider, hostPort)
		return &http.Client{Transport: tr, Timeout: timeout}, label, nil

	case credentials.KindWireGuardIface:
		rawIfaces := strings.Split(endpoint, ",")
		rawDNS := strings.Split(strings.TrimSpace(proxyProfile.TunnelDNS), ",")
		type wgTarget struct {
			iface string
			dns   string
			ip    string
		}
		var pool []wgTarget
		var lastErr error
		for idx, raw := range rawIfaces {
			ifaceName := strings.TrimSpace(raw)
			if ifaceName == "" {
				continue
			}
			ipv4, ipv6, err := resolveInterfaceIPs(ifaceName)
			if err != nil {
				lastErr = err
				continue
			}
			ipDesc := ""
			if ipv4 != nil {
				ipDesc = ipv4.String()
			} else if ipv6 != nil {
				ipDesc = ipv6.String()
			}
			dns := ""
			if idx < len(rawDNS) {
				dns = strings.TrimSpace(rawDNS[idx])
			} else if len(rawDNS) == 1 {
				dns = strings.TrimSpace(rawDNS[0])
			}
			pool = append(pool, wgTarget{iface: ifaceName, dns: dns, ip: ipDesc})
		}
		if len(pool) == 0 {
			if lastErr != nil {
				return nil, "", lastErr
			}
			return nil, "", errors.New("no active WireGuard interface available — refusing to leak traffic directly")
		}
		tr.Proxy = nil
		if len(pool) == 1 {
			t := pool[0]
			tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialViaWireGuardInterface(ctx, t.iface, t.dns, network, addr)
			}
			label := fmt.Sprintf("wireguard:%s (%s)", t.iface, t.ip)
			if t.dns != "" {
				label = fmt.Sprintf("wireguard:%s (%s, dns %s)", t.iface, t.ip, t.dns)
			}
			return &http.Client{Transport: tr, Timeout: timeout}, label, nil
		}

		// Multi-route fail-closed split-tunnel pool: distributes connections round-robin
		// across currently UP WireGuard interfaces and fails closed if all drop.
		tr.DisableKeepAlives = true
		var counter atomic.Uint64
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			start := int(counter.Add(1)-1) % len(pool)
			var dialErr error
			for i := 0; i < len(pool); i++ {
				cand := pool[(start+i)%len(pool)]
				if _, _, err := resolveInterfaceIPs(cand.iface); err != nil {
					dialErr = err
					continue
				}
				return dialViaWireGuardInterface(ctx, cand.iface, cand.dns, network, addr)
			}
			if dialErr != nil {
				return nil, dialErr
			}
			return nil, errors.New("all WireGuard interfaces in split-tunnel pool are down — refusing to leak traffic directly")
		}
		names := make([]string, 0, len(pool))
		for _, t := range pool {
			names = append(names, t.iface)
		}
		label := fmt.Sprintf("wireguard-pool (%d routes: %s)", len(pool), strings.Join(names, ", "))
		return &http.Client{Transport: tr, Timeout: timeout}, label, nil

	default:
		return nil, "", fmt.Errorf("credential kind %q is not a network proxy or WireGuard profile", proxyProfile.Kind)
	}
}

// TestProxyProfile verifies TCP/handshake connectivity to a stored proxy profile.
func TestProxyProfile(ctx context.Context, profile *credentials.ResolvedProfile) (string, error) {
	if profile == nil {
		return "", errors.New("credential profile is required")
	}
	client, label, err := BuildHTTPClient(profile, 12*time.Second)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://example.com/", nil)
	if err != nil {
		return label, err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return label, fmt.Errorf("proxy test via %s failed: %w", label, err)
	}
	_ = resp.Body.Close()
	return fmt.Sprintf("Proxy reachable via %s (HTTP %d)", label, resp.StatusCode), nil
}

func stripScheme(raw string) string {
	if idx := strings.Index(raw, "://"); idx >= 0 {
		raw = raw[idx+3:]
	}
	if idx := strings.IndexByte(raw, '/'); idx >= 0 {
		raw = raw[:idx]
	}
	return strings.TrimSpace(raw)
}

// dialSOCKS5 implements RFC 1928 + RFC 1929 (username/password auth) cleanly
// using pure Go stdlib with remote DNS resolution (ATYP 0x03) so DNS queries
// also stay safely inside the VPN/SOCKS5 tunnel.
func dialSOCKS5(ctx context.Context, dialer *net.Dialer, proxyAddr, username, password, network, targetAddr string) (net.Conn, error) {
	if !strings.HasPrefix(network, "tcp") {
		return nil, fmt.Errorf("SOCKS5 dialer only supports TCP, got %q", network)
	}
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, fmt.Errorf("invalid target address %q: %w", targetAddr, err)
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum <= 0 || portNum > 65535 {
		return nil, fmt.Errorf("invalid target port %q", portStr)
	}

	conn, err := dialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("connect to SOCKS5 proxy %s: %w", proxyAddr, err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
		defer conn.SetDeadline(time.Time{})
	}

	closeOnErr := func(e error) (net.Conn, error) {
		_ = conn.Close()
		return nil, e
	}

	// 1. Greeting: offer no-auth (0x00) and username/password (0x02) when configured.
	var greeting []byte
	if username != "" || password != "" {
		greeting = []byte{0x05, 0x02, 0x00, 0x02}
	} else {
		greeting = []byte{0x05, 0x01, 0x00}
	}
	if _, err := conn.Write(greeting); err != nil {
		return closeOnErr(fmt.Errorf("SOCKS5 greeting write: %w", err))
	}
	var resp [2]byte
	if _, err := io.ReadFull(conn, resp[:]); err != nil {
		return closeOnErr(fmt.Errorf("SOCKS5 greeting read: %w", err))
	}
	if resp[0] != 0x05 {
		return closeOnErr(fmt.Errorf("unexpected SOCKS version %d", resp[0]))
	}
	switch resp[1] {
	case 0x00:
		// No authentication required.
	case 0x02:
		if len(username) > 255 || len(password) > 255 {
			return closeOnErr(errors.New("SOCKS5 username/password exceeds 255 bytes"))
		}
		auth := make([]byte, 0, 3+len(username)+len(password))
		auth = append(auth, 0x01, byte(len(username)))
		auth = append(auth, username...)
		auth = append(auth, byte(len(password)))
		auth = append(auth, password...)
		if _, err := conn.Write(auth); err != nil {
			return closeOnErr(fmt.Errorf("SOCKS5 auth write: %w", err))
		}
		var authResp [2]byte
		if _, err := io.ReadFull(conn, authResp[:]); err != nil {
			return closeOnErr(fmt.Errorf("SOCKS5 auth read: %w", err))
		}
		if authResp[1] != 0x00 {
			return closeOnErr(errors.New("SOCKS5 proxy rejected username/password credentials"))
		}
	case 0xff:
		return closeOnErr(errors.New("SOCKS5 proxy offers no acceptable authentication method"))
	default:
		return closeOnErr(fmt.Errorf("unsupported SOCKS5 auth method 0x%02x", resp[1]))
	}

	// 2. CONNECT request with domain name (0x03) or IP literal.
	req := make([]byte, 0, 7+len(host))
	req = append(req, 0x05, 0x01, 0x00)
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append(req, 0x01)
			req = append(req, v4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return closeOnErr(errors.New("target hostname exceeds 255 bytes"))
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, host...)
	}
	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], uint16(portNum))
	req = append(req, portBuf[:]...)

	if _, err := conn.Write(req); err != nil {
		return closeOnErr(fmt.Errorf("SOCKS5 connect write: %w", err))
	}

	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return closeOnErr(fmt.Errorf("SOCKS5 connect reply read: %w", err))
	}
	if hdr[1] != 0x00 {
		return closeOnErr(fmt.Errorf("SOCKS5 connect refused (code 0x%02x)", hdr[1]))
	}
	// Drain bound address + port.
	var addrLen int
	switch hdr[3] {
	case 0x01:
		addrLen = 4
	case 0x04:
		addrLen = 16
	case 0x03:
		var lb [1]byte
		if _, err := io.ReadFull(conn, lb[:]); err != nil {
			return closeOnErr(err)
		}
		addrLen = int(lb[0])
	default:
		return closeOnErr(fmt.Errorf("unexpected SOCKS5 address type 0x%02x", hdr[3]))
	}
	discard := make([]byte, addrLen+2)
	if _, err := io.ReadFull(conn, discard); err != nil {
		return closeOnErr(err)
	}
	return conn, nil
}
