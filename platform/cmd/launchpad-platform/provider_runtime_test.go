package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyVerifierConfigurationCompatibility(t *testing.T) {
	t.Setenv("LAUNCHPAD_GITHUB_APP_ID", "")
	t.Setenv("LAUNCHPAD_GITHUB_APP_PRIVATE_KEY_FILE", "")
	if v, err := configuredRepositoryVerifier(); v != nil || err != nil {
		t.Fatalf("unconfigured=%v", err)
	}
	t.Setenv("LAUNCHPAD_GITHUB_APP_ID", "123")
	if _, err := configuredRepositoryVerifier(); err == nil {
		t.Fatal("partial legacy configuration accepted")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAUNCHPAD_GITHUB_APP_PRIVATE_KEY_FILE", path)
	if v, err := configuredRepositoryVerifier(); v == nil || err != nil {
		t.Fatalf("legacy file configuration=%v", err)
	}
	if err := os.WriteFile(path, []byte("raw-secret-canary"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := configuredRepositoryVerifier(); err == nil || strings.Contains(err.Error(), "raw-secret-canary") || strings.Contains(err.Error(), path) {
		t.Fatalf("unsafe legacy construction error=%v", err)
	}
}
