// Package credentials provides a provider-neutral encrypted credential store
// for Romy Core (for example, hide.me or other SOCKS5/HTTP VPN proxy accounts
// and external Knowledge Library client tokens). Secrets are never written to
// plain .conf files, config.json, or logs, and are never returned in plaintext
// over read APIs.
package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	KindSOCKS5Proxy    = "socks5_proxy"
	KindHTTPProxy      = "http_proxy"
	KindWireGuardIface = "wireguard_iface"
	KindBearerToken    = "bearer_token"
)

// ProfileInput creates or updates one stored credential profile.
type ProfileInput struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Provider  string `json:"provider,omitempty"`   // e.g. hide.me, custom
	Kind      string `json:"kind"`                 // wireguard_iface, socks5_proxy, http_proxy, bearer_token
	Endpoint  string `json:"endpoint,omitempty"`   // e.g. romy-wg0, socks.hide.me:1080
	TunnelDNS string `json:"tunnel_dns,omitempty"` // optional in-tunnel DNS server (e.g. 10.130.0.1) for wireguard_iface
	Username  string `json:"username,omitempty"`
	Secret    string `json:"secret,omitempty"` // password or API token (never echoed back!)
	Notes     string `json:"notes,omitempty"`
}

// ProfileSummary is the strictly redacted view returned by list/status APIs.
type ProfileSummary struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Provider       string    `json:"provider"`
	Kind           string    `json:"kind"`
	Endpoint       string    `json:"endpoint,omitempty"`
	TunnelDNS      string    `json:"tunnel_dns,omitempty"`
	Username       string    `json:"username,omitempty"`
	HasSecret      bool      `json:"has_secret"`
	StorageBackend string    `json:"storage_backend"`
	Notes          string    `json:"notes,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// ResolvedProfile is returned strictly inside Core to establish outbound connections.
type ResolvedProfile struct {
	ProfileSummary
	Secret string
}

type storedRecord struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Provider  string    `json:"provider"`
	Kind      string    `json:"kind"`
	Endpoint  string    `json:"endpoint,omitempty"`
	TunnelDNS string    `json:"tunnel_dns,omitempty"`
	Username  string    `json:"username,omitempty"`
	Secret    string    `json:"secret,omitempty"`
	Notes     string    `json:"notes,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type vaultEnvelope struct {
	Version    int    `json:"version"`
	Cipher     string `json:"cipher"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

// Store persists credentials encrypted at rest using AES-256-GCM (0600 file
// permissions) with a dedicated local vault key file. When dir == "", operates
// purely in memory (ideal for unit tests).
type Store struct {
	mu        sync.RWMutex
	vaultPath string
	keyPath   string
	key       []byte
	backend   string
	records   map[string]storedRecord
}

func Open(dir string) (*Store, error) {
	s := &Store{
		records: map[string]storedRecord{},
	}
	if strings.TrimSpace(dir) == "" {
		key := make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, key); err != nil {
			return nil, err
		}
		s.key = key
		s.backend = "ephemeral-memory-aes256gcm"
		return s, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create credentials directory: %w", err)
	}
	s.vaultPath = filepath.Join(dir, "credentials.vault")
	s.keyPath = filepath.Join(dir, ".credentials.key")
	s.backend = "encrypted-local-vault-aes256gcm"

	key, err := loadOrCreateKey(s.keyPath)
	if err != nil {
		return nil, err
	}
	s.key = key
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

func loadOrCreateKey(path string) ([]byte, error) {
	if raw, err := os.ReadFile(path); err == nil {
		decoded, dErr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if dErr == nil && len(decoded) == 32 {
			return decoded, nil
		}
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate vault key: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(key) + "\n"
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(encoded), 0o600); err != nil {
		return nil, fmt.Errorf("write vault key: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return nil, fmt.Errorf("persist vault key: %w", err)
	}
	return key, nil
}

func (s *Store) loadLocked() error {
	if s.vaultPath == "" {
		return nil
	}
	raw, err := os.ReadFile(s.vaultPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read credential vault: %w", err)
	}
	var env vaultEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("decode credential vault envelope: %w", err)
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return fmt.Errorf("decode vault nonce: %w", err)
	}
	ct, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return fmt.Errorf("decode vault ciphertext: %w", err)
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return fmt.Errorf("decrypt credential vault: %w", err)
	}
	var records map[string]storedRecord
	if err := json.Unmarshal(plain, &records); err != nil {
		return fmt.Errorf("unmarshal credential records: %w", err)
	}
	if records == nil {
		records = map[string]storedRecord{}
	}
	s.records = records
	return nil
}

func (s *Store) saveLocked() error {
	if s.vaultPath == "" {
		return nil
	}
	plain, err := json.Marshal(s.records)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	ct := gcm.Seal(nil, nonce, plain, nil)
	env := vaultEnvelope{
		Version:    1,
		Cipher:     "aes-256-gcm",
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
	}
	out, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.vaultPath + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return fmt.Errorf("write credential vault: %w", err)
	}
	return os.Rename(tmp, s.vaultPath)
}

func normalizeID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
			lastDash = false
		} else if r == '-' || r == ' ' || r == '.' {
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// Put stores or updates a credential profile encrypted at rest, returning only
// the redacted ProfileSummary (never the secret).
func (s *Store) Put(in ProfileInput) (ProfileSummary, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return ProfileSummary{}, errors.New("credential profile name is required")
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	switch kind {
	case KindSOCKS5Proxy, KindHTTPProxy, KindWireGuardIface, KindBearerToken:
	default:
		return ProfileSummary{}, fmt.Errorf("unsupported credential kind %q (expected wireguard_iface, socks5_proxy, http_proxy, or bearer_token)", in.Kind)
	}
	if (kind == KindSOCKS5Proxy || kind == KindHTTPProxy) && strings.TrimSpace(in.Endpoint) == "" {
		return ProfileSummary{}, errors.New("proxy endpoint (host:port or URL) is required")
	}
	if kind == KindWireGuardIface {
		iface := strings.TrimSpace(in.Endpoint)
		if iface == "" || len(iface) > 15 {
			return ProfileSummary{}, errors.New("WireGuard interface name is required (e.g. wg0 or hide0, max 15 chars)")
		}
		for _, r := range iface {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
				return ProfileSummary{}, fmt.Errorf("invalid WireGuard interface name %q", iface)
			}
		}
	}
	id := normalizeID(in.ID)
	if id == "" {
		id = normalizeID(name)
	}
	if id == "" {
		return ProfileSummary{}, errors.New("invalid credential profile id")
	}
	provider := strings.TrimSpace(in.Provider)
	if provider == "" {
		provider = "custom"
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	prev, exists := s.records[id]
	secret := in.Secret
	// Allow updating metadata without wiping an already-saved secret if Secret is omitted.
	if secret == "" && exists {
		secret = prev.Secret
	}
	rec := storedRecord{
		ID:        id,
		Name:      name,
		Provider:  provider,
		Kind:      kind,
		Endpoint:  strings.TrimSpace(in.Endpoint),
		TunnelDNS: strings.TrimSpace(in.TunnelDNS),
		Username:  strings.TrimSpace(in.Username),
		Secret:    secret,
		Notes:     strings.TrimSpace(in.Notes),
		UpdatedAt: time.Now().UTC(),
	}
	s.records[id] = rec
	if err := s.saveLocked(); err != nil {
		return ProfileSummary{}, err
	}
	return s.toSummary(rec), nil
}

// List returns redacted metadata for all stored credential profiles.
func (s *Store) List() []ProfileSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ProfileSummary, 0, len(s.records))
	for _, r := range s.records {
		out = append(out, s.toSummary(r))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

// Resolve fetches the decrypted credential strictly inside Core for outbound transport.
func (s *Store) Resolve(id string) (ResolvedProfile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.records[strings.TrimSpace(id)]
	if !ok {
		return ResolvedProfile{}, false
	}
	return ResolvedProfile{
		ProfileSummary: s.toSummary(rec),
		Secret:         rec.Secret,
	}, true
}

// Delete removes a stored credential profile cleanly.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	id = strings.TrimSpace(id)
	if _, ok := s.records[id]; !ok {
		return fmt.Errorf("credential profile %q not found", id)
	}
	delete(s.records, id)
	return s.saveLocked()
}

func (s *Store) toSummary(r storedRecord) ProfileSummary {
	return ProfileSummary{
		ID:             r.ID,
		Name:           r.Name,
		Provider:       r.Provider,
		Kind:           r.Kind,
		Endpoint:       r.Endpoint,
		TunnelDNS:      r.TunnelDNS,
		Username:       r.Username,
		HasSecret:      r.Secret != "",
		StorageBackend: s.backend,
		Notes:          r.Notes,
		UpdatedAt:      r.UpdatedAt,
	}
}
