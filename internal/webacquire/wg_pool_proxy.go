package webacquire

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const defaultNoProxyList = "localhost,127.0.0.1,::1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"

// WGPoolProxyStatus describes Romy Core's loopback outbound WireGuard-pool proxy.
type WGPoolProxyStatus struct {
	Active         bool     `json:"active"`
	ListenAddr     string   `json:"listen_addr,omitempty"`
	Mode           string   `json:"mode"`
	ActiveWGCount  int      `json:"active_wg_count"`
	ActiveWGIfaces []string `json:"active_wg_ifaces,omitempty"`
}

// WGPoolRouter routes all external outbound TCP/HTTP connections round-robin
// through Romy's active split-tunnel WireGuard interfaces (romy-wg0..N) with
// in-tunnel DNS resolution and strict fail-closed leak protection.
// Loopback and private LAN addresses bypass the tunnel so local compute pipes
// (127.0.0.1:11434/11435/11436/8188) and LAN peers remain directly reachable.
type WGPoolRouter struct {
	dnsLookup    func(iface string) string
	dialWG       func(ctx context.Context, ifaceName, tunnelDNS, network, targetAddr string) (net.Conn, error)
	detectIfaces func(ctx context.Context) []string

	localDialer *net.Dialer

	mu           sync.Mutex
	cachedIfaces []string
	cachedAt     time.Time

	counter atomic.Uint64
}

// NewWGPoolRouter creates a fail-closed split-tunnel WireGuard pool router.
// dnsLookup may be nil; when provided it returns the saved in-tunnel DNS server
// for a given WireGuard interface name.
func NewWGPoolRouter(dnsLookup func(iface string) string) *WGPoolRouter {
	return &WGPoolRouter{
		dnsLookup: dnsLookup,
		dialWG:    dialViaWireGuardInterface,
		detectIfaces: func(ctx context.Context) []string {
			cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			st := DetectHostWireGuard(cctx)
			var ifaces []string
			for _, item := range st.Interfaces {
				if IsManagedOutboundWireGuard(item.Name) && item.IsWireGuard &&
					item.Up && !item.IsDefaultRoute && len(item.Addresses) > 0 {
					ifaces = append(ifaces, item.Name)
				}
			}
			return ifaces
		},
		localDialer: &net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		},
	}
}

// ActiveInterfaces returns the currently active split-tunnel WireGuard
// interfaces (cached briefly to avoid shelling out on every TCP connection).
func (r *WGPoolRouter) ActiveInterfaces(ctx context.Context) []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if time.Since(r.cachedAt) < 3*time.Second && len(r.cachedIfaces) > 0 {
		out := append([]string(nil), r.cachedIfaces...)
		r.mu.Unlock()
		return out
	}
	r.mu.Unlock()

	detected := r.detectIfaces(ctx)
	// Enforce the ownership boundary even when a custom detector is injected:
	// only Romy's explicitly managed outbound pool interfaces may carry
	// Internet egress. In particular, wg-admin is an inbound administration
	// path and must never be selected as an outbound VPN route.
	ifaces := make([]string, 0, len(detected))
	seen := make(map[string]bool, len(detected))
	for _, name := range detected {
		if IsManagedOutboundWireGuard(name) && !seen[name] {
			ifaces = append(ifaces, name)
			seen[name] = true
		}
	}
	r.mu.Lock()
	r.cachedIfaces = append([]string(nil), ifaces...)
	r.cachedAt = time.Now()
	r.mu.Unlock()
	return ifaces
}

func (r *WGPoolRouter) invalidateCache() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.cachedAt = time.Time{}
	r.mu.Unlock()
}

// IsLocalOrLANURL reports whether rawURL targets a loopback or private LAN
// address (never resolves external hostnames).
func IsLocalOrLANURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil || u.Host == "" {
		return false
	}
	return isLocalOrLANAddr(u.Host)
}

// isLocalOrLANAddr returns true ONLY for loopback hostnames/IPs and private
// RFC1918/ULA/link-local IP literals. External domain names ALWAYS return false
// so DNS resolution never touches the host workstation's /etc/resolv.conf.
func isLocalOrLANAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = strings.TrimSpace(addr)
	}
	host = strings.Trim(host, "[]")
	low := strings.ToLower(strings.TrimSpace(host))
	if low == "" {
		return false
	}
	if low == "localhost" || strings.HasSuffix(low, ".localhost") {
		return true
	}
	ip := net.ParseIP(low)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
}

