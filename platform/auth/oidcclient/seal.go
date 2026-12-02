package oidcclient

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Sealer authenticates and encrypts small JSON values for cookies with
// AES-256-GCM. The key is derived from the operator secret with HKDF-SHA256
// and a purpose label, so a value sealed for one purpose (a login flow) can
// never be opened as another (a session), and the browser can neither read nor
// forge either.
type Sealer struct {
	aead    cipher.AEAD
	purpose string
}

const MinSecretBytes = 32

func NewSealer(secret, purpose string) (*Sealer, error) {
	if len([]byte(secret)) < MinSecretBytes || purpose == "" {
		return nil, errors.New("session secret must contain at least 32 bytes")
	}
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "launchpad/oidc-browser/"+purpose, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead, purpose: purpose}, nil
}

func (s *Sealer) Seal(value any) (string, error) {
	plaintext, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := s.aead.Seal(nonce, nonce, plaintext, []byte(s.purpose))
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Open authenticates and decrypts value into dst. Any tampering, truncation or
// wrong-purpose value yields an error.
func (s *Sealer) Open(value string, dst any) error {
	if len(value) == 0 || len(value) > 4096 {
		return errors.New("invalid sealed value")
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(raw) < s.aead.NonceSize()+s.aead.Overhead() {
		return errors.New("invalid sealed value")
	}
	nonce, ciphertext := raw[:s.aead.NonceSize()], raw[s.aead.NonceSize():]
	plaintext, err := s.aead.Open(nil, nonce, ciphertext, []byte(s.purpose))
	if err != nil {
		return errors.New("invalid sealed value")
	}
	return json.Unmarshal(plaintext, dst)
}

// ReplayGuard records login-flow identifiers that have been consumed so a
// captured callback cannot be replayed within the flow's lifetime. It is
// in-memory: correct for the supported single-instance deployment, and it
// resets on restart (flows last at most minutes, and the authorization code is
// single-use at the provider as well).
type ReplayGuard struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func NewReplayGuard() *ReplayGuard { return &ReplayGuard{seen: map[string]time.Time{}} }

// Consume returns true exactly once per id until expiry.
func (g *ReplayGuard) Consume(id string, now, expires time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for key, until := range g.seen {
		if now.After(until) {
			delete(g.seen, key)
		}
	}
	if _, used := g.seen[id]; used {
		return false
	}
	if len(g.seen) >= 10000 {
		// Bound memory without letting anyone lock others out of signing in:
		// evict the entry closest to expiry. A replay of that one flow would
		// need 10,000 other logins inside the flow lifetime and still fails at
		// the provider, where the authorization code is single-use.
		var oldest string
		var oldestUntil time.Time
		for key, until := range g.seen {
			if oldest == "" || until.Before(oldestUntil) {
				oldest, oldestUntil = key, until
			}
		}
		delete(g.seen, oldest)
	}
	g.seen[id] = expires
	return true
}
