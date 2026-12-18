package webacquire

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWGPoolRouterFailClosedWhenNoInterfaces(t *testing.T) {
	r := NewWGPoolRouter(nil)
	r.detectIfaces = func(context.Context) []string { return nil }

	_, err := r.DialContext(context.Background(), "tcp", "example.com:443")
	if err == nil {
		t.Fatal("expected fail-closed error when no WG interfaces are UP")
	}
	if !strings.Contains(err.Error(), "refusing to leak") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWGPoolRouterExcludesAdminAndUnmanagedInterfaces(t *testing.T) {
	r := NewWGPoolRouter(nil)
	r.detectIfaces = func(context.Context) []string {
		return []string{"wg-admin", "romy-wg0", "wg0", "romy-wg1", "romy-wg-sync"}
	}

	got := r.ActiveInterfaces(context.Background())
	if len(got) != 2 || got[0] != "romy-wg0" || got[1] != "romy-wg1" {
		t.Fatalf("outbound pool must contain only Romy-managed romy-wgN interfaces; got %v", got)
	}
	if IsManagedOutboundWireGuard("wg-admin") ||
		IsManagedOutboundWireGuard("wg0") ||
		IsManagedOutboundWireGuard("romy-wg-sync") ||
		IsManagedOutboundWireGuard("romy-wg100") {
		t.Fatal("non-pool or out-of-range interface was classified as an outbound route")
	}
}

func TestWGPoolRouterRoundRobinAndFailover(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("wg-ok"))
	}))
	defer srv.Close()
	srvAddr := strings.TrimPrefix(srv.URL, "http://")

	var mu sync.Mutex
	var dialedIfaces []string
	var dialedTargets []string

	r := NewWGPoolRouter(func(iface string) string { return "10.130.0.1" })
	r.detectIfaces = func(context.Context) []string { return []string{"romy-wg0", "romy-wg1"} }
	r.dialWG = func(ctx context.Context, ifaceName, tunnelDNS, network, targetAddr string) (net.Conn, error) {
		mu.Lock()
		dialedIfaces = append(dialedIfaces, ifaceName)
		dialedTargets = append(dialedTargets, targetAddr)
		mu.Unlock()
		// Simulate romy-wg0 failing on second round, romy-wg1 succeeding.
		if ifaceName == "romy-wg0" && strings.HasPrefix(targetAddr, "failover.example:") {
			return nil, errors.New("tunnel handshake stale")
		}
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srvAddr)
	}

	// 1. Round-robin across romy-wg0 and romy-wg1 using external hostnames.
	c := r.HTTPClient(5 * time.Second)
	for i := 0; i < 2; i++ {
		c.CloseIdleConnections()
		resp, err := c.Get("http://external-test.example/")
		if err != nil {
			t.Fatalf("request %d failed: %v", i, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if string(body) != "wg-ok" {
			t.Fatalf("unexpected body: %q", string(body))
		}
	}

	// 2. Failover when first picked route (romy-wg0) errors on 3rd dial.
	c2 := r.HTTPClient(5 * time.Second)
	resp, err := c2.Get("http://failover.example/")
	if err != nil {
		t.Fatalf("failover request failed: %v", err)
	}
	_ = resp.Body.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(dialedIfaces) != 4 {
		t.Fatalf("expected 4 WG dial attempts (wg0, wg1, wg0-fail, wg1-ok), got %v", dialedIfaces)
	}
	if dialedIfaces[0] != "romy-wg0" || dialedIfaces[1] != "romy-wg1" || dialedIfaces[2] != "romy-wg0" || dialedIfaces[3] != "romy-wg1" {
		t.Fatalf("unexpected round-robin/failover order: %v", dialedIfaces)
	}
	for _, tgt := range dialedTargets {
		if !strings.HasSuffix(tgt, ":80") || !strings.Contains(tgt, ".example") {
			t.Fatalf("expected raw hostname passed to WG dialer (no host DNS leak), got %q", tgt)
		}
	}
}

func TestWGPoolRouterLocalLoopbackBypassesWG(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("local-ok"))
	}))
	defer srv.Close()

	wgCalled := false
	r := NewWGPoolRouter(nil)
	r.detectIfaces = func(context.Context) []string { return nil }
	r.dialWG = func(ctx context.Context, ifaceName, tunnelDNS, network, targetAddr string) (net.Conn, error) {
		wgCalled = true
		return nil, errors.New("should not use WG for loopback")
	}

	c := r.HTTPClient(5 * time.Second)
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatalf("loopback request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "local-ok" {
		t.Fatalf("unexpected body: %q", string(body))
	}
	if wgCalled {
		t.Fatal("expected loopback traffic to bypass WG pool")
	}
}

