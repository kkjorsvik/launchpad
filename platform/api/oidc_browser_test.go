package api

// Mock-provider tests for generic OIDC browser login. They drive the real HTTP
// handlers against oidctest, a deterministic fake OpenID Provider with freshly
// generated keys. They prove Launchpad's protocol and session handling; they
// do not prove interoperability with any real provider.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/kkjorsvik/launchpad/platform/auth/oidcclient"
	"github.com/kkjorsvik/launchpad/platform/auth/oidcclient/oidctest"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

const (
	browserSecret = "0123456789abcdef0123456789abcdef-oidc-session-secret"
	apiAudience   = "launchpad-api"
)

type browserFixture struct {
	t      *testing.T
	op     *oidctest.Provider
	server *httptest.Server
	origin string
	auth   *OIDCBrowserAuthenticator
	res    *resolver
	repo   *fakeRepo
	jar    *cookiejar.Jar
	client *http.Client
	logs   *bytes.Buffer

	mu     sync.Mutex
	offset time.Duration
}

func (f *browserFixture) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return time.Now().Add(f.offset)
}

func (f *browserFixture) advance(d time.Duration) { f.mu.Lock(); f.offset += d; f.mu.Unlock() }

func newBrowserFixture(t *testing.T, tune func(*OIDCBrowserConfig, *oidctest.Provider)) *browserFixture {
	t.Helper()
	f := &browserFixture{t: t, op: oidctest.New(t), logs: &bytes.Buffer{}}
	log.SetOutput(f.logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	f.server = httptest.NewUnstartedServer(nil)
	f.origin = "http://" + f.server.Listener.Addr().String()
	f.res = &resolver{known: map[string]domain.UserID{f.op.Issuer() + "|" + f.op.Subject: userAdmin}, emptyFor: map[string]bool{}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	bearer, err := NewOIDCAuthenticator(ctx, OIDCConfig{Issuer: f.op.Issuer(), Audience: apiAudience, JWKSURL: f.op.JWKSURL(), UserInfoURL: f.op.UserInfoURL()}, f.res)
	if err != nil {
		t.Fatal(err)
	}
	client, err := oidcclient.New(oidcclient.Config{
		Issuer: f.op.Issuer(), ClientID: oidctest.ClientID, ClientSecret: oidctest.ClientSecret, RedirectURI: f.origin + "/auth/callback",
		Scopes:    []string{"openid", "email"},
		Endpoints: oidcclient.Endpoints{Authorization: f.op.AuthorizeURL(), Token: f.op.TokenURL(), UserInfo: f.op.UserInfoURL()},
		Keys:      bearer.KeyFunc(),
	})
	if err != nil {
		t.Fatal(err)
	}
	config := OIDCBrowserConfig{Client: client, Issuer: f.op.Issuer(), ClientID: oidctest.ClientID, BrowserOrigin: f.origin,
		RedirectURI: f.origin + "/auth/callback", LogoutRedirectURI: f.origin + "/", EndSessionURL: f.op.EndSessionURL(),
		SessionSecret: browserSecret, Bearer: bearer, Users: f.res, Now: f.now}
	if tune != nil {
		tune(&config, f.op)
	}
	f.auth, err = NewOIDCBrowserAuthenticator(config)
	if err != nil {
		t.Fatal(err)
	}
	f.repo = newFakeRepo()
	api, err := NewHandler(testOrg, f.repo, f.auth)
	if err != nil {
		t.Fatal(err)
	}
	f.server.Config.Handler = f.auth.Wrap(api)
	f.server.Start()
	t.Cleanup(f.server.Close)
	f.jar, _ = cookiejar.New(nil)
	f.client = &http.Client{Jar: f.jar, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return f
}

func (f *browserFixture) do(client *http.Client, method, path string, headers map[string]string, body string) (*http.Response, string) {
	f.t.Helper()
	request, err := http.NewRequest(method, f.origin+path, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := client.Do(request)
	if err != nil {
		f.t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	return response, string(data)
}

func (f *browserFixture) get(path string) (*http.Response, string) {
	return f.do(f.client, "GET", path, nil, "")
}

// start performs GET /auth/login and returns the provider authorization URL and flow cookie.
func (f *browserFixture) start(path string) (string, *http.Cookie) {
	f.t.Helper()
	response, _ := f.get(path)
	if response.StatusCode != http.StatusFound {
		f.t.Fatalf("login status %d", response.StatusCode)
	}
	return response.Header.Get("Location"), findCookie(response, "launchpad_auth_flow")
}

func findCookie(response *http.Response, name string) *http.Cookie {
	for _, c := range response.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// login completes a full successful sign-in through the jar and returns the callback response.
func (f *browserFixture) login() *http.Response {
	f.t.Helper()
	authURL, _ := f.start("/auth/login?return_to=/console/")
	params, err := f.op.Authorize(authURL)
	if err != nil {
		f.t.Fatal(err)
	}
	response, _ := f.get("/auth/callback?" + params.Encode())
	return response
}

func (f *browserFixture) sessionCookieValue() string {
	u, _ := url.Parse(f.origin)
	for _, c := range f.jar.Cookies(u) {
		if c.Name == "launchpad_session" {
			return c.Value
		}
	}
	return ""
}

func (f *browserFixture) csrfValue() string {
	u, _ := url.Parse(f.origin)
	for _, c := range f.jar.Cookies(u) {
		if c.Name == "launchpad_csrf" {
			return c.Value
		}
	}
	return ""
}

func TestBrowserLoginEndToEnd(t *testing.T) {
	f := newBrowserFixture(t, nil)
	response, _ := f.get("/auth/login")
	location := response.Header.Get("Location")
	if response.StatusCode != http.StatusFound || !strings.HasPrefix(location, f.op.AuthorizeURL()+"?") {
		t.Fatalf("login = %d %s", response.StatusCode, location)
	}
	q, _ := url.Parse(location)
	query := q.Query()
	if query.Get("code_challenge_method") != "S256" || query.Get("response_type") != "code" || query.Get("redirect_uri") != f.origin+"/auth/callback" ||
		query.Get("state") == "" || query.Get("nonce") == "" {
		t.Fatalf("authorization request = %v", query)
	}
	flow := findCookie(response, "launchpad_auth_flow")
	if flow == nil || !flow.HttpOnly || flow.SameSite != http.SameSiteLaxMode || flow.Path != "/auth/callback" || flow.MaxAge != 600 {
		t.Fatalf("flow cookie = %+v", flow)
	}
	if strings.Contains(flow.Value, query.Get("state")) || strings.Contains(flow.Value, query.Get("nonce")) {
		t.Fatal("flow cookie exposes state or nonce in the clear")
	}

	params, err := f.op.Authorize(location)
	if err != nil {
		t.Fatal(err)
	}
	callback, body := f.get("/auth/callback?" + params.Encode())
	if callback.StatusCode != http.StatusSeeOther || callback.Header.Get("Location") != f.origin+"/console/" {
		t.Fatalf("callback = %d %s %s", callback.StatusCode, callback.Header.Get("Location"), body)
	}
	session, csrf := findCookie(callback, "launchpad_session"), findCookie(callback, "launchpad_csrf")
	if session == nil || !session.HttpOnly || session.SameSite != http.SameSiteLaxMode || session.Path != "/" || session.MaxAge != int((8*time.Hour).Seconds()) {
		t.Fatalf("session cookie = %+v", session)
	}
	if csrf == nil || csrf.HttpOnly || csrf.SameSite != http.SameSiteStrictMode || csrf.Value == "" {
		t.Fatalf("csrf cookie = %+v", csrf)
	}
	if cleared := findCookie(callback, "launchpad_auth_flow"); cleared == nil || cleared.MaxAge >= 0 {
		t.Fatal("flow cookie not cleared after the callback")
	}
	for _, secret := range []string{f.op.LastAccess, f.op.LastIDToken, oidctest.ClientSecret, params.Get("code")} {
		if secret != "" && (strings.Contains(session.Value, secret) || strings.Contains(csrf.Value, secret)) {
			t.Fatal("a provider credential is present in a cookie")
		}
	}

	if r, b := f.get("/v1/services"); r.StatusCode != http.StatusOK {
		t.Fatalf("authenticated API call = %d %s", r.StatusCode, b)
	}
	r, b := f.get("/auth/session")
	var probe map[string]any
	_ = json.Unmarshal([]byte(b), &probe)
	if r.StatusCode != http.StatusOK || probe["provider_subject"] != "idp-subject-1" {
		t.Fatalf("session probe = %d %s", r.StatusCode, b)
	}
	if strings.Contains(b, f.op.LastAccess) || strings.Contains(b, f.op.LastIDToken) {
		t.Fatal("a token appears in an API response")
	}
}

func TestSecureCookieAttributes(t *testing.T) {
	f := newBrowserFixture(t, func(c *OIDCBrowserConfig, _ *oidctest.Provider) { c.CookieSecure = true })
	login, flow := f.start("/auth/login")
	_ = login
	if !flow.Secure {
		t.Fatal("flow cookie not Secure")
	}
	params, _ := f.op.Authorize(login)
	r, _ := f.do(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, "GET", "/auth/callback?"+params.Encode(),
		map[string]string{"Cookie": "launchpad_auth_flow=" + flow.Value}, "")
	if s, c := findCookie(r, "launchpad_session"), findCookie(r, "launchpad_csrf"); s == nil || !s.Secure || c == nil || !c.Secure {
		t.Fatalf("session/csrf cookies not Secure: %+v %+v", s, c)
	}
}

// bearerResponse is what the existing bearer-token path returns for the same
// subject: the browser session must be authorized identically.
func (f *browserFixture) bearerResponse(path string) (int, string) {
	r, body := f.do(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, "GET", path,
		map[string]string{"Authorization": "Bearer " + f.op.AccessToken(f.op.Subject, apiAudience)}, "")
	return r.StatusCode, body
}

func TestUnknownAndSuspendedLaunchpadUsersGetNoAccess(t *testing.T) {
	cases := map[string]func(*browserFixture){
		"unknown subject":              func(f *browserFixture) { f.op.Subject = "not-a-launchpad-user" },
		"suspended user":               func(f *browserFixture) { f.res.known[f.op.Issuer()+"|"+f.op.Subject] = userSuspend },
		"suspended membership":         func(f *browserFixture) { f.repo.world.suspendedMembership = true },
		"user with no platform record": func(f *browserFixture) { f.res.known[f.op.Issuer()+"|"+f.op.Subject] = userGhost },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newBrowserFixture(t, nil)
			setup(f)
			if r := f.login(); r.StatusCode != http.StatusSeeOther {
				t.Fatalf("the sign-in itself should succeed so the user can bootstrap or accept an invitation: %d", r.StatusCode)
			}
			for _, path := range []string{"/v1/services", "/v1/users", "/v1/teams"} {
				r, body := f.get(path)
				wantStatus, wantBody := f.bearerResponse(path)
				if r.StatusCode != wantStatus || body != wantBody {
					t.Fatalf("%s: browser session = %d %s, bearer = %d %s", path, r.StatusCode, body, wantStatus, wantBody)
				}
				if r.StatusCode == http.StatusOK && (strings.Contains(body, "svc-a") || path == "/v1/users") {
					t.Fatalf("%s: external login granted Launchpad access: %s", path, body)
				}
			}
			// The probe still works, because bootstrap needs the subject.
			if r, _ := f.get("/auth/session"); r.StatusCode != http.StatusOK {
				t.Fatalf("session probe = %d", r.StatusCode)
			}
		})
	}
}

func TestSuspensionTakesEffectOnTheNextRequest(t *testing.T) {
	f := newBrowserFixture(t, nil)
	f.login()
	if r, _ := f.get("/v1/services"); r.StatusCode != http.StatusOK {
		t.Fatal("setup failed")
	}
	f.res.known[f.op.Issuer()+"|"+f.op.Subject] = userSuspend
	if r, body := f.get("/v1/users"); r.StatusCode == http.StatusOK {
		t.Fatalf("an existing session kept administrative access after the user was suspended: %s", body)
	}
}

func TestNoAutomaticAccountLinkingByEmail(t *testing.T) {
	f := newBrowserFixture(t, nil)
	f.op.Subject = "a-different-subject-with-the-admins-email"
	f.op.Email, f.op.EmailVerified = "admin@example.com", true
	f.login()
	if r, body := f.get("/v1/users"); r.StatusCode == http.StatusOK {
		t.Fatalf("a verified matching email linked a new subject to an existing user: %s", body)
	}
	for _, lookup := range f.res.lookups {
		if strings.Contains(lookup, "@") {
			t.Fatalf("identity was looked up by email: %q", lookup)
		}
	}
}

func TestCallbackRejections(t *testing.T) {
	type attempt func(f *browserFixture, authURL string, flow *http.Cookie, params url.Values) (*http.Response, string)
	call := func(f *browserFixture, flow *http.Cookie, params url.Values) (*http.Response, string) {
		headers := map[string]string{}
		if flow != nil {
			headers["Cookie"] = "launchpad_auth_flow=" + flow.Value
		}
		return f.do(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, "GET", "/auth/callback?"+params.Encode(), headers, "")
	}
	cases := map[string]attempt{
		"state mismatch": func(f *browserFixture, _ string, flow *http.Cookie, p url.Values) (*http.Response, string) {
			p.Set("state", "attacker-state")
			return call(f, flow, p)
		},
		"no flow cookie": func(f *browserFixture, _ string, _ *http.Cookie, p url.Values) (*http.Response, string) {
			return call(f, nil, p)
		},
		"tampered flow cookie": func(f *browserFixture, _ string, flow *http.Cookie, p url.Values) (*http.Response, string) {
			bad := []byte(flow.Value)
			bad[len(bad)/2] ^= 1
			return call(f, &http.Cookie{Value: string(bad)}, p)
		},
		"garbage flow cookie": func(f *browserFixture, _ string, _ *http.Cookie, p url.Values) (*http.Response, string) {
			return call(f, &http.Cookie{Value: "AAAA"}, p)
		},
		"missing code": func(f *browserFixture, _ string, flow *http.Cookie, p url.Values) (*http.Response, string) {
			p.Del("code")
			return call(f, flow, p)
		},
		"provider error response": func(f *browserFixture, _ string, flow *http.Cookie, p url.Values) (*http.Response, string) {
			return call(f, flow, url.Values{"error": {"access_denied"}, "error_description": {"<script>alert(1)</script>"}, "state": p["state"]})
		},
		"expired flow": func(f *browserFixture, _ string, flow *http.Cookie, p url.Values) (*http.Response, string) {
			f.advance(11 * time.Minute)
			return call(f, flow, p)
		},
		"nonce mismatch": func(f *browserFixture, _ string, flow *http.Cookie, p url.Values) (*http.Response, string) {
			f.op.Mutate = func(c jwt.MapClaims) { c["nonce"] = "other" }
			return call(f, flow, p)
		},
		"wrong issuer in ID token": func(f *browserFixture, _ string, flow *http.Cookie, p url.Values) (*http.Response, string) {
			f.op.Mutate = func(c jwt.MapClaims) { c["iss"] = "https://evil.example" }
			return call(f, flow, p)
		},
		"wrong audience in ID token": func(f *browserFixture, _ string, flow *http.Cookie, p url.Values) (*http.Response, string) {
			f.op.Mutate = func(c jwt.MapClaims) { c["aud"] = "someone-else" }
			return call(f, flow, p)
		},
		"expired ID token": func(f *browserFixture, _ string, flow *http.Cookie, p url.Values) (*http.Response, string) {
			f.op.Mutate = func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() }
			return call(f, flow, p)
		},
		"missing sub": func(f *browserFixture, _ string, flow *http.Cookie, p url.Values) (*http.Response, string) {
			f.op.Mutate = func(c jwt.MapClaims) { delete(c, "sub") }
			return call(f, flow, p)
		},
		"token exchange rejected": func(f *browserFixture, _ string, flow *http.Cookie, p url.Values) (*http.Response, string) {
			f.op.TokenStatus = http.StatusBadRequest
			return call(f, flow, p)
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			f := newBrowserFixture(t, nil)
			authURL, flow := f.start("/auth/login")
			params, err := f.op.Authorize(authURL)
			if err != nil {
				t.Fatal(err)
			}
			response, body := run(f, authURL, flow, params)
			if response.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status %d body %s", response.StatusCode, body)
			}
			if findCookie(response, "launchpad_session") != nil {
				t.Fatal("a session was issued for a rejected callback")
			}
			if cleared := findCookie(response, "launchpad_auth_flow"); cleared == nil || cleared.MaxAge >= 0 {
				t.Fatal("flow cookie not cleared")
			}
			if strings.Contains(body, "script") || strings.Contains(body, "attacker") {
				t.Fatalf("callback reflected untrusted input: %s", body)
			}
		})
	}
}

func TestCallbackReplayIsBlocked(t *testing.T) {
	f := newBrowserFixture(t, nil)
	authURL, flow := f.start("/auth/login")
	params, _ := f.op.Authorize(authURL)
	attacker := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	send := func(p url.Values) *http.Response {
		r, _ := f.do(attacker, "GET", "/auth/callback?"+p.Encode(), map[string]string{"Cookie": "launchpad_auth_flow=" + flow.Value}, "")
		return r
	}
	if r := send(params); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("first use = %d", r.StatusCode)
	}
	if r := send(params); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replay of the same callback = %d", r.StatusCode)
	}
	// Even with a FRESH, valid authorization code for the same state (so the
	// provider would accept it), the captured flow cookie cannot be reused.
	fresh, err := f.op.Authorize(authURL)
	if err != nil {
		t.Fatal(err)
	}
	if r := send(fresh); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("flow reuse with a fresh code = %d", r.StatusCode)
	}
}

