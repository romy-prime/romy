package provision

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"romy/internal/webacquire"
)

func TestSyncWireGuardConnectAllWithEmptyStagingStartsInstalledPool(t *testing.T) {
	staging := filepath.Join(t.TempDir(), "staging")
	target := filepath.Join(t.TempDir(), "wireguard")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	raw := `[Interface]
PrivateKey = SAMPLE_PRIV_KEY=
Address = 10.130.1.5/32
DNS = 10.130.1.1

[Peer]
PublicKey = SAMPLE_PUB_KEY=
AllowedIPs = 0.0.0.0/0
Endpoint = nl.hideservers.net:51820
`
	converted, err := webacquire.ConvertToRomySplitTunnelConfig(webacquire.SplitTunnelConvertRequest{
		RawConfig: raw,
		InterfaceName: "romy-wg0",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range []string{"romy-wg0", "romy-wg5"} {
		if err := os.WriteFile(filepath.Join(target, iface+".conf"), []byte(converted.ConfigText), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rep := SyncWireGuard(context.Background(), SyncWireGuardOptions{
		StagingDir: staging,
		TargetDir: target,
		ConnectAll: true,
		SkipWGQuick: true,
	})
	if !rep.OK {
		t.Fatalf("expected clean ConnectAll report, got %+v", rep)
	}
	if len(rep.Activated) != 2 || rep.Activated[0] != "romy-wg0" || rep.Activated[1] != "romy-wg5" {
		t.Fatalf("expected both installed managed routes to activate, got %+v", rep.Activated)
	}
}

func TestSyncWireGuardValidatesReplacesAndCleansStaging(t *testing.T) {
	root := t.TempDir()
	staging := filepath.Join(root, "wireguard-staging")
	target := filepath.Join(root, "etc-wireguard")
	statusFile := filepath.Join(root, "wireguard-sync-status.json")

	if err := os.MkdirAll(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}

	// Pre-populate an old managed romy-wg5.conf AND a user's unrelated wg0.conf!
	if err := os.WriteFile(filepath.Join(target, "romy-wg5.conf"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "wg0.conf"), []byte("user-owned"), 0o600); err != nil {
		t.Fatal(err)
	}

	raw := `[Interface]
PrivateKey = SAMPLE_PRIV_KEY=
Address = 10.130.1.5/32
DNS = 10.130.1.1

[Peer]
PublicKey = SAMPLE_PUB_KEY=
AllowedIPs = 0.0.0.0/0
Endpoint = nl.hideservers.net:51820
`
	conv, err := webacquire.ConvertToRomySplitTunnelConfig(webacquire.SplitTunnelConvertRequest{
		RawConfig:     raw,
		InterfaceName: "romy-wg0",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Stage valid romy-wg0.conf, replace.flag, AND an unsafe raw romy-wg1.conf (with DNS=).
	if err := os.WriteFile(filepath.Join(staging, "romy-wg0.conf"), []byte(conv.ConfigText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, "romy-wg1.conf"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, "replace.flag"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	rep := SyncWireGuard(context.Background(), SyncWireGuardOptions{
		StagingDir:  staging,
		TargetDir:   target,
		StatusFile:  statusFile,
		SkipWGQuick: true,
	})

	if len(rep.Activated) != 1 || rep.Activated[0] != "romy-wg0" {
		t.Fatalf("expected romy-wg0 activated, got: %+v", rep)
	}
	if len(rep.Removed) != 1 || rep.Removed[0] != "romy-wg5" {
		t.Fatalf("expected stale romy-wg5 removed, got: %+v", rep)
	}
	if len(rep.Errors) != 1 {
		t.Fatalf("expected unsafe romy-wg1 rejected with 1 error, got: %+v", rep.Errors)
	}
	// Staging dir must be completely scrubbed!
	left, _ := os.ReadDir(staging)
	if len(left) != 0 {
		t.Fatalf("expected staging dir to be completely scrubbed, left: %v", left)
	}
	// User's unrelated wg0.conf must NEVER be touched!
	if _, err := os.Stat(filepath.Join(target, "wg0.conf")); err != nil {
		t.Fatalf("user-owned wg0.conf must never be removed: %v", err)
	}
	// Unsafe romy-wg1.conf must NOT be installed!
	if _, err := os.Stat(filepath.Join(target, "romy-wg1.conf")); !os.IsNotExist(err) {
		t.Fatalf("unsafe romy-wg1.conf must not be installed")
	}
	// Valid romy-wg0.conf MUST be installed with 0600 permissions!
	info, err := os.Stat(filepath.Join(target, "romy-wg0.conf"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected romy-wg0.conf installed with mode 0600, err=%v mode=%v", err, info)
	}

	// Now test connect-all.req against the already-installed /etc/wireguard/romy-wg0.conf (no re-import!).
	if err := os.WriteFile(filepath.Join(staging, "connect-all.req"), []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep2 := SyncWireGuard(context.Background(), SyncWireGuardOptions{
		StagingDir:  staging,
		TargetDir:   target,
		StatusFile:  statusFile,
		SkipWGQuick: true,
	})
	if !rep2.OK || len(rep2.Activated) != 1 || rep2.Activated[0] != "romy-wg0" {
		t.Fatalf("expected connect-all.req to activate existing romy-wg0, got: %+v", rep2)
	}
	left2, _ := os.ReadDir(staging)
	if len(left2) != 0 {
		t.Fatalf("expected connect-all.req to be scrubbed after sync, left: %v", left2)
	}
}