func TestWGPoolProxyHTTPAndConnect(t *testing.T) {
	// Plain HTTP upstream
	httpUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("proxied-http"))
	}))
	defer httpUpstream.Close()
	httpAddr := strings.TrimPrefix(httpUpstream.URL, "http://")

	// TLS upstream for CONNECT test
	tlsUpstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("proxied-https"))
	}))
	defer tlsUpstream.Close()
	tlsAddr := strings.TrimPrefix(tlsUpstream.URL, "https://")

	var mu sync.Mutex
	var dialed []string

	r := NewWGPoolRouter(nil)
	r.detectIfaces = func(context.Context) []string { return []string{"romy-wg0"} }
	r.dialWG = func(ctx context.Context, ifaceName, tunnelDNS, network, targetAddr string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, ifaceName+"->"+targetAddr)
		mu.Unlock()
		var d net.Dialer
		if strings.HasSuffix(targetAddr, ":443") {
			return d.DialContext(ctx, "tcp", tlsAddr)
		}
		return d.DialContext(ctx, "tcp", httpAddr)
	}

	proxy, err := StartWGPoolProxy(r)
	if err != nil {
		t.Fatalf("StartWGPoolProxy: %v", err)
	}
	defer func() { _ = proxy.Close(context.Background()) }()

	proxyURL, err := url.Parse(proxy.URL())
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}

	// 1. Plain HTTP through proxy
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
		Timeout: 5 * time.Second,
	}
	resp, err := client.Get("http://plain.example/test")
	if err != nil {
		t.Fatalf("plain HTTP via WG proxy failed: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(b) != "proxied-http" {
		t.Fatalf("unexpected plain HTTP response: %q", string(b))
	}

	// 2. HTTPS CONNECT tunnel through proxy
	resp2, err := client.Get("https://secure.example/test")
	if err != nil {
		t.Fatalf("HTTPS CONNECT via WG proxy failed: %v", err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(b2) != "proxied-https" {
		t.Fatalf("unexpected HTTPS response: %q", string(b2))
	}

	mu.Lock()
	if len(dialed) != 2 {
		t.Fatalf("expected 2 WG dials (HTTP + CONNECT), got %v", dialed)
	}
	if dialed[0] != "romy-wg0->plain.example:80" || dialed[1] != "romy-wg0->secure.example:443" {
		t.Fatalf("unexpected WG dial trace: %v", dialed)
	}
	mu.Unlock()

	// 3. Fail-closed when tunnels drop
	r.detectIfaces = func(context.Context) []string { return nil }
	r.invalidateCache()
	resp3, err := client.Get("http://down.example/test")
	if err == nil && resp3.StatusCode != http.StatusServiceUnavailable {
		_ = resp3.Body.Close()
		t.Fatalf("expected 503 fail-closed when tunnels are down, got %d", resp3.StatusCode)
	}
	if resp3 != nil {
		_ = resp3.Body.Close()
	}

	// 4. EnvMap sanity check
	env := proxy.EnvMap()
	if env["HTTPS_PROXY"] != proxy.URL() || env["HTTP_PROXY"] != proxy.URL() || !strings.Contains(env["NO_PROXY"], "127.0.0.1") {
		t.Fatalf("unexpected EnvMap: %+v", env)
	}
}

func TestMergeEnvReplacesProxyKeys(t *testing.T) {
	base := []string{"PATH=/usr/bin", "HTTPS_PROXY=http://old:1234", "HOME=/tmp"}
	merged := MergeEnv(base, map[string]string{"HTTPS_PROXY": "http://127.0.0.1:9999", "HTTP_PROXY": "http://127.0.0.1:9999"})
	countHTTPS := 0
	foundNew := false
	for _, entry := range merged {
		if strings.HasPrefix(entry, "HTTPS_PROXY=") {
			countHTTPS++
			if entry == "HTTPS_PROXY=http://127.0.0.1:9999" {
				foundNew = true
			}
		}
	}
	if countHTTPS != 1 || !foundNew {
		t.Fatalf("expected single replaced HTTPS_PROXY, got %v", merged)
	}
}