func TestProviderUnavailableIsReportedAs503(t *testing.T) {
	f := newBrowserFixture(t, nil)
	authURL, flow := f.start("/auth/login")
	params, _ := f.op.Authorize(authURL)
	f.op.Server.Close()
	r, body := f.do(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, "GET",
		"/auth/callback?"+params.Encode(), map[string]string{"Cookie": "launchpad_auth_flow=" + flow.Value}, "")
	if r.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "authentication_unavailable") {
		t.Fatalf("status %d body %s", r.StatusCode, body)
	}
}

func TestOpenRedirectIsImpossible(t *testing.T) {
	for _, candidate := range []string{"https://evil.example/", "//evil.example", "/\\evil.example", "javascript:alert(1)", "/console/../../evil", "%2F%2Fevil.example", "", "/auth/session/../x"} {
		f := newBrowserFixture(t, nil)
		authURL, _ := f.start("/auth/login?return_to=" + url.QueryEscape(candidate))
		params, _ := f.op.Authorize(authURL)
		r, _ := f.get("/auth/callback?" + params.Encode())
		location := r.Header.Get("Location")
		if r.StatusCode != http.StatusSeeOther || (location != f.origin+"/console/" && location != f.origin+"/auth/session") {
			t.Errorf("return_to %q redirected to %q (%d)", candidate, location, r.StatusCode)
		}
	}
	f := newBrowserFixture(t, nil)
	authURL, _ := f.start("/auth/login?return_to=/auth/session")
	params, _ := f.op.Authorize(authURL)
	if r, _ := f.get("/auth/callback?" + params.Encode()); r.Header.Get("Location") != f.origin+"/auth/session" {
		t.Fatalf("the documented bootstrap destination was not honored: %s", r.Header.Get("Location"))
	}
}

