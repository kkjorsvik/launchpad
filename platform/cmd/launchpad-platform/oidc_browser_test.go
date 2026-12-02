package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/auth/oidcclient/oidctest"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

type noUsers struct{}

func (noUsers) ResolveUser(context.Context, string, string) (domain.UserID, error) {
	return "", domain.ErrNotFound
}

// browserEnv sets a complete, valid browser configuration for the provider and
// returns the bearer configuration main() would have derived from the same env.
func browserEnv(t *testing.T, op *oidctest.Provider) (api.OIDCConfig, *api.OIDCAuthenticator) {
	t.Helper()
	for _, name := range append([]string{"LAUNCHPAD_OIDC_CLIENT_ID"}, oidcBrowserEnv...) {
		t.Setenv(name, "")
	}
	t.Setenv("LAUNCHPAD_OIDC_CLIENT_ID", oidctest.ClientID)
	t.Setenv("LAUNCHPAD_OIDC_CLIENT_SECRET", oidctest.ClientSecret)
	t.Setenv("LAUNCHPAD_OIDC_REDIRECT_URI", "http://127.0.0.1:8766/auth/callback")
	t.Setenv("LAUNCHPAD_BROWSER_ORIGIN", "http://127.0.0.1:8766")
	t.Setenv("LAUNCHPAD_SESSION_SECRET", strings.Repeat("k", 40))
	t.Setenv("LAUNCHPAD_COOKIE_SECURE", "false")
	config := api.OIDCConfig{Issuer: op.Issuer(), Audience: "launchpad-api", JWKSURL: op.JWKSURL(), UserInfoURL: op.UserInfoURL()}
	bearer, err := api.NewOIDCAuthenticator(context.Background(), config, noUsers{})
	if err != nil {
		t.Fatal(err)
	}
	return config, bearer
}

func TestBrowserLoginIsOffUnlessConfigured(t *testing.T) {
	op := oidctest.New(t)
	config, bearer := browserEnv(t, op)
	t.Setenv("LAUNCHPAD_OIDC_CLIENT_ID", "")
	auth, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{})
	if err == nil || auth != nil {
		t.Fatalf("a browser variable without a client ID must fail closed; auth=%v err=%v", auth, err)
	}
	for _, name := range oidcBrowserEnv {
		t.Setenv(name, "")
	}
	if auth, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); auth != nil || err != nil {
		t.Fatalf("bearer-only deployments must be unaffected: auth=%v err=%v", auth, err)
	}
}

func TestBrowserLoginConfiguredThroughDiscovery(t *testing.T) {
	op := oidctest.New(t)
	config, bearer := browserEnv(t, op)
	auth, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{})
	if err != nil || auth == nil {
		t.Fatalf("auth=%v err=%v", auth, err)
	}
	// The wrapped handler exposes the login route and redirects to the discovered endpoint.
	handler := auth.Wrap(http.NotFoundHandler())
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/auth/login", nil))
	if recorder.Code != http.StatusFound || !strings.HasPrefix(recorder.Header().Get("Location"), op.AuthorizeURL()+"?") {
		t.Fatalf("login = %d %s", recorder.Code, recorder.Header().Get("Location"))
	}
}

func TestMissingRequiredBrowserSettingsFailClosed(t *testing.T) {
	for _, missing := range []string{"LAUNCHPAD_OIDC_REDIRECT_URI", "LAUNCHPAD_BROWSER_ORIGIN", "LAUNCHPAD_SESSION_SECRET"} {
		op := oidctest.New(t)
		config, bearer := browserEnv(t, op)
		t.Setenv(missing, "")
		if auth, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); err == nil || auth != nil {
			t.Errorf("%s missing: auth=%v err=%v", missing, auth, err)
		}
	}
	for name, value := range map[string]string{
		"LAUNCHPAD_SESSION_SECRET":          "short",
		"LAUNCHPAD_OIDC_SESSION_TTL":        "forever",
		"LAUNCHPAD_OIDC_SCOPES":             "email profile",
		"LAUNCHPAD_OIDC_CLIENT_AUTH_METHOD": "private_key_jwt",
		"LAUNCHPAD_OIDC_REDIRECT_URI":       "http://launchpad.example.com/auth/callback",
		"LAUNCHPAD_OIDC_END_SESSION_URL":    "javascript:alert(1)",
		"LAUNCHPAD_OIDC_AUTHORIZATION_URL":  "https://idp.example.com/auth", // without the token URL
	} {
		op := oidctest.New(t)
		config, bearer := browserEnv(t, op)
		t.Setenv(name, value)
		if auth, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); err == nil || auth != nil {
			t.Errorf("%s=%q accepted", name, value)
		}
	}
}

