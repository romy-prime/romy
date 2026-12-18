package app

import "testing"

func TestParseAdminWireGuardStatusOmitsPrivateKey(t *testing.T) {
	status := AdminWireGuardStatus{Peers: []AdminWireGuardPeer{}}
	parsed := parseAdminWireGuardStatus(status, `interface: wg-admin
  public key: server-public
  private key: (hidden)
  listening port: 51820
peer: laptop-public
  endpoint: 203.0.113.10:47469
  allowed ips: 10.77.0.2/32
  latest handshake: 11 seconds ago
  transfer: 732 B received, 28.26 KiB sent
  persistent keepalive: every 25 seconds
`)
	if !parsed.DetailsAvailable || parsed.PublicKey != "server-public" || parsed.ListenPort != 51820 {
		t.Fatalf("unexpected interface details: %+v", parsed)
	}
	if len(parsed.Peers) != 1 || parsed.Peers[0].PublicKey != "laptop-public" ||
		parsed.Peers[0].AllowedIPs != "10.77.0.2/32" {
		t.Fatalf("unexpected peer details: %+v", parsed.Peers)
	}
}
