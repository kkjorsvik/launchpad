package domain

import (
	"strings"
	"testing"
)

func TestCredentialReferenceValidation(t *testing.T) {
	for _, value := range []string{"env:LAUNCHPAD_GITHUB_KEY", "env:_KEY_2", "file:/run/secrets/github-app.pem"} {
		if err := CredentialReference(value).Validate(); err != nil {
			t.Errorf("valid reference rejected: %v", err)
		}
	}
	for _, value := range []string{"", "secret-value", "-----BEGIN PRIVATE KEY-----", "env:KEY=secret", "env:key", "env:KEY\n", "file:relative", "file:/", "file:/run/../key", "file:/run//key", "file:/run/key/", "file:/run/key?secret=abc", "file:/run/key\n", "vault:path#key", "file:/" + strings.Repeat("x", 1024)} {
		if err := CredentialReference(value).Validate(); err != ErrInvalidProviderConnection {
			t.Errorf("invalid reference accepted or unsafe error: %v", err)
		}
	}
}

func TestProviderConnectionSettingsValidation(t *testing.T) {
	for _, name := range []string{"", " leading", "trailing ", "line\nbreak", strings.Repeat("x", 121)} {
		s := ProviderConnectionSettings{Name: name, ProviderType: "github"}
		if err := s.Validate(); err != ErrInvalidProviderConnection {
			t.Errorf("invalid name accepted: %v", err)
		}
	}
	s := ProviderConnectionSettings{Name: "Corporate GitHub", ProviderType: "github", CredentialReferences: map[string]CredentialReference{"private_key": "env:KEY"}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	s.CredentialReferences["private_key"] = "secret"
	if err := s.Validate(); err != ErrInvalidProviderConnection {
		t.Fatal("inline credential accepted")
	}
}
