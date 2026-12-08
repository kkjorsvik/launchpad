package providers

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

func TestSelfHostedRoutingPolicy(t *testing.T) {
	t.Setenv("LAUNCHPAD_TEST_SCM_TOKEN", "synthetic-fixture-token")
	for _, kind := range []domain.ProviderType{"forgejo", "gitea"} {
		t.Run(string(kind), func(t *testing.T) {
			c := domain.ProviderConnection{ID: "one", OrganizationID: "org", Revision: 1, ProviderConnectionSettings: domain.ProviderConnectionSettings{Name: "Fixture", ProviderType: kind, Enabled: true, Configuration: map[string]string{"base_url": "https://scm.example.test:8443/git"}, CredentialReferences: map[string]domain.CredentialReference{"access_token": "env:LAUNCHPAD_TEST_SCM_TOKEN"}}}
			if err := Validate(c.ProviderConnectionSettings); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(Capabilities(kind), []domain.ProviderCapability{domain.ProviderCapabilitySourceVerification}) {
				t.Fatal("unexpected capabilities")
			}
			grant := CredentialGrant{OrganizationID: c.OrganizationID, ConnectionID: c.ID, ProviderType: kind, Slot: "access_token", Reference: c.CredentialReferences["access_token"], BaseURL: c.Configuration["base_url"]}
			raw, _ := json.Marshal([]CredentialGrant{grant})
			creds, err := NewEnvCredentials(string(raw))
			if err != nil {
				t.Fatal(err)
			}
			bad := grant
			bad.BaseURL = ""
			raw, _ = json.Marshal([]CredentialGrant{bad})
			if _, err := NewEnvCredentials(string(raw)); !errors.Is(err, ErrInvalidCredentialPolicy) {
				t.Fatal("missing URL accepted")
			}
			store := &runtimeStore{connections: map[domain.ProviderConnectionID]domain.ProviderConnection{c.ID: c}}
			runtime := NewRuntime(store, creds, nil)
			link := runtimeLink(c.ID)
			v, state, err := runtime.SourceVerifier(t.Context(), c.OrganizationID, link)
			if err != nil || state.ConnectionRevision != 1 {
				t.Fatalf("construction: %v", err)
			}
			if _, err := v.VerifyRepository(t.Context(), "https://different.example.test/a/b", "."); !errors.Is(err, sourcecontrol.ErrUnsupportedRepository) {
				t.Fatalf("wrong host: %v", err)
			}
			if _, _, err := runtime.SourceVerifier(t.Context(), "other", link); !errors.Is(err, sourcecontrol.ErrNotConfigured) {
				t.Fatal("cross organization allowed")
			}
			store.change(c.ID, func(c *domain.ProviderConnection) {
				c.Revision++
				c.Configuration = map[string]string{"base_url": "https://different.example.test"}
			})
			if _, _, err := runtime.SourceVerifier(t.Context(), c.OrganizationID, link); !errors.Is(err, sourcecontrol.ErrNotConfigured) {
				t.Fatal("changed URL retained credential access")
			}
			if _, err := v.VerifyRepository(t.Context(), "https://different.example.test/a/b", "."); !errors.Is(err, sourcecontrol.ErrNotConfigured) {
				t.Fatal("stale verifier accepted")
			}
			store.change(c.ID, func(c *domain.ProviderConnection) { c.Enabled = false })
			if _, _, err := runtime.SourceVerifier(t.Context(), c.OrganizationID, link); !errors.Is(err, sourcecontrol.ErrNotConfigured) {
				t.Fatal("disabled verifier accepted")
			}
		})
	}
}