// DialContext dials local/LAN endpoints directly and routes all external
// internet connections strictly round-robin through active split-tunnel
// WireGuard interfaces, failing closed if no tunnel is UP.
func (r *WGPoolRouter) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if isLocalOrLANAddr(addr) {
		return r.localDialer.DialContext(ctx, network, addr)
	}
	if r == nil {
		return nil, errors.New("WireGuard pool router is not initialized — refusing to leak outbound traffic directly")
	}

	ifaces := r.ActiveInterfaces(ctx)
	if len(ifaces) == 0 {
		return nil, errors.New("no active split-tunnel WireGuard interfaces detected — refusing to leak outbound traffic directly")
	}

	start := int(r.counter.Add(1)-1) % len(ifaces)
	var lastErr error
	for i := 0; i < len(ifaces); i++ {
		iface := ifaces[(start+i)%len(ifaces)]
		dns := ""
		if r.dnsLookup != nil {
			dns = strings.TrimSpace(r.dnsLookup(iface))
		}
		conn, err := r.dialWG(ctx, iface, dns, network, addr)
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	// Refresh cache on failure in case a tunnel just went down or changed.
	r.invalidateCache()
	if lastErr != nil {
		return nil, fmt.Errorf("WireGuard pool dial failed across %d route(s) (fail-closed): %w", len(ifaces), lastErr)
	}
	return nil, errors.New("all WireGuard interfaces in split-tunnel pool failed — refusing to leak outbound traffic directly")
}

// HTTPClient returns an *http.Client whose external requests always traverse
// the split-tunnel WireGuard pool (failing closed if all tunnels are down).
// Pass timeout == 0 for unbounded large model/weight downloads.
func (r *WGPoolRouter) HTTPClient(timeout time.Duration) *http.Client {
	tr := &http.Transport{
		DialContext:           r.DialContext,
		Proxy:                 nil,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       45 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
}

// WGPoolProxy is a loopback-only (127.0.0.1:<ephemeral>) HTTP/HTTPS CONNECT
// forward proxy backed strictly by WGPoolRouter so child processes spawned by
// Romy Core (managed Ollama pulls, git, pip, yt-dlp, ffmpeg, Python downloaders)
// route all outbound internet traffic and DNS strictly through the WG pool.
type WGPoolProxy struct {
	router   *WGPoolRouter
	listener net.Listener
	server   *http.Server
	tr       *http.Transport
	addr     string
}

// StartWGPoolProxy binds a loopback-only HTTP/CONNECT forward proxy backed by
// router. Call Close() during service shutdown.
func StartWGPoolProxy(router *WGPoolRouter) (*WGPoolProxy, error) {
	if router == nil {
		router = NewWGPoolRouter(nil)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen loopback WG pool proxy: %w", err)
	}
	tr := &http.Transport{
		DialContext:           router.DialContext,
		Proxy:                 nil,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       45 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	p := &WGPoolProxy{
		router:   router,
		listener: ln,
		tr:       tr,
		addr:     ln.Addr().String(),
	}
	p.server = &http.Server{
		Handler:           http.HandlerFunc(p.serveHTTP),
		ReadHeaderTimeout: 15 * time.Second,
	}
	go func() {
		_ = p.server.Serve(ln)
	}()
	return p, nil
}

// Router returns the underlying WGPoolRouter.
func (p *WGPoolProxy) Router() *WGPoolRouter {
	if p == nil {
		return nil
	}
	return p.router
}

// Addr returns the loopback host:port (e.g. "127.0.0.1:41234").
func (p *WGPoolProxy) Addr() string {
	if p == nil {
		return ""
	}
	return p.addr
}

// URL returns the full HTTP proxy URL (e.g. "http://127.0.0.1:41234").
func (p *WGPoolProxy) URL() string {
	if p == nil || p.addr == "" {
		return ""
	}
	return "http://" + p.addr
}

// EnvMap returns standard proxy environment variables pointing at this loopback
// WG pool proxy while keeping loopback and private LAN traffic direct.
func (p *WGPoolProxy) EnvMap() map[string]string {
	u := p.URL()
	if u == "" {
		return nil
	}
	return map[string]string{
		"HTTP_PROXY":  u,
		"HTTPS_PROXY": u,
		"http_proxy":  u,
		"https_proxy": u,
		"NO_PROXY":    defaultNoProxyList,
		"no_proxy":    defaultNoProxyList,
	}
}

// Status reports live status of the loopback outbound WG pool proxy.
func (p *WGPoolProxy) Status(ctx context.Context) WGPoolProxyStatus {
	if p == nil || p.addr == "" {
		return WGPoolProxyStatus{
			Active: false,
			Mode:   "inactive",
		}
	}
	ifaces := p.router.ActiveInterfaces(ctx)
	return WGPoolProxyStatus{
		Active:         true,
		ListenAddr:     p.addr,
		Mode:           "wg-pool:auto (fail-closed)",
		ActiveWGCount:  len(ifaces),
		ActiveWGIfaces: ifaces,
	}
}

// Close shuts down the loopback WG pool proxy listener cleanly.
func (p *WGPoolProxy) Close(ctx context.Context) error {
	if p == nil || p.server == nil {
		return nil
	}
	p.tr.CloseIdleConnections()
	return p.server.Shutdown(ctx)
}

func (p *WGPoolProxy) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	p.handlePlainHTTP(w, r)
}

func (p *WGPoolProxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.Host)
	if target == "" {
		http.Error(w, "CONNECT target host is required", http.StatusBadRequest)
		return
	}
	if _, _, err := net.SplitHostPort(target); err != nil {
		target = net.JoinHostPort(target, "443")
	}
	upstream, err := p.router.DialContext(r.Context(), "tcp", target)
	if err != nil {
		http.Error(w, "Romy WG pool proxy (fail-closed): "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "proxy connection hijacking unsupported", http.StatusInternalServerError)
		return
	}
	clientConn, bufRW, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	_, _ = io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n")

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		// Drain any bytes already buffered by net/http's bufio.Reader before copying.
		if bufRW != nil && bufRW.Reader.Buffered() > 0 {
			_, _ = io.CopyN(upstream, bufRW.Reader, int64(bufRW.Reader.Buffered()))
		}
		_, _ = io.Copy(upstream, clientConn)
		if tc, ok := upstream.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(clientConn, upstream)
		if tc, ok := clientConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	wg.Wait()
	_ = upstream.Close()
	_ = clientConn.Close()
}