func TestSessionExpiryAndTampering(t *testing.T) {
	f := newBrowserFixture(t, func(c *OIDCBrowserConfig, _ *oidctest.Provider) { c.SessionTTL = time.Hour })
	f.login()
	if r, _ := f.get("/v1/services"); r.StatusCode != http.StatusOK {
		t.Fatal("setup failed")
	}
	valid := f.sessionCookieValue()

	other := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	withCookie := func(value string) (*http.Response, string) {
		return f.do(other, "GET", "/v1/services", map[string]string{"Cookie": "launchpad_session=" + value}, "")
	}
	flipped := []byte(valid)
	flipped[len(flipped)/2] ^= 1
	for name, value := range map[string]string{"tampered": string(flipped), "truncated": valid[:20], "garbage": "not-a-session"} {
		r, _ := withCookie(value)
		if r.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s session accepted: %d", name, r.StatusCode)
		}
		if cleared := findCookie(r, "launchpad_session"); cleared == nil || cleared.MaxAge >= 0 {
			t.Errorf("%s session cookie was not cleared", name)
		}
	}
	forgedSealer, _ := oidcclient.NewSealer("a-completely-different-secret-of-32-bytes!!", "session")
	forged, _ := forgedSealer.Seal(oidcSession{Issuer: f.op.Issuer(), Subject: f.op.Subject, IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()})
	if r, _ := withCookie(forged); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("session sealed with another secret accepted: %d", r.StatusCode)
	}
	// A flow value must not be usable as a session (purpose separation).
	flowSealer, _ := oidcclient.NewSealer(browserSecret, "flow")
	asFlow, _ := flowSealer.Seal(oidcSession{Issuer: f.op.Issuer(), Subject: f.op.Subject, IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()})
	if r, _ := withCookie(asFlow); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("flow-purpose value accepted as a session: %d", r.StatusCode)
	}
	// A validly sealed session for another issuer is refused.
	sessionSealer, _ := oidcclient.NewSealer(browserSecret, "session")
	foreign, _ := sessionSealer.Seal(oidcSession{Issuer: "https://other-idp.example", Subject: f.op.Subject, IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()})
	if r, _ := withCookie(foreign); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("session for another issuer accepted: %d", r.StatusCode)
	}

	f.advance(61 * time.Minute)
	r, _ := f.get("/v1/services")
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired session accepted: %d", r.StatusCode)
	}
	if cleared := findCookie(r, "launchpad_session"); cleared == nil || cleared.MaxAge >= 0 {
		t.Fatal("expired session cookie was not cleared")
	}
}

