package credentials

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncryptedCredentialVaultRoundTripAndRedaction(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	summary, err := store.Put(ProfileInput{
		Name:     "hide.me SOCKS5",
		Provider: "hide.me",
		Kind:     KindSOCKS5Proxy,
		Endpoint: "socks.hide.me:1080",
		Username: "myuser",
		Secret:   "super-secret-pass-123",
		Notes:    "Polite KB crawl VPN proxy",
	})
	if err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	if summary.ID != "hide-me-socks5" || !summary.HasSecret {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	// Verify the vault file on disk is strictly encrypted and contains NO plaintext secret!
	rawVault, err := os.ReadFile(filepath.Join(dir, "credentials.vault"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawVault), "super-secret-pass-123") || strings.Contains(string(rawVault), "myuser") {
		t.Fatalf("vault file leaked plaintext credentials!")
	}

	// Re-open from disk and confirm decryption works cleanly.
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	resolved, ok := reopened.Resolve(summary.ID)
	if !ok || resolved.Secret != "super-secret-pass-123" || resolved.Username != "myuser" {
		t.Fatalf("Resolve mismatch after reopen: ok=%v resolved=%+v", ok, resolved)
	}

	// Updating notes without re-sending secret preserves existing secret.
	if _, err := reopened.Put(ProfileInput{
		ID:       summary.ID,
		Name:     "hide.me SOCKS5",
		Provider: "hide.me",
		Kind:     KindSOCKS5Proxy,
		Endpoint: "socks.hide.me:1080",
		Username: "myuser",
		Notes:    "Updated note",
	}); err != nil {
		t.Fatal(err)
	}
	resolved2, _ := reopened.Resolve(summary.ID)
	if resolved2.Secret != "super-secret-pass-123" || resolved2.Notes != "Updated note" {
		t.Fatalf("secret was not preserved on metadata update: %+v", resolved2)
	}

	// Host WireGuard interface profile (e.g. hide.me wg0).
	wgSummary, err := reopened.Put(ProfileInput{
		Name:     "hide.me WireGuard",
		Provider: "hide.me",
		Kind:     KindWireGuardIface,
		Endpoint: "wg0",
		Notes:    "NL static WireGuard tunnel",
	})
	if err != nil {
		t.Fatalf("Put wireguard_iface failed: %v", err)
	}
	if wgSummary.Kind != KindWireGuardIface || wgSummary.Endpoint != "wg0" {
		t.Fatalf("unexpected wireguard summary: %+v", wgSummary)
	}
}