var hopByHopHeaders = []string{
	"Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Proxy-Connection",
	"Te",
	"Trailers",
	"Transfer-Encoding",
	"Upgrade",
}

func (p *WGPoolProxy) handlePlainHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL == nil || (r.URL.Scheme != "http" && r.URL.Scheme != "https") {
		http.Error(w, "Romy WG pool proxy accepts absolute http(s) proxy requests or CONNECT tunnels", http.StatusBadRequest)
		return
	}
	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	for _, h := range hopByHopHeaders {
		outReq.Header.Del(h)
	}
	resp, err := p.tr.RoundTrip(outReq)
	if err != nil {
		http.Error(w, "Romy WG pool proxy (fail-closed): "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()

	for _, h := range hopByHopHeaders {
		resp.Header.Del(h)
	}
	dst := w.Header()
	for k, vals := range resp.Header {
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// MergeEnv merges key/value overrides onto a base KEY=VALUE environment slice
// (or os.Environ() when base is nil) without duplicate keys.
func MergeEnv(base []string, overrides map[string]string) []string {
	if len(overrides) == 0 {
		if base != nil {
			return append([]string(nil), base...)
		}
		return os.Environ()
	}
	src := base
	if src == nil {
		src = os.Environ()
	}
	out := make([]string, 0, len(src)+len(overrides))
	for _, entry := range src {
		k := entry
		if idx := strings.IndexByte(entry, '='); idx >= 0 {
			k = entry[:idx]
		}
		if _, replaced := overrides[k]; replaced {
			continue
		}
		out = append(out, entry)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

// ApplyProxyEnv attaches proxyEnv overrides to cmd.Env cleanly (preserving the
// current process environment when cmd.Env is nil).
func ApplyProxyEnv(cmd *exec.Cmd, proxyEnv map[string]string) {
	if cmd == nil || len(proxyEnv) == 0 {
		return
	}
	cmd.Env = MergeEnv(cmd.Env, proxyEnv)
}