func TestSessionFixationAndRotation(t *testing.T) {
	f := newBrowserFixture(t, nil)
	first := f.login()
	firstSession, firstCSRF := findCookie(first, "launchpad_session"), findCookie(first, "launchpad_csrf")
	// A planted pre-login session value must not survive: a new login issues a
	// fresh session and a fresh CSRF token.
	second := f.login()
	secondSession, secondCSRF := findCookie(second, "launchpad_session"), findCookie(second, "launchpad_csrf")
	if secondSession == nil || secondSession.Value == firstSession.Value || secondCSRF.Value == firstCSRF.Value {
		t.Fatal("login reused the previous session or CSRF token")
	}
}

func TestCSRFProtectionForBrowserSessions(t *testing.T) {
	f := newBrowserFixture(t, nil)
	f.login()
	csrf := f.csrfValue()
	post := func(headers map[string]string) (*http.Response, string) {
		return f.do(f.client, "POST", "/v1/teams", headers, `{}`)
	}
	for name, headers := range map[string]map[string]string{
		"no token":     {"Origin": f.origin},
		"wrong token":  {"Origin": f.origin, "X-CSRF-Token": "nope"},
		"wrong origin": {"Origin": "https://evil.example", "X-CSRF-Token": csrf},
		"no origin":    {"X-CSRF-Token": csrf},
	} {
		if r, body := post(headers); r.StatusCode != http.StatusForbidden || !strings.Contains(body, "csrf_validation_failed") {
			t.Errorf("%s: %d %s", name, r.StatusCode, body)
		}
	}
	if _, body := post(map[string]string{"Origin": f.origin, "X-CSRF-Token": csrf}); strings.Contains(body, "csrf_validation_failed") {
		t.Fatal("a correctly protected request was rejected by CSRF protection")
	}
	// Logout is state-changing and must be protected too.
	if r, _ := f.do(f.client, "POST", "/auth/logout", map[string]string{"Origin": "https://evil.example"}, ""); r.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin logout = %d", r.StatusCode)
	}
}

