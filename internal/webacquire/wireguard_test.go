package webacquire

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"romy/internal/credentials"
)

func TestWireGuardInterfaceFailClosedWhenMissing(t *testing.T) {
	prof := &credentials.ResolvedProfile{
		ProfileSummary: credentials.ProfileSummary{
			ID:       "hide-wg",
			Name:     "hide.me WireGuard",
			Provider: "hide.me",
			Kind:     credentials.KindWireGuardIface,
			Endpoint: "wg_nonexistent9",
		},
	}
	_, _, err := BuildHTTPClient(prof, 5*time.Second)
	if err == nil {
		t.Fatalf("expected fail-closed error for missing WireGuard interface")
	}
	if !strings.Contains(err.Error(), "refusing to leak traffic directly") {
		t.Fatalf("expected explicit fail-closed message, got: %v", err)
	}
}

func TestWireGuardInterfacePinnedLocalAddrDialWorksUnprivileged(t *testing.T) {
	// Exercise the exact unprivileged LocalAddr + best-effort SO_BINDTODEVICE path
	// using the host's loopback interface ("lo") against a local httptest server.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("wg-pinned-ok"))
	}))
	defer srv.Close()

	prof := &credentials.ResolvedProfile{
		ProfileSummary: credentials.ProfileSummary{
			ID:       "test-lo",
			Name:     "Loopback Interface Bind",
			Provider: "host-wireguard",
			Kind:     credentials.KindWireGuardIface,
			Endpoint: "lo",
		},
	}
	client, label, err := BuildHTTPClient(prof, 5*time.Second)
	if err != nil {
		t.Fatalf("BuildHTTPClient(lo) failed: %v", err)
	}
	if !strings.HasPrefix(label, "wireguard:lo (") {
		t.Fatalf("unexpected transport label: %q", label)
	}

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("HTTP request pinned to interface lo failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
}

func TestDetectHostWireGuardRunsCleanly(t *testing.T) {
	st := DetectHostWireGuard(context.Background())
	if st.Hint == "" {
		t.Fatalf("expected non-empty status hint from DetectHostWireGuard")
	}
}

func TestConvertToRomySplitTunnelConfigEnforcesWorkstationIsolation(t *testing.T) {
	sample := `[Interface]
PrivateKey = TEST_PRIVATE_KEY_BASE64_SAMPLE=
Address = 10.130.42.7/32, fd00:1234::7/128
DNS = 10.130.42.1, 1.1.1.1

[Peer]
PublicKey = TEST_PUBLIC_KEY_BASE64_SAMPLE=
PresharedKey = TEST_PSK_BASE64_SAMPLE=
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = nl.hideservers.net:51820
`
	res, err := ConvertToRomySplitTunnelConfig(SplitTunnelConvertRequest{
		RawConfig: sample,
	})
	if err != nil {
		t.Fatalf("ConvertToRomySplitTunnelConfig failed: %v", err)
	}
	if res.InterfaceName != "romy-wg0" || res.RoutingTable != 51820 {
		t.Fatalf("unexpected metadata: %+v", res)
	}
	if res.PrimaryDNS != "10.130.42.1" || len(res.ExtractedDNS) != 2 {
		t.Fatalf("expected extracted DNS 10.130.42.1, got: %+v", res.ExtractedDNS)
	}
	// Host /etc/resolv.conf must NEVER be modified by wg-quick!
	if strings.Contains(res.ConfigText, "\nDNS =") {
		t.Fatalf("output wg-quick config must strip DNS line! got:\n%s", res.ConfigText)
	}
	for _, mustContain := range []string{
		"Table = 51820",
		"PostUp = sysctl -qw net.ipv4.conf.%i.rp_filter=2",
		"PostUp = ip -4 rule add from 10.130.42.7/32 lookup 51820 priority 10010",
		"PreDown = ip -4 rule del from 10.130.42.7/32 lookup 51820 priority 10010",
		"PostUp = ip -6 rule add from fd00:1234::7/128 lookup 51820 priority 10010",
		"PreDown = ip -6 rule del from fd00:1234::7/128 lookup 51820 priority 10010",
		"PersistentKeepalive = 25",
		"PrivateKey = TEST_PRIVATE_KEY_BASE64_SAMPLE=",
		"PresharedKey = TEST_PSK_BASE64_SAMPLE=",
	} {
		if !strings.Contains(res.ConfigText, mustContain) {
			t.Fatalf("expected %q in converted config:\n%s", mustContain, res.ConfigText)
		}
	}

	// Verify romy-wg3 auto-assigns non-colliding table 51823 and priority 10013.
	res3, err := ConvertToRomySplitTunnelConfig(SplitTunnelConvertRequest{
		RawConfig:     sample,
		InterfaceName: "romy-wg3",
	})
	if err != nil {
		t.Fatalf("ConvertToRomySplitTunnelConfig(romy-wg3) failed: %v", err)
	}
	if res3.RoutingTable != 51823 || !strings.Contains(res3.ConfigText, "lookup 51823 priority 10013") {
		t.Fatalf("expected non-colliding table 51823 / priority 10013, got table=%d:\n%s", res3.RoutingTable, res3.ConfigText)
	}
	if err := ValidateSplitTunnelConfig(res3.ConfigText); err != nil {
		t.Fatalf("expected converted config to pass ValidateSplitTunnelConfig: %v", err)
	}
	// Raw unmodified config (with DNS= and without Table=5182x) MUST be rejected!
	if err := ValidateSplitTunnelConfig(sample); err == nil {
		t.Fatalf("expected raw non-split-tunnel config to be rejected by ValidateSplitTunnelConfig")
	}
}
