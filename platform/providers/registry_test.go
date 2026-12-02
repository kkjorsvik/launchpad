package providers

import (
	"reflect"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func validSettings() domain.ProviderConnectionSettings {
	return domain.ProviderConnectionSettings{Name: "GitHub", ProviderType: "github", Enabled: true, Configuration: map[string]string{"app_id": "123", "endpoint": "https://api.github.com"}, CredentialReferences: map[string]domain.CredentialReference{"private_key": "file:/run/secrets/app.pem"}}
}

func TestCompiledCapabilities(t *testing.T) {
	want := []domain.ProviderCapability{domain.ProviderCapabilitySourceVerification}
	if got := Capabilities("github"); !reflect.DeepEqual(got, want) {
		t.Fatalf("capabilities=%v", got)
	}
	got := Capabilities("github")
	got[0] = "deployment-execution"
	if !reflect.DeepEqual(Capabilities("github"), want) {
		t.Fatal("caller mutated registry")
	}
	if len(Capabilities("unknown")) != 0 {
		t.Fatal("unknown provider advertises capabilities")
	}
}

func TestProviderValidation(t *testing.T) {
	if err := Validate(validSettings()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*domain.ProviderConnectionSettings)
		want   error
	}{
		{"unknown", func(s *domain.ProviderConnectionSettings) { s.ProviderType = "gitlab" }, domain.ErrUnsupportedProviderType},
		{"secret field", func(s *domain.ProviderConnectionSettings) { s.Configuration["token"] = "secret" }, domain.ErrInvalidProviderConnection},
		{"credential URL", func(s *domain.ProviderConnectionSettings) {
			s.Configuration["endpoint"] = "https://secret@api.github.com"
		}, domain.ErrInvalidProviderConnection},
		{"enterprise unsupported", func(s *domain.ProviderConnectionSettings) { s.Configuration["endpoint"] = "https://github.example/api" }, domain.ErrInvalidProviderConnection},
		{"bad app id", func(s *domain.ProviderConnectionSettings) { s.Configuration["app_id"] = "secret" }, domain.ErrInvalidProviderConnection},
		{"zero app id", func(s *domain.ProviderConnectionSettings) { s.Configuration["app_id"] = "0" }, domain.ErrInvalidProviderConnection},
		{"noncanonical app id", func(s *domain.ProviderConnectionSettings) { s.Configuration["app_id"] = "+123" }, domain.ErrInvalidProviderConnection},
		{"missing config", func(s *domain.ProviderConnectionSettings) { s.Configuration = nil }, domain.ErrInvalidProviderConnection},
		{"raw key", func(s *domain.ProviderConnectionSettings) {
			s.CredentialReferences["private_key"] = "-----BEGIN PRIVATE KEY-----"
		}, domain.ErrInvalidProviderConnection},
		{"wrong credential slot", func(s *domain.ProviderConnectionSettings) {
			s.CredentialReferences = map[string]domain.CredentialReference{"token": "env:KEY"}
		}, domain.ErrInvalidProviderConnection},
		{"missing reference", func(s *domain.ProviderConnectionSettings) { s.CredentialReferences = nil }, domain.ErrInvalidProviderConnection},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := validSettings()
			tc.change(&s)
			if err := Validate(s); err != tc.want {
				t.Fatalf("error=%v", err)
			}
		})
	}
	s := validSettings()
	s.Enabled = false
	if err := Validate(s); err != nil {
		t.Fatal("disabled configuration rejected", err)
	}
}