func TestBrowserLogout(t *testing.T) {
	f := newBrowserFixture(t, nil)
	f.login()
	r, body := f.do(f.client, "POST", "/auth/logout", map[string]string{"Origin": f.origin, "X-CSRF-Token": f.csrfValue(), "Accept": "application/json"}, "{}")
	if r.StatusCode != http.StatusOK {
		t.Fatalf("logout = %d %s", r.StatusCode, body)
	}
	var out map[string]string
	_ = json.Unmarshal([]byte(body), &out)
	target, err := url.Parse(out["redirect_url"])
	if err != nil || !strings.HasPrefix(out["redirect_url"], f.op.EndSessionURL()+"?") ||
		target.Query().Get("client_id") != oidctest.ClientID || target.Query().Get("post_logout_redirect_uri") != f.origin+"/" {
		t.Fatalf("RP-initiated logout URL = %q", out["redirect_url"])
	}
	if strings.Contains(out["redirect_url"], "id_token_hint") {
		t.Fatal("logout leaks a token")
	}
	if s := findCookie(r, "launchpad_session"); s == nil || s.MaxAge >= 0 {
		t.Fatal("session cookie not cleared")
	}
	if r, _ := f.get("/v1/services"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("API still authenticated after logout: %d", r.StatusCode)
	}
	// Without a provider end-session endpoint, logout is local and returns home.
	g := newBrowserFixture(t, func(c *OIDCBrowserConfig, _ *oidctest.Provider) { c.EndSessionURL = "" })
	g.login()
	_, body = g.do(g.client, "POST", "/auth/logout", map[string]string{"Origin": g.origin, "X-CSRF-Token": g.csrfValue(), "Accept": "application/json"}, "{}")
	_ = json.Unmarshal([]byte(body), &out)
	if out["redirect_url"] != g.origin+"/" {
		t.Fatalf("local logout redirect = %q", out["redirect_url"])
	}
}

