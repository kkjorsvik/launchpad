package oidcclient_test

// Mock-provider protocol tests: they run against oidctest, a fake
// OpenID Provider, and prove Launchpad's handling of the protocol. They do not
// prove interoperability with a real provider (see packaging/platform for the
// disposable Keycloak interoperability test).

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/kkjorsvik/launchpad/platform/auth/oidcclient"
	"github.com/kkjorsvik/launchpad/platform/auth/oidcclient/oidctest"
)

const redirectURI = "http://127.0.0.1:8766/auth/callback"

type harness struct {
	t      *testing.T
	op     *oidctest.Provider
	client *oidcclient.Client
}

func newHarness(t *testing.T, tune func(*oidcclient.Config, *oidctest.Provider)) *harness {
	t.Helper()
	op := oidctest.New(t)
	keys, err := keyfunc.NewDefaultCtx(context.Background(), []string{op.JWKSURL()})
	if err != nil {
		t.Fatal(err)
	}
	cfg := oidcclient.Config{
		Issuer: op.Issuer(), ClientID: oidctest.ClientID, ClientSecret: oidctest.ClientSecret, RedirectURI: redirectURI,
		Scopes:    []string{"openid", "email"},
		Endpoints: oidcclient.Endpoints{Authorization: op.AuthorizeURL(), Token: op.TokenURL(), UserInfo: op.UserInfoURL()},
		Keys:      keys,
	}
	if tune != nil {
		tune(&cfg, op)
	}
	client, err := oidcclient.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, op: op, client: client}
}

// login runs the whole flow and returns what Complete returns.
func (h *harness) login() (*oidcclient.Identity, error) {
	h.t.Helper()
	authURL, flow, err := h.client.StartLogin()
	if err != nil {
		h.t.Fatal(err)
	}
	params, err := h.op.Authorize(authURL)
	if err != nil {
		h.t.Fatalf("provider rejected the authorization request: %v", err)
	}
	return h.client.Complete(context.Background(), flow, params)
}

func TestValidLoginWithPKCEAndNonce(t *testing.T) {
	h := newHarness(t, nil)
	identity, err := h.login()
	if err != nil {
		t.Fatal(err)
	}
	if identity.Issuer != h.op.Issuer() || identity.Subject != "idp-subject-1" || identity.Email != "admin@example.com" || !identity.EmailVerified {
		t.Fatalf("identity = %+v", identity)
	}
	form := h.op.TokenRequests[0]
	if form.Get("grant_type") != "authorization_code" || len(form.Get("code_verifier")) < 43 || form.Get("redirect_uri") != redirectURI {
		t.Fatalf("token request = %v", form)
	}
}

func TestAuthorizationRequestParameters(t *testing.T) {
	h := newHarness(t, nil)
	first, flow1, _ := h.client.StartLogin()
	second, flow2, _ := h.client.StartLogin()
	q := mustQuery(t, first)
	for key, want := range map[string]string{"response_type": "code", "client_id": oidctest.ClientID, "redirect_uri": redirectURI,
		"scope": "openid email", "code_challenge_method": "S256"} {
		if q.Get(key) != want {
			t.Errorf("%s = %q, want %q", key, q.Get(key), want)
		}
	}
	if flow1.State == flow2.State || flow1.Nonce == flow2.Nonce || flow1.Verifier == flow2.Verifier {
		t.Fatal("flows share secrets")
	}
	if len(flow1.State) < 40 || len(flow1.Nonce) < 40 || strings.Contains(first, flow1.Verifier) {
		t.Fatalf("weak or leaked secrets in %s", first)
	}
	_ = second
}

