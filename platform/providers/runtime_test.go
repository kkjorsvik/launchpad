package providers

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

type runtimeStore struct {
	mu          sync.Mutex
	connections map[domain.ProviderConnectionID]domain.ProviderConnection
}

func (s *runtimeStore) LoadProviderConnection(_ context.Context, org domain.OrganizationID, id domain.ProviderConnectionID) (domain.ProviderConnection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.connections[id]
	if !ok || c.OrganizationID != org {
		return domain.ProviderConnection{}, domain.ErrNotFound
	}
	return c, nil
}
func (s *runtimeStore) change(id domain.ProviderConnectionID, f func(*domain.ProviderConnection)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.connections[id]
	f(&c)
	s.connections[id] = c
}
func runtimeConnection(id domain.ProviderConnectionID, app string) domain.ProviderConnection {
	s := validSettings()
	s.Configuration["app_id"] = app
	s.CredentialReferences["private_key"] = "env:LAUNCHPAD_TEST_KEY"
	return domain.ProviderConnection{ID: id, OrganizationID: "org", Revision: 1, ProviderConnectionSettings: s}
}
func runtimeLink(id domain.ProviderConnectionID) domain.ServiceRepository {
	return domain.ServiceRepository{ID: "link", ServiceID: "svc", ProviderConnectionID: id, RoutingRevision: 1, Repository: domain.Repository{ID: "repo", OrganizationID: "org", CanonicalURL: "https://github.com/acme/api"}, SourcePath: "."}
}
func testCredentials(t *testing.T, connections ...domain.ProviderConnection) *EnvCredentials {
	t.Helper()
	grants := []CredentialGrant{}
	for _, c := range connections {
		grants = append(grants, CredentialGrant{OrganizationID: c.OrganizationID, ConnectionID: c.ID, ProviderType: c.ProviderType, Slot: "private_key", Reference: c.CredentialReferences["private_key"]})
	}
	raw, _ := json.Marshal(grants)
	r, err := NewEnvCredentials(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func generatedKey(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

type localTransport struct {
	base   http.RoundTripper
	target *url.URL
}

func (tr localTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != "api.github.com" {
		return nil, errors.New("unexpected remote destination")
	}
	clone := r.Clone(r.Context())
	clone.URL.Scheme = tr.target.Scheme
	clone.URL.Host = tr.target.Host
	clone.Host = tr.target.Host
	return tr.base.RoundTrip(clone)
}

// Every runtime network request is forced through a local HTTP server. JWTs and
// installation tokens are generated/test-only; no live credentials are used.
func TestRuntimeMultipleConnectionsRotationAndConcurrency(t *testing.T) {
	first, second := runtimeConnection("pc-one", "101"), runtimeConnection("pc-two", "202")
	second.CredentialReferences["private_key"] = "env:LAUNCHPAD_TEST_KEY_TWO"
	t.Setenv("LAUNCHPAD_TEST_KEY_TWO", generatedKey(t))
	store := &runtimeStore{connections: map[domain.ProviderConnectionID]domain.ProviderConnection{first.ID: first, second.ID: second}}
	key := generatedKey(t)
	t.Setenv("LAUNCHPAD_TEST_KEY", key)
	runtime := NewRuntime(store, testCredentials(t, first, second), nil)
	var mu sync.Mutex
	apps := map[string]int{}
	tokenCount := 0
	var mutate func()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/app/installations":
			parts := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
			if len(parts) != 3 {
				t.Error("missing app JWT")
				w.WriteHeader(400)
				return
			}
			raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
			var claims struct {
				Issuer string `json:"iss"`
			}
			_ = json.Unmarshal(raw, &claims)
			mu.Lock()
			apps[claims.Issuer]++
			mu.Unlock()
			fmt.Fprint(w, `[{"id":1,"account":{"login":"acme"}}]`)
		case r.URL.Path == "/app/installations/1/access_tokens":
			mu.Lock()
			tokenCount++
			mu.Unlock()
			fmt.Fprintf(w, `{"token":"local-token","expires_at":%q}`, time.Now().Add(time.Hour).Format(time.RFC3339))
		case r.URL.Path == "/repos/acme/api":
			mu.Lock()
			hook := mutate
			mu.Unlock()
			if hook != nil {
				hook()
			}
			fmt.Fprint(w, `{"id":1,"full_name":"acme/api","default_branch":"main"}`)
		default:
			if strings.Contains(r.URL.Path, "/commits/") {
				fmt.Fprintf(w, `{"sha":%q}`, strings.Repeat("a", 40))
				return
			}
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	original := http.DefaultTransport
	http.DefaultTransport = localTransport{base: original, target: target}
	defer func() { http.DefaultTransport = original }()
	verify := func(id domain.ProviderConnectionID) error {
		v, _, err := runtime.SourceVerifier(t.Context(), "org", runtimeLink(id))
		if err != nil {
			return err
		}
		_, err = v.VerifyRepository(t.Context(), "https://github.com/acme/api", ".")
		return err
	}
	for _, id := range []domain.ProviderConnectionID{first.ID, second.ID} {
		if err := verify(id); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	firstAppCalls, secondAppCalls := apps["101"], apps["202"]
	mu.Unlock()
	if firstAppCalls != 1 || secondAppCalls != 1 {
		t.Fatalf("wrong app routing: %d/%d", firstAppCalls, secondAppCalls)
	}
	// Concurrent sessions have independent clients/token caches.
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if err := verify(first.ID); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	mu.Lock()
	totalTokens := tokenCount
	mu.Unlock()
	if totalTokens != 8 {
		t.Fatalf("unexpected shared token cache: %d", totalTokens)
	}
	// No cached client can mask a missing or rotated credential.
	t.Setenv("LAUNCHPAD_TEST_KEY", "raw-secret-canary")
	if err := verify(first.ID); err != sourcecontrol.ErrNotConfigured {
		t.Fatalf("malformed rotated key error=%v", err)
	}
	t.Setenv("LAUNCHPAD_TEST_KEY", generatedKey(t))
	if err := verify(first.ID); err != nil {
		t.Fatal(err)
	}
	old, _, err := runtime.SourceVerifier(t.Context(), "org", runtimeLink(first.ID))
	if err != nil {
		t.Fatal(err)
	}
	store.change(first.ID, func(c *domain.ProviderConnection) {
		c.Revision++
		c.Configuration = map[string]string{"app_id": "303", "endpoint": "https://api.github.com"}
	})
	if _, err := old.VerifyRepository(t.Context(), "https://github.com/acme/api", "."); err != sourcecontrol.ErrNotConfigured {
		t.Fatalf("stale session accepted: %v", err)
	}
	if err := verify(first.ID); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	updatedAppCalls := apps["303"]
	mu.Unlock()
	if updatedAppCalls != 1 {
		t.Fatal("configuration update did not construct new client")
	}
	// A disable during HTTP work discards the result; it never falls back.
	mu.Lock()
	mutate = func() { store.change(first.ID, func(c *domain.ProviderConnection) { c.Enabled = false; c.Revision++ }) }
	mu.Unlock()
	if err := verify(first.ID); err != sourcecontrol.ErrNotConfigured {
		t.Fatalf("in-flight disable accepted: %v", err)
	}
	mu.Lock()
	mutate = nil
	mu.Unlock()
	if err := verify(first.ID); err != sourcecontrol.ErrNotConfigured {
		t.Fatalf("disabled connection used: %v", err)
	}
	if err := verify(second.ID); err != nil {
		t.Fatal("independent connection failed", err)
	}
}

func TestCredentialAllowlistAndRuntimeFailures(t *testing.T) {
	c := runtimeConnection("pc-one", "101")
	t.Setenv("LAUNCHPAD_TEST_KEY", generatedKey(t))
	resolver := testCredentials(t, c)
	for _, mutate := range []func(*domain.ProviderConnection){
		func(c *domain.ProviderConnection) { c.OrganizationID = "other" }, func(c *domain.ProviderConnection) { c.ID = "other" }, func(c *domain.ProviderConnection) { c.ProviderType = "other" }, func(c *domain.ProviderConnection) { c.Enabled = false }, func(c *domain.ProviderConnection) {
			c.CredentialReferences = map[string]domain.CredentialReference{"private_key": "env:PATH"}
		}, func(c *domain.ProviderConnection) {
			c.CredentialReferences = map[string]domain.CredentialReference{"private_key": "file:/etc/passwd"}
		},
	} {
		changed := c
		mutate(&changed)
		if _, err := resolver.resolve(changed, "private_key"); err != ErrCredentialUnavailable {
			t.Fatalf("unauthorized reference error=%v", err)
		}
	}
	if _, err := resolver.resolve(c, "token"); err != ErrCredentialUnavailable {
		t.Fatal("wrong slot authorized")
	}
	deny, _ := NewEnvCredentials("")
	if _, err := deny.resolve(c, "private_key"); err != ErrCredentialUnavailable {
		t.Fatal("empty policy allowed resolution")
	}
	for _, value := range []string{"", strings.Repeat("x", maxCredentialBytes+1)} {
		t.Setenv("LAUNCHPAD_TEST_KEY", value)
		if _, err := resolver.resolve(c, "private_key"); err != ErrCredentialUnavailable {
			t.Fatal("empty/oversize credential accepted")
		}
	}
	for _, policy := range []string{`{"secret":"raw-secret-canary"}`, `[{"organization_id":"org","connection_id":"pc-one","provider_type":"github","slot":"private_key","reference":"file:/run/secrets/key"}]`, `[] {}`, `[{"unexpected":"raw-secret-canary"}]`} {
		if _, err := NewEnvCredentials(policy); err != ErrInvalidCredentialPolicy {
			t.Fatalf("invalid policy error=%v", err)
		}
	}
	store := &runtimeStore{connections: map[domain.ProviderConnectionID]domain.ProviderConnection{c.ID: c}}
	runtime := NewRuntime(store, resolver, &runtimeLegacy{})
	for _, tc := range []struct {
		name   string
		change func(*domain.ProviderConnection)
	}{
		{"disabled", func(c *domain.ProviderConnection) { c.Enabled = false }},
		{"malformed", func(c *domain.ProviderConnection) { c.Configuration = map[string]string{"token": "raw-secret-canary"} }},
		{"unsupported", func(c *domain.ProviderConnection) { c.ProviderType = "unknown" }},
		{"foreign", func(c *domain.ProviderConnection) { c.OrganizationID = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store.connections[c.ID] = c
			store.change(c.ID, tc.change)
			if _, _, err := runtime.SourceVerifier(t.Context(), "org", runtimeLink(c.ID)); err != sourcecontrol.ErrNotConfigured {
				t.Fatalf("unsafe runtime error=%v", err)
			}
		})
	}
	if _, _, err := runtime.SourceVerifier(t.Context(), "org", runtimeLink("missing")); err != sourcecontrol.ErrNotConfigured {
		t.Fatal("missing connection fell back")
	}
	legacy, _, err := runtime.SourceVerifier(t.Context(), "org", runtimeLink(""))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := legacy.(*runtimeLegacy); !ok {
		t.Fatal("legacy compatibility lost")
	}
	for _, err := range []error{errors.New("raw-secret-canary"), fmt.Errorf("raw-secret-canary: %w", sourcecontrol.ErrRepositoryUnavailable)} {
		if strings.Contains(safeProviderError(err).Error(), "raw-secret-canary") {
			t.Fatal("provider error leaked")
		}
	}
}

type runtimeLegacy struct{}

func (*runtimeLegacy) VerifyRepository(context.Context, string, string) (sourcecontrol.RepositoryVerification, error) {
	return sourcecontrol.RepositoryVerification{}, nil
}
func (*runtimeLegacy) VerifyCommit(context.Context, string, string) error { return nil }