func TestBearerTokensStillWorkAndIDTokensAreNotAPICredentials(t *testing.T) {
	f := newBrowserFixture(t, nil)
	bearer := func(token string) int {
		r, _ := f.do(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, "GET", "/v1/services",
			map[string]string{"Authorization": "Bearer " + token}, "")
		return r.StatusCode
	}
	if status := bearer(f.op.AccessToken(f.op.Subject, apiAudience)); status != http.StatusOK {
		t.Fatalf("valid access token = %d", status)
	}
	if status := bearer(f.op.AccessToken(f.op.Subject, "another-audience")); status != http.StatusUnauthorized {
		t.Fatalf("access token for another audience = %d", status)
	}
	// An ID token from a real login, presented as an API credential, is refused.
	f.login()
	if status := bearer(f.op.LastIDToken); status != http.StatusUnauthorized {
		t.Fatalf("ID token accepted as an API bearer credential: %d", status)
	}
	// Even an ID token whose audience happens to be the API audience lacks the
	// at+jwt type and is refused.
	f.op.Mutate = func(c jwt.MapClaims) { c["aud"] = apiAudience }
	if status := bearer(f.op.SignIDToken("n")); status != http.StatusUnauthorized {
		t.Fatalf("ID token with API audience accepted: %d", status)
	}
}