func TestDiscoveryPolicyIsEnforcedAtStartup(t *testing.T) {
	t.Run("endpoint on a foreign host", func(t *testing.T) {
		op := oidctest.New(t)
		op.Discovery = func(d map[string]any) { d["token_endpoint"] = "https://evil.example/token" }
		config, bearer := browserEnv(t, op)
		if _, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); err == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("operator allow-list admits the host", func(t *testing.T) {
		op := oidctest.New(t)
		op.Discovery = func(d map[string]any) { d["token_endpoint"] = "https://tokens.example.net/token" }
		config, bearer := browserEnv(t, op)
		t.Setenv("LAUNCHPAD_OIDC_EXTRA_ENDPOINT_HOSTS", "tokens.example.net")
		if _, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); err != nil {
			t.Fatalf("rejected: %v", err)
		}
	})
	t.Run("discovery issuer mismatch", func(t *testing.T) {
		op := oidctest.New(t)
		op.Discovery = func(d map[string]any) { d["issuer"] = "https://other.example" }
		config, bearer := browserEnv(t, op)
		if _, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); err == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("discovered JWKS differs from the configured key set", func(t *testing.T) {
		op := oidctest.New(t)
		op.Discovery = func(d map[string]any) { d["jwks_uri"] = op.Issuer() + "/other-keys" }
		config, bearer := browserEnv(t, op)
		if _, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); err == nil || !strings.Contains(err.Error(), "jwks_uri") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("provider does not support the configured client authentication", func(t *testing.T) {
		op := oidctest.New(t)
		op.Discovery = func(d map[string]any) { d["token_endpoint_auth_methods_supported"] = []string{"private_key_jwt"} }
		config, bearer := browserEnv(t, op)
		if _, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); err == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("falls back to client_secret_post when only that is advertised", func(t *testing.T) {
		op := oidctest.New(t)
		op.Discovery = func(d map[string]any) { d["token_endpoint_auth_methods_supported"] = []string{"client_secret_post"} }
		config, bearer := browserEnv(t, op)
		if _, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); err != nil {
			t.Fatalf("rejected: %v", err)
		}
	})
}

func TestExplicitEndpointsSkipDiscovery(t *testing.T) {
	op := oidctest.New(t)
	op.Discovery = func(d map[string]any) { d["issuer"] = "https://broken.example" } // discovery would fail
	config, bearer := browserEnv(t, op)
	t.Setenv("LAUNCHPAD_OIDC_AUTHORIZATION_URL", op.AuthorizeURL())
	t.Setenv("LAUNCHPAD_OIDC_TOKEN_URL", op.TokenURL())
	if auth, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); err != nil || auth == nil {
		t.Fatalf("auth=%v err=%v", auth, err)
	}
	t.Setenv("LAUNCHPAD_OIDC_TOKEN_URL", "http://idp.example.com/token") // remote plain http
	if _, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); err == nil {
		t.Fatal("explicit endpoints are exempt from the transport rules")
	}
}

func TestPublicClientWithoutSecret(t *testing.T) {
	op := oidctest.New(t)
	config, bearer := browserEnv(t, op)
	t.Setenv("LAUNCHPAD_OIDC_CLIENT_SECRET", "")
	if auth, err := configuredOIDCBrowser(context.Background(), config, bearer, noUsers{}); err != nil || auth == nil {
		t.Fatalf("auth=%v err=%v", auth, err)
	}
}
