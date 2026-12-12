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