func TestSessionDoesNotOverrideAnExplicitBearerCredential(t *testing.T) {
	f := newBrowserFixture(t, nil)
	f.login() // valid session cookie in the jar
	r, _ := f.do(f.client, "GET", "/v1/services", map[string]string{"Authorization": "Bearer garbage"}, "")
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a bad bearer header fell back to the cookie session: %d", r.StatusCode)
	}
}

func TestInvitationAcceptanceIdentity(t *testing.T) {
	request := func(f *browserFixture) (domain.VerifiedExternalIdentity, error) {
		r := httptest.NewRequest("POST", "/v1/invitations/accept", nil)
		r.AddCookie(&http.Cookie{Name: "launchpad_session", Value: f.sessionCookieValue()})
		return f.auth.AuthenticateExternal(context.Background(), r)
	}
	f := newBrowserFixture(t, nil)
	f.login()
	identity, err := request(f)
	if err != nil || identity.Email != "admin@example.com" || identity.Subject != "idp-subject-1" || identity.Issuer != f.op.Issuer() {
		t.Fatalf("identity=%+v err=%v", identity, err)
	}
	g := newBrowserFixture(t, nil)
	g.op.EmailVerified = false
	g.login()
	if _, err := request(g); err == nil {
		t.Fatal("an unverified email was accepted for invitation acceptance")
	}
	h := newBrowserFixture(t, nil)
	h.op.Email = ""
	h.login()
	if _, err := request(h); err == nil {
		t.Fatal("a session without an email was accepted for invitation acceptance")
	}
}

func TestBrowserConsoleServedWithSecurityHeaders(t *testing.T) {
	f := newBrowserFixture(t, nil)
	r, body := f.get("/console/")
	if r.StatusCode != http.StatusOK || !strings.Contains(body, "<html") {
		t.Fatalf("console = %d", r.StatusCode)
	}
	if csp := r.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("CSP = %q", csp)
	}
	if r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("security headers missing")
	}
	if root, _ := f.get("/"); root.StatusCode != http.StatusSeeOther || root.Header.Get("Location") != "/console/" {
		t.Fatalf("root = %d %s", root.StatusCode, root.Header.Get("Location"))
	}
}