func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func TestClientAuthenticationMethods(t *testing.T) {
	for _, method := range []string{oidcclient.AuthMethodBasic, oidcclient.AuthMethodPost, oidcclient.AuthMethodNone} {
		t.Run(method, func(t *testing.T) {
			h := newHarness(t, func(cfg *oidcclient.Config, op *oidctest.Provider) {
				cfg.AuthMethod = method
				if method == oidcclient.AuthMethodNone {
					cfg.ClientSecret = ""
					op.AuthMethod = "none"
				} else if method == oidcclient.AuthMethodPost {
					op.AuthMethod = "post"
				}
			})
			if _, err := h.login(); err != nil {
				t.Fatalf("%s login: %v", method, err)
			}
		})
	}
	t.Run("wrong secret rejected", func(t *testing.T) {
		h := newHarness(t, func(cfg *oidcclient.Config, _ *oidctest.Provider) { cfg.ClientSecret = "wrong" })
		if _, err := h.login(); !errors.Is(err, oidcclient.ErrAuthenticationFailed) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestConfigurationValidation(t *testing.T) {
	base := func() oidcclient.Config {
		keys, _ := keyfunc.NewDefaultCtx(context.Background(), []string{oidctest.New(t).JWKSURL()})
		return oidcclient.Config{Issuer: "https://idp.example.com", ClientID: "c", ClientSecret: "s", RedirectURI: redirectURI,
			Scopes: []string{"openid"}, Keys: keys,
			Endpoints: oidcclient.Endpoints{Authorization: "https://idp.example.com/a", Token: "https://idp.example.com/t"}}
	}
	if _, err := oidcclient.New(base()); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	cases := map[string]func(*oidcclient.Config){
		"missing openid scope":    func(c *oidcclient.Config) { c.Scopes = []string{"email"} },
		"scope with space":        func(c *oidcclient.Config) { c.Scopes = []string{"openid", "a b"} },
		"http token endpoint":     func(c *oidcclient.Config) { c.Endpoints.Token = "http://idp.example.com/t" },
		"credentials in endpoint": func(c *oidcclient.Config) { c.Endpoints.Authorization = "https://u:p@idp.example.com/a" },
		"http remote issuer":      func(c *oidcclient.Config) { c.Issuer = "http://idp.example.com" },
		"basic without secret":    func(c *oidcclient.Config) { c.ClientSecret, c.AuthMethod = "", oidcclient.AuthMethodBasic },
		"none with secret":        func(c *oidcclient.Config) { c.AuthMethod = oidcclient.AuthMethodNone },
		"unknown auth method":     func(c *oidcclient.Config) { c.AuthMethod = "private_key_jwt" },
		"no client id":            func(c *oidcclient.Config) { c.ClientID = "" },
		"http remote redirect":    func(c *oidcclient.Config) { c.RedirectURI = "http://launchpad.example.com/auth/callback" },
	}
	for name, mutate := range cases {
		cfg := base()
		mutate(&cfg)
		if _, err := oidcclient.New(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestStateMismatchAndMissingParameters(t *testing.T) {
	h := newHarness(t, nil)
	authURL, flow, _ := h.client.StartLogin()
	good, _ := h.op.Authorize(authURL)
	mutations := map[string]func(url.Values){
		"state mismatch": func(v url.Values) { v.Set("state", "attacker-state") },
		"state missing":  func(v url.Values) { v.Del("state") },
		"code missing":   func(v url.Values) { v.Del("code") },
		"duplicate code": func(v url.Values) { v.Add("code", "second") },
		"provider error": func(v url.Values) { v.Set("error", "access_denied"); v.Set("error_description", "<script>") },
		"iss wrong":      func(v url.Values) { v.Set("iss", "https://evil.example") },
	}
	for name, mutate := range mutations {
		params := url.Values{}
		for k, vs := range good {
			params[k] = append([]string(nil), vs...)
		}
		mutate(params)
		if _, err := h.client.Complete(context.Background(), flow, params); !errors.Is(err, oidcclient.ErrAuthenticationFailed) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if len(h.op.TokenRequests) != 0 {
		t.Fatalf("a rejected callback still reached the token endpoint (%d requests)", len(h.op.TokenRequests))
	}
	if _, err := h.client.Complete(context.Background(), oidcclient.Flow{}, good); err == nil {
		t.Fatal("empty flow accepted")
	}
}

func TestIssuerParameterPolicy(t *testing.T) {
	h := newHarness(t, func(cfg *oidcclient.Config, op *oidctest.Provider) { cfg.RequireIssParam = true; op.IssParam = true })
	if _, err := h.login(); err != nil {
		t.Fatalf("matching iss rejected: %v", err)
	}
	h2 := newHarness(t, func(cfg *oidcclient.Config, op *oidctest.Provider) { cfg.RequireIssParam = true; op.IssParam = false })
	if _, err := h2.login(); err == nil {
		t.Fatal("missing iss accepted although the provider advertises it")
	}
}

func TestIDTokenValidation(t *testing.T) {
	forger, _ := rsa.GenerateKey(rand.Reader, 2048)
	now := time.Now()
	cases := map[string]func(c jwt.MapClaims, op *oidctest.Provider){
		"nonce mismatch":       func(c jwt.MapClaims, _ *oidctest.Provider) { c["nonce"] = "other" },
		"nonce missing":        func(c jwt.MapClaims, _ *oidctest.Provider) { delete(c, "nonce") },
		"wrong issuer":         func(c jwt.MapClaims, _ *oidctest.Provider) { c["iss"] = "https://evil.example" },
		"wrong audience":       func(c jwt.MapClaims, _ *oidctest.Provider) { c["aud"] = "another-client" },
		"audience missing":     func(c jwt.MapClaims, _ *oidctest.Provider) { delete(c, "aud") },
		"two audiences no azp": func(c jwt.MapClaims, _ *oidctest.Provider) { c["aud"] = []string{oidctest.ClientID, "other"} },
		"azp other client":     func(c jwt.MapClaims, _ *oidctest.Provider) { c["azp"] = "other" },
		"expired":              func(c jwt.MapClaims, _ *oidctest.Provider) { c["exp"] = now.Add(-time.Hour).Unix() },
		"exp missing":          func(c jwt.MapClaims, _ *oidctest.Provider) { delete(c, "exp") },
		"iat missing":          func(c jwt.MapClaims, _ *oidctest.Provider) { delete(c, "iat") },
		"issued in the future": func(c jwt.MapClaims, _ *oidctest.Provider) {
			c["iat"] = now.Add(time.Hour).Unix()
			c["exp"] = now.Add(2 * time.Hour).Unix()
		},
		"not yet valid":    func(c jwt.MapClaims, _ *oidctest.Provider) { c["nbf"] = now.Add(time.Hour).Unix() },
		"subject missing":  func(c jwt.MapClaims, _ *oidctest.Provider) { delete(c, "sub") },
		"subject empty":    func(c jwt.MapClaims, _ *oidctest.Provider) { c["sub"] = "" },
		"forged signature": func(_ jwt.MapClaims, op *oidctest.Provider) { op.SignWith = forger },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, nil)
			h.op.Mutate = func(c jwt.MapClaims) { mutate(c, h.op) }
			// SignWith must be applied by the provider, not the claims hook.
			mutate(jwt.MapClaims{}, h.op)
			if _, err := h.login(); !errors.Is(err, oidcclient.ErrAuthenticationFailed) {
				t.Fatalf("accepted (err=%v)", err)
			}
		})
	}
	t.Run("two audiences with correct azp are accepted", func(t *testing.T) {
		h := newHarness(t, nil)
		h.op.Mutate = func(c jwt.MapClaims) { c["aud"] = []string{oidctest.ClientID, "other"}; c["azp"] = oidctest.ClientID }
		if _, err := h.login(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestUnsignedAndSymmetricTokensAreRejected(t *testing.T) {
	h := newHarness(t, nil)
	authURL, flow, _ := h.client.StartLogin()
	params, _ := h.op.Authorize(authURL)
	claims := h.op.IDTokenClaims(flow.Nonce)
	for name, token := range map[string]string{
		"alg none": func() string {
			s, _ := jwt.NewWithClaims(jwt.SigningMethodNone, claims).SignedString(jwt.UnsafeAllowNoneSignatureType)
			return s
		}(),
		"hs256 keyed with the public modulus": func() string {
			s, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(h.op.Key.N.Bytes())
			return s
		}(),
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"access_token":"a","token_type":"Bearer","id_token":"` + token + `"}`))
		}))
		client := reconfigured(t, h, server.URL)
		if _, err := client.Complete(context.Background(), flow, params); !errors.Is(err, oidcclient.ErrAuthenticationFailed) {
			t.Errorf("%s accepted: %v", name, err)
		}
		server.Close()
	}
}

// reconfigured builds a client identical to h's except for its token endpoint.
func reconfigured(t *testing.T, h *harness, tokenURL string) *oidcclient.Client {
	t.Helper()
	keys, err := keyfunc.NewDefaultCtx(context.Background(), []string{h.op.JWKSURL()})
	if err != nil {
		t.Fatal(err)
	}
	c, err := oidcclient.New(oidcclient.Config{Issuer: h.op.Issuer(), ClientID: oidctest.ClientID, ClientSecret: oidctest.ClientSecret, RedirectURI: redirectURI,
		Scopes: []string{"openid"}, Endpoints: oidcclient.Endpoints{Authorization: h.op.AuthorizeURL(), Token: tokenURL}, Keys: keys})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTokenEndpointFailures(t *testing.T) {
	t.Run("invalid_grant", func(t *testing.T) {
		h := newHarness(t, nil)
		h.op.TokenStatus = http.StatusBadRequest
		if _, err := h.login(); !errors.Is(err, oidcclient.ErrAuthenticationFailed) {
			t.Fatalf("err = %v", err)
		}
	})
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusTooManyRequests} {
		h := newHarness(t, nil)
		h.op.TokenStatus = status
		if _, err := h.login(); !errors.Is(err, oidcclient.ErrProviderUnavailable) {
			t.Errorf("status %d: err = %v", status, err)
		}
	}
	t.Run("provider down", func(t *testing.T) {
		h := newHarness(t, nil)
		authURL, flow, _ := h.client.StartLogin()
		params, _ := h.op.Authorize(authURL)
		h.op.Server.Close()
		if _, err := h.client.Complete(context.Background(), flow, params); !errors.Is(err, oidcclient.ErrProviderUnavailable) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("no id_token", func(t *testing.T) {
		h := newHarness(t, nil)
		h.op.OmitIDToken = true
		if _, err := h.login(); !errors.Is(err, oidcclient.ErrAuthenticationFailed) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("token_type not bearer", func(t *testing.T) {
		h := newHarness(t, nil)
		h.op.TokenType = "mac"
		if _, err := h.login(); !errors.Is(err, oidcclient.ErrAuthenticationFailed) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("token endpoint redirects are not followed", func(t *testing.T) {
		sink := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("redirect followed") }))
		defer sink.Close()
		redirector := httptest.NewServer(http.RedirectHandler(sink.URL, http.StatusTemporaryRedirect))
		defer redirector.Close()
		h := newHarness(t, nil)
		authURL, flow, _ := h.client.StartLogin()
		params, _ := h.op.Authorize(authURL)
		if _, err := reconfigured(t, h, redirector.URL).Complete(context.Background(), flow, params); err == nil {
			t.Fatal("redirecting token endpoint accepted")
		}
	})
}

func TestAuthorizationCodeAndPKCEAreSingleUse(t *testing.T) {
	h := newHarness(t, nil)
	authURL, flow, _ := h.client.StartLogin()
	params, _ := h.op.Authorize(authURL)
	if _, err := h.client.Complete(context.Background(), flow, params); err != nil {
		t.Fatal(err)
	}
	if _, err := h.client.Complete(context.Background(), flow, params); !errors.Is(err, oidcclient.ErrAuthenticationFailed) {
		t.Fatalf("replayed code accepted: %v", err)
	}
	// A different verifier cannot redeem a code (PKCE binding).
	authURL, flow, _ = h.client.StartLogin()
	params, _ = h.op.Authorize(authURL)
	flow.Verifier = strings.Repeat("a", 64)
	if _, err := h.client.Complete(context.Background(), flow, params); !errors.Is(err, oidcclient.ErrAuthenticationFailed) {
		t.Fatalf("wrong PKCE verifier accepted: %v", err)
	}
}

func TestAtHashBinding(t *testing.T) {
	h := newHarness(t, nil)
	h.op.AtHashAuto = true
	if _, err := h.login(); err != nil {
		t.Fatalf("correct at_hash rejected: %v", err)
	}
	h = newHarness(t, nil)
	h.op.AtHash = "AAAAAAAAAAAAAAAAAAAAAA"
	if _, err := h.login(); !errors.Is(err, oidcclient.ErrAuthenticationFailed) {
		t.Fatalf("wrong at_hash accepted: %v", err)
	}
}

func TestEmailHandling(t *testing.T) {
	t.Run("unverified email is reported unverified", func(t *testing.T) {
		h := newHarness(t, nil)
		h.op.EmailVerified = false
		id, err := h.login()
		if err != nil || id.EmailVerified {
			t.Fatalf("id=%+v err=%v", id, err)
		}
	})
	t.Run("string true is accepted", func(t *testing.T) {
		h := newHarness(t, nil)
		h.op.EmailVerified = "true"
		if id, err := h.login(); err != nil || !id.EmailVerified {
			t.Fatalf("id=%+v err=%v", id, err)
		}
	})
	t.Run("missing email completed from UserInfo for the same subject", func(t *testing.T) {
		h := newHarness(t, nil)
		h.op.Email = ""
		h.op.UserInfoClaims = func() map[string]any {
			return map[string]any{"sub": "idp-subject-1", "email": "info@example.com", "email_verified": true}
		}
		id, err := h.login()
		if err != nil || id.Email != "info@example.com" || !id.EmailVerified || h.op.UserInfoCalls != 1 {
			t.Fatalf("id=%+v err=%v calls=%d", id, err, h.op.UserInfoCalls)
		}
	})
	t.Run("UserInfo for a different subject is ignored", func(t *testing.T) {
		h := newHarness(t, nil)
		h.op.Email = ""
		h.op.UserInfoClaims = func() map[string]any {
			return map[string]any{"sub": "someone-else", "email": "victim@example.com", "email_verified": true}
		}
		if id, err := h.login(); err != nil || id.Email != "" || id.EmailVerified {
			t.Fatalf("id=%+v err=%v", id, err)
		}
	})
	t.Run("malformed email dropped", func(t *testing.T) {
		h := newHarness(t, nil)
		h.op.Email = "not an address"
		if id, err := h.login(); err != nil || id.Email != "" || id.EmailVerified {
			t.Fatalf("id=%+v err=%v", id, err)
		}
	})
}

func TestDiscovery(t *testing.T) {
	policy := func(op *oidctest.Provider) oidcclient.EndpointPolicy {
		return oidcclient.EndpointPolicy{IssuerHost: strings.TrimPrefix(op.Issuer(), "http://")}
	}
	t.Run("valid", func(t *testing.T) {
		op := oidctest.New(t)
		md, err := oidcclient.Discover(context.Background(), nil, op.Issuer(), policy(op))
		if err != nil || md.TokenEndpoint != op.TokenURL() || md.JWKSURI != op.JWKSURL() || md.EndSessionEndpoint == "" {
			t.Fatalf("md=%+v err=%v", md, err)
		}
	})
	bad := map[string]func(map[string]any){
		"issuer mismatch":         func(d map[string]any) { d["issuer"] = "https://evil.example" },
		"issuer with extra slash": func(d map[string]any) { d["issuer"] = d["issuer"].(string) + "/" },
		"foreign authorization":   func(d map[string]any) { d["authorization_endpoint"] = "https://evil.example/authorize" },
		"foreign token endpoint":  func(d map[string]any) { d["token_endpoint"] = "https://evil.example/token" },
		"foreign jwks":            func(d map[string]any) { d["jwks_uri"] = "https://evil.example/jwks" },
		"foreign end_session":     func(d map[string]any) { d["end_session_endpoint"] = "https://evil.example/logout" },
		"plain http remote token": func(d map[string]any) { d["token_endpoint"] = "http://idp.internal/token" },
		"credentials in endpoint": func(d map[string]any) { d["token_endpoint"] = "http://user:pw@127.0.0.1/token" },
		"javascript scheme":       func(d map[string]any) { d["authorization_endpoint"] = "javascript:alert(1)" },
		"missing token endpoint":  func(d map[string]any) { delete(d, "token_endpoint") },
		"code flow not supported": func(d map[string]any) { d["response_types_supported"] = []string{"id_token"} },
		"PKCE S256 not supported": func(d map[string]any) { d["code_challenge_methods_supported"] = []string{"plain"} },
	}
	for name, mutate := range bad {
		t.Run(name, func(t *testing.T) {
			op := oidctest.New(t)
			op.Discovery = mutate
			if _, err := oidcclient.Discover(context.Background(), nil, op.Issuer(), policy(op)); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	t.Run("operator can allow an additional endpoint host", func(t *testing.T) {
		op := oidctest.New(t)
		other := httptest.NewServer(http.NotFoundHandler())
		defer other.Close()
		op.Discovery = func(d map[string]any) { d["token_endpoint"] = other.URL + "/token" }
		p := policy(op)
		if _, err := oidcclient.Discover(context.Background(), nil, op.Issuer(), p); err == nil {
			t.Fatal("foreign host accepted without allow-list")
		}
		p.ExtraHosts = []string{strings.TrimPrefix(other.URL, "http://")}
		if _, err := oidcclient.Discover(context.Background(), nil, op.Issuer(), p); err != nil {
			t.Fatalf("allow-listed host rejected: %v", err)
		}
	})
	t.Run("provider unavailable", func(t *testing.T) {
		op := oidctest.New(t)
		issuer, p := op.Issuer(), policy(op)
		op.Server.Close()
		if _, err := oidcclient.Discover(context.Background(), nil, issuer, p); !errors.Is(err, oidcclient.ErrProviderUnavailable) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("insecure remote issuer rejected before any request", func(t *testing.T) {
		if _, err := oidcclient.Discover(context.Background(), nil, "http://idp.example.com", oidcclient.EndpointPolicy{}); err == nil {
			t.Fatal("accepted")
		}
	})
}

func TestSealer(t *testing.T) {
	secret := strings.Repeat("s", 40)
	session, err := oidcclient.NewSealer(secret, "session")
	if err != nil {
		t.Fatal(err)
	}
	flow, _ := oidcclient.NewSealer(secret, "flow")
	type payload struct{ A string }
	sealed, err := session.Seal(payload{A: "secret-value"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "secret-value") {
		t.Fatal("payload is readable in the cookie value")
	}
	var out payload
	if err := session.Open(sealed, &out); err != nil || out.A != "secret-value" {
		t.Fatalf("round trip: %v %+v", err, out)
	}
	if err := flow.Open(sealed, &out); err == nil {
		t.Fatal("a session value opened as a flow value")
	}
	other, _ := oidcclient.NewSealer(strings.Repeat("t", 40), "session")
	if err := other.Open(sealed, &out); err == nil {
		t.Fatal("value opened with a different secret")
	}
	flipped := []byte(sealed)
	flipped[len(flipped)/2] ^= 1
	for _, v := range []string{string(flipped), sealed[:len(sealed)-4], "", "!!!", strings.Repeat("A", 5000)} {
		if err := session.Open(v, &out); err == nil {
			t.Errorf("tampered value %q accepted", v[:min(len(v), 12)])
		}
	}
	if _, err := oidcclient.NewSealer("short", "session"); err == nil {
		t.Fatal("short secret accepted")
	}
	a, _ := session.Seal(payload{A: "x"})
	b, _ := session.Seal(payload{A: "x"})
	if a == b {
		t.Fatal("nonce reuse")
	}
}

func TestReplayGuard(t *testing.T) {
	guard := oidcclient.NewReplayGuard()
	now := time.Now()
	if !guard.Consume("a", now, now.Add(time.Minute)) || guard.Consume("a", now, now.Add(time.Minute)) {
		t.Fatal("an identifier must be consumable exactly once")
	}
	if !guard.Consume("a", now.Add(2*time.Minute), now.Add(3*time.Minute)) {
		t.Fatal("expired identifiers must be forgotten")
	}
	for i := 0; i < 10050; i++ { // bounded memory, and never refuses new sign-ins
		if !guard.Consume(strings.Repeat("x", 3)+string(rune('A'+i%50))+time.Duration(i).String(), now, now.Add(time.Hour)) {
			t.Fatalf("new identifier %d refused", i)
		}
	}
}