func TestCredentialsNeverAppearInLogsOrResponses(t *testing.T) {
	f := newBrowserFixture(t, nil)
	authURL, flow := f.start("/auth/login")
	params, _ := f.op.Authorize(authURL)
	q, _ := url.Parse(authURL)
	f.op.Mutate = func(c jwt.MapClaims) { c["nonce"] = "wrong" } // force a rejected login
	response, body := f.do(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, "GET",
		"/auth/callback?"+params.Encode(), map[string]string{"Cookie": "launchpad_auth_flow=" + flow.Value}, "")
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", response.StatusCode)
	}
	secrets := []string{params.Get("code"), params.Get("state"), q.Query().Get("nonce"), q.Query().Get("code_challenge"), oidctest.ClientSecret, f.op.LastAccess, f.op.LastIDToken, flow.Value}
	haystacks := map[string]string{"log": f.logs.String(), "body": body, "headers": headersToString(response.Header)}
	for where, text := range haystacks {
		for _, secret := range secrets {
			if secret != "" && strings.Contains(text, secret) {
				t.Errorf("a credential (%.8s…) leaked into the %s", secret, where)
			}
		}
	}
}

func headersToString(h http.Header) string {
	var b strings.Builder
	for k, v := range h {
		b.WriteString(k + ": " + strings.Join(v, ",") + "\n")
	}
	return b.String()
}

func TestBrowserConfigurationValidation(t *testing.T) {
	f := newBrowserFixture(t, nil)
	good := OIDCBrowserConfig{Client: f.auth.config.Client, Issuer: f.op.Issuer(), ClientID: oidctest.ClientID, BrowserOrigin: browserOrigin,
		RedirectURI: browserOrigin + "/auth/callback", LogoutRedirectURI: browserOrigin + "/", SessionSecret: browserSecret, Bearer: f.auth.config.Bearer, Users: f.res}
	if _, err := NewOIDCBrowserAuthenticator(good); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	cases := map[string]func(*OIDCBrowserConfig){
		"short secret":        func(c *OIDCBrowserConfig) { c.SessionSecret = "short" },
		"redirect off origin": func(c *OIDCBrowserConfig) { c.RedirectURI = "http://127.0.0.1:9999/auth/callback" },
		"redirect wrong path": func(c *OIDCBrowserConfig) { c.RedirectURI = browserOrigin + "/callback" },
		"redirect with query": func(c *OIDCBrowserConfig) { c.RedirectURI = browserOrigin + "/auth/callback?x=1" },
		"logout off origin":   func(c *OIDCBrowserConfig) { c.LogoutRedirectURI = "https://evil.example/" },
		"remote http origin": func(c *OIDCBrowserConfig) {
			c.BrowserOrigin = "http://launchpad.example.com"
			c.RedirectURI = "http://launchpad.example.com/auth/callback"
			c.LogoutRedirectURI = "http://launchpad.example.com/"
		},
		"https without secure": func(c *OIDCBrowserConfig) {
			c.BrowserOrigin = "https://launchpad.example.com"
			c.RedirectURI = "https://launchpad.example.com/auth/callback"
			c.LogoutRedirectURI = "https://launchpad.example.com/"
		},
		"ttl too long":       func(c *OIDCBrowserConfig) { c.SessionTTL = 48 * time.Hour },
		"ttl too short":      func(c *OIDCBrowserConfig) { c.SessionTTL = time.Second },
		"issuer differs":     func(c *OIDCBrowserConfig) { c.Issuer = "https://other.example" },
		"no users":           func(c *OIDCBrowserConfig) { c.Users = nil },
		"no bearer verifier": func(c *OIDCBrowserConfig) { c.Bearer = nil },
	}
	for name, mutate := range cases {
		cfg := good
		mutate(&cfg)
		if _, err := NewOIDCBrowserAuthenticator(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	secure := good
	secure.BrowserOrigin, secure.RedirectURI, secure.LogoutRedirectURI, secure.CookieSecure = "https://launchpad.example.com", "https://launchpad.example.com/auth/callback", "https://launchpad.example.com/", true
	if _, err := NewOIDCBrowserAuthenticator(secure); err != nil {
		t.Fatalf("valid https config rejected: %v", err)
	}
}
