package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
	workos "github.com/workos/workos-go/v10"
)

const (
	browserOrigin  = "http://127.0.0.1:8766"
	cookiePassword = "0123456789abcdef0123456789abcdef-cookie-secret"
)

type sessionFixture struct {
	*oidcFixture
	auth    *WorkOSAuthenticator
	repo    *fakeRepo
	handler http.Handler
}

// newSessionFixture wires the browser-session authenticator to a local fake of
// the WorkOS endpoints (key set and code exchange) and a recording repository.
func newSessionFixture(t *testing.T) *sessionFixture {
	t.Helper()
	o := newOIDCFixture(t, nil)
	o.res.known[o.idp.issuer()+"|"+testSubject] = userAdmin
	config := WorkOSAuthConfig{ClientID: testClientID, RedirectURI: browserOrigin + "/auth/callback", LogoutRedirectURI: browserOrigin + "/",
		Issuer: o.idp.issuer(), CookiePassword: cookiePassword, BrowserOrigin: browserOrigin}
	auth, err := NewWorkOSAuthenticator(config, o.auth)
	if err != nil {
		t.Fatal(err)
	}
	auth.client = workos.NewClient("", workos.WithClientID(testClientID), workos.WithBaseURL(o.idp.server.URL),
		workos.WithHTTPClient(&http.Client{Timeout: 5 * time.Second}), workos.WithMaxRetries(0))
	repo := newFakeRepo()
	api, err := NewHandler(testOrg, repo, auth)
	if err != nil {
		t.Fatal(err)
	}
	return &sessionFixture{oidcFixture: o, auth: auth, repo: repo, handler: auth.Wrap(api)}
}

func (f *sessionFixture) sealedSession(t *testing.T, accessToken string) string {
	t.Helper()
	sealed, err := workos.SealSession(&workos.SessionData{AccessToken: accessToken, RefreshToken: "refresh-1",
		User: &workos.User{ID: testSubject, Email: "admin@example.com", EmailVerified: true}}, cookiePassword)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func (f *sessionFixture) browser(method, path, body string, cookies []*http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	request := httptest.NewRequest(method, path, reader)
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	return recorder
}

func cookie(name, value string) *http.Cookie { return &http.Cookie{Name: name, Value: value} }

func setCookie(response *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range response.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestWorkOSConfigurationValidation(t *testing.T) {
	o := newOIDCFixture(t, nil)
	good := WorkOSAuthConfig{ClientID: testClientID, RedirectURI: browserOrigin + "/auth/callback", LogoutRedirectURI: browserOrigin + "/",
		Issuer: o.idp.issuer(), CookiePassword: cookiePassword, BrowserOrigin: browserOrigin}
	if _, err := NewWorkOSAuthenticator(good, o.auth); err != nil {
		t.Fatalf("valid configuration rejected: %v", err)
	}
	cases := map[string]func(*WorkOSAuthConfig){
		"no client":                func(c *WorkOSAuthConfig) { c.ClientID = "" },
		"client differs from OIDC": func(c *WorkOSAuthConfig) { c.ClientID = "other" },
		"short cookie password":    func(c *WorkOSAuthConfig) { c.CookiePassword = "short" },
		"31 byte cookie password":  func(c *WorkOSAuthConfig) { c.CookiePassword = strings.Repeat("a", 31) },
		"no issuer":                func(c *WorkOSAuthConfig) { c.Issuer = "" },
		"issuer differs from OIDC": func(c *WorkOSAuthConfig) { c.Issuer = "https://other.example" },
		"redirect on another host": func(c *WorkOSAuthConfig) { c.RedirectURI = "http://127.0.0.1:9999/auth/callback" },
		"redirect on another path": func(c *WorkOSAuthConfig) { c.RedirectURI = browserOrigin + "/other" },
		"logout on another origin": func(c *WorkOSAuthConfig) { c.LogoutRedirectURI = "https://evil.example/" },
		"origin with path":         func(c *WorkOSAuthConfig) { c.BrowserOrigin = browserOrigin + "/app" },
		"origin with credentials":  func(c *WorkOSAuthConfig) { c.BrowserOrigin = "http://u:p@127.0.0.1:8766" },
		"insecure non-loopback": func(c *WorkOSAuthConfig) {
			c.BrowserOrigin = "http://launchpad.example"
			c.RedirectURI = "http://launchpad.example/auth/callback"
			c.LogoutRedirectURI = "http://launchpad.example/"
		},
		"https without secure flag": func(c *WorkOSAuthConfig) {
			c.BrowserOrigin = "https://lp.example"
			c.RedirectURI = "https://lp.example/auth/callback"
			c.LogoutRedirectURI = "https://lp.example/"
		},
	}
	for name, mutate := range cases {
		config := good
		mutate(&config)
		if _, err := NewWorkOSAuthenticator(config, o.auth); err == nil {
			t.Errorf("%s: configuration accepted", name)
		}
	}
	if _, err := NewWorkOSAuthenticator(good, nil); err == nil {
		t.Error("missing token verifier accepted")
	}
	secure := good
	secure.BrowserOrigin, secure.RedirectURI, secure.LogoutRedirectURI, secure.CookieSecure = "https://lp.example", "https://lp.example/auth/callback", "https://lp.example/", true
	if _, err := NewWorkOSAuthenticator(secure, o.auth); err != nil {
		t.Errorf("secure https configuration rejected: %v", err)
	}
}

func TestSameOriginHelpers(t *testing.T) {
	for _, test := range []struct {
		origin, raw string
		want        bool
	}{
		{"http://127.0.0.1:8766", "http://127.0.0.1:8766", true},
		{"http://127.0.0.1:8766", "http://127.0.0.1:8766/", true},
		{"http://127.0.0.1:8766", "http://127.0.0.1:8766/x", false},
		{"http://127.0.0.1:8766", "http://127.0.0.1:8767", false},
		{"http://127.0.0.1:8766", "https://127.0.0.1:8766", false},
		{"http://127.0.0.1:8766", "http://127.0.0.1:8766?x=1", false},
		{"http://127.0.0.1:8766", "http://127.0.0.1:8766#x", false},
		{"http://127.0.0.1:8766", "http://u@127.0.0.1:8766", false},
		{"http://localhost.evil.example", "http://localhost.evil.example", false},
		{"https://lp.example", "https://lp.example", true},
		{"https://lp.example", "https://LP.example", false},
		{"", "", false},
	} {
		if got := sameOrigin(test.origin, test.raw); got != test.want {
			t.Errorf("sameOrigin(%q, %q) = %v", test.origin, test.raw, got)
		}
	}
	for _, raw := range []string{"https://api.workos.com/user_management/sessions/logout?session_id=x", "https://api.workos.com/x"} {
		if !validWorkOSLogoutURL(raw) {
			t.Errorf("%s rejected", raw)
		}
	}
	for _, raw := range []string{"http://api.workos.com/x", "https://api.workos.com.evil.example/x", "https://u@api.workos.com/x", "https://evil.example/", "javascript:alert(1)", "https://api.workos.com/x#f", ""} {
		if validWorkOSLogoutURL(raw) {
			t.Errorf("%s accepted as a logout URL", raw)
		}
	}
}

// Every state-changing request that carries the session cookie must also carry
// the matching CSRF token and a same-origin Origin header.
func TestCSRFProtection(t *testing.T) {
	f := newSessionFixture(t)
	session := cookie(workOSSessionCookie, "sealed-session")
	csrf := "csrf-token-value"
	csrfCookie := cookie(workOSCSRFCookie, csrf)
	ok := map[string]string{"Origin": browserOrigin, "X-CSRF-Token": csrf}
	with := func(origin, token string) map[string]string {
		headers := map[string]string{}
		if origin != "" {
			headers["Origin"] = origin
		}
		if token != "" {
			headers["X-CSRF-Token"] = token
		}
		return headers
	}
	type result struct {
		name    string
		method  string
		path    string
		cookies []*http.Cookie
		headers map[string]string
		blocked bool
	}
	cases := []result{
		{"cookie without CSRF cookie or token", "POST", "/v1/teams", []*http.Cookie{session}, with(browserOrigin, ""), true},
		{"cookie with token but no CSRF cookie", "POST", "/v1/teams", []*http.Cookie{session}, ok, true},
		{"cookie without token header", "POST", "/v1/teams", []*http.Cookie{session, csrfCookie}, with(browserOrigin, ""), true},
		{"wrong token", "POST", "/v1/teams", []*http.Cookie{session, csrfCookie}, with(browserOrigin, "other"), true},
		{"empty cookie and token", "POST", "/v1/teams", []*http.Cookie{session, cookie(workOSCSRFCookie, "")}, with(browserOrigin, ""), true},
		{"missing origin", "POST", "/v1/teams", []*http.Cookie{session, csrfCookie}, with("", csrf), true},
		{"foreign origin", "POST", "/v1/teams", []*http.Cookie{session, csrfCookie}, with("https://evil.example", csrf), true},
		{"null origin", "POST", "/v1/teams", []*http.Cookie{session, csrfCookie}, with("null", csrf), true},
		{"origin with other port", "POST", "/v1/teams", []*http.Cookie{session, csrfCookie}, with("http://127.0.0.1:8767", csrf), true},
		{"origin with other scheme", "POST", "/v1/teams", []*http.Cookie{session, csrfCookie}, with("https://127.0.0.1:8766", csrf), true},
		{"origin with trailing slash", "POST", "/v1/teams", []*http.Cookie{session, csrfCookie}, with(browserOrigin+"/", csrf), true},
		{"origin as a suffix attack", "POST", "/v1/teams", []*http.Cookie{session, csrfCookie}, with(browserOrigin+".evil.example", csrf), true},
		{"PUT", "PUT", "/v1/users/u-dev/status", []*http.Cookie{session}, with("https://evil.example", ""), true},
		{"PATCH", "PATCH", "/v1/teams", []*http.Cookie{session}, nil, true},
		{"DELETE", "DELETE", "/v1/invitations/inv-1", []*http.Cookie{session}, with("https://evil.example", ""), true},
		{"OPTIONS", "OPTIONS", "/v1/teams", []*http.Cookie{session}, nil, true},
		{"logout is protected", "POST", "/auth/logout", []*http.Cookie{session}, with("https://evil.example", ""), true},
		{"logout stays protected even with an Authorization header", "POST", "/auth/logout", []*http.Cookie{session}, map[string]string{"Authorization": "Bearer x", "Origin": "https://evil.example"}, true},
		{"valid cookie, token and origin", "POST", "/v1/teams", []*http.Cookie{session, csrfCookie}, ok, false},
		{"GET needs no token", "GET", "/v1/teams", []*http.Cookie{session}, nil, false},
		{"HEAD needs no token", "HEAD", "/v1/teams", []*http.Cookie{session}, nil, false},
		{"no session cookie means no ambient credential", "POST", "/v1/teams", nil, nil, false},
		{"bearer clients are not subject to CSRF", "POST", "/v1/teams", []*http.Cookie{session}, map[string]string{"Authorization": "Bearer x"}, false},
	}
	for _, test := range cases {
		response := f.browser(test.method, test.path, `{"slug":"x","name":"X"}`, test.cookies, test.headers)
		blocked := response.Code == http.StatusForbidden && strings.Contains(bodyString(response), "csrf_validation_failed")
		if blocked != test.blocked {
			t.Errorf("%s: blocked=%v (status %d %s), want %v", test.name, blocked, response.Code, bodyString(response), test.blocked)
		}
	}
	// Blocked requests never reach the API or storage.
	if got := f.repo.allCalls(); len(got) != 0 {
		t.Errorf("storage was reached by blocked or unauthenticated requests: %+v", got)
	}
}

func TestSessionCookieAuthenticationEndToEnd(t *testing.T) {
	f := newSessionFixture(t)
	good := f.sealedSession(t, f.token(func(c jwt.MapClaims, _ *jwt.Token) { c["sid"] = "session_1" }))
	csrf := "csrf-value"
	cookies := []*http.Cookie{cookie(workOSSessionCookie, good), cookie(workOSCSRFCookie, csrf)}
	headers := map[string]string{"Origin": browserOrigin, "X-CSRF-Token": csrf}

	response := f.browser("GET", "/v1/services", "", cookies, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("cookie-authenticated read: %d %s", response.Code, bodyString(response))
	}
	response = f.browser("POST", "/v1/teams", `{"slug":"x","name":"X"}`, cookies, headers)
	if response.Code != http.StatusCreated {
		t.Fatalf("cookie-authenticated write: %d %s", response.Code, bodyString(response))
	}
	if got := f.repo.mutations(); len(got) != 1 || got[0].Actor != userAdmin {
		t.Errorf("mutations = %+v", got)
	}
	// The browser never receives the access token or sealed secrets.
	if strings.Contains(response.Body.String(), "refresh-1") || strings.Contains(response.Body.String(), good) {
		t.Error("response exposes session material")
	}
}

func TestInvalidSessionCookiesAreRejectedAndCleared(t *testing.T) {
	f := newSessionFixture(t)
	otherPassword := "another-cookie-password-0123456789abcdef"
	foreignSeal, err := workos.SealSession(&workos.SessionData{AccessToken: f.token(nil), RefreshToken: "r"}, otherPassword)
	if err != nil {
		t.Fatal(err)
	}
	attacker := newJWK(t, "key-1")
	forged := f.sealedSession(t, f.tokenWith(attacker, jwt.SigningMethodRS256, nil))
	noToken := f.sealedSession(t, "")
	cases := map[string]string{
		"garbage":                  "not-a-sealed-session",
		"sealed with another key":  foreignSeal,
		"valid seal, forged token": forged,
		"valid seal, no token":     noToken,
		"alg none token":           f.sealedSession(t, f.tokenWith(f.key, jwt.SigningMethodNone, nil)),
		"truncated":                f.sealedSession(t, f.token(nil))[:40],
		"valid seal, wrong issuer": f.sealedSession(t, f.token(func(c jwt.MapClaims, _ *jwt.Token) { c["iss"] = "https://evil.example" })),
	}
	for name, value := range cases {
		response := f.browser("GET", "/v1/services", "", []*http.Cookie{cookie(workOSSessionCookie, value)}, nil)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d (%s)", name, response.Code, bodyString(response))
		}
		if cleared := setCookie(response, workOSSessionCookie); cleared == nil || cleared.MaxAge >= 0 {
			t.Errorf("%s: the rejected session cookie was not cleared: %+v", name, cleared)
		}
	}
	if got := f.repo.allCalls(); len(got) != 0 || f.repo.loadCount() != 0 {
		t.Errorf("rejected sessions reached storage: %+v", got)
	}
	// No cookie at all.
	if response := f.browser("GET", "/v1/services", "", nil, nil); response.Code != http.StatusUnauthorized {
		t.Errorf("no cookie: %d", response.Code)
	}
	// An Authorization header disables cookie fallback entirely.
	good := f.sealedSession(t, f.token(nil))
	response := f.browser("GET", "/v1/services", "", []*http.Cookie{cookie(workOSSessionCookie, good)}, map[string]string{"Authorization": "Bearer junk"})
	if response.Code != http.StatusUnauthorized {
		t.Errorf("bad bearer with a valid cookie: %d", response.Code)
	}
}

func TestSessionWithUnavailableSigningKeysIsKeptNotRejected(t *testing.T) {
	f := newSessionFixture(t)
	f.idp.mu.Lock()
	f.idp.jwksStatus = http.StatusServiceUnavailable
	f.idp.mu.Unlock()
	// The platform authenticator's own key set is cached, but the SDK's session
	// key set is fetched on first use and is unavailable.
	good := f.sealedSession(t, f.token(nil))
	response := f.browser("GET", "/v1/services", "", []*http.Cookie{cookie(workOSSessionCookie, good)}, nil)
	if response.Code == http.StatusOK {
		t.Fatalf("authenticated without being able to verify the session")
	}
	if response.Code != http.StatusInternalServerError {
		t.Errorf("status %d, want a sanitized 500 for a transient verification failure", response.Code)
	}
	if cleared := setCookie(response, workOSSessionCookie); cleared != nil && cleared.MaxAge < 0 {
		t.Error("a transient key-fetch failure destroyed the user's session cookie")
	}
}

func TestLoginRedirectAndFlowCookie(t *testing.T) {
	f := newSessionFixture(t)
	response := f.browser("GET", "/auth/login", "", nil, nil)
	if response.Code != http.StatusFound {
		t.Fatalf("status %d", response.Code)
	}
	location, err := url.Parse(response.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	query := location.Query()
	if query.Get("redirect_uri") != browserOrigin+"/auth/callback" || query.Get("state") == "" || query.Get("code_challenge") == "" ||
		query.Get("code_challenge_method") != "S256" || query.Get("client_id") != testClientID {
		t.Errorf("authorization URL = %s", location)
	}
	if query.Get("code_verifier") != "" {
		t.Error("the PKCE verifier was sent to the provider")
	}
	flow := setCookie(response, workOSFlowCookie)
	if flow == nil || !flow.HttpOnly || flow.SameSite != http.SameSiteLaxMode || flow.Path != "/auth/callback" || flow.MaxAge <= 0 || flow.MaxAge > 600 {
		t.Errorf("flow cookie = %+v", flow)
	}
	if strings.Contains(flow.Value, query.Get("state")) && !strings.Contains(flow.Value, ".") && len(flow.Value) < 40 {
		t.Errorf("flow cookie is not sealed: %q", flow.Value)
	}
	if strings.Contains(response.Header().Get("Set-Cookie"), "launchpad_session") {
		t.Error("login must not set a session")
	}
	// Open-redirect resistance: only the allow-listed return path is honored.
	for _, returnTo := range []string{"https://evil.example/", "//evil.example", "/admin", "/auth/session/../x", "javascript:alert(1)", ""} {
		login := f.browser("GET", "/auth/login?return_to="+url.QueryEscape(returnTo), "", nil, nil)
		sealed := setCookie(login, workOSFlowCookie)
		state, err := workos.Unseal[authFlowState](sealed.Value, cookiePassword)
		if err != nil || state.ReturnTo != "/console/" {
			t.Errorf("return_to %q -> %q (%v)", returnTo, state.ReturnTo, err)
		}
	}
	login := f.browser("GET", "/auth/login?return_to=/auth/session", "", nil, nil)
	if state, _ := workos.Unseal[authFlowState](setCookie(login, workOSFlowCookie).Value, cookiePassword); state.ReturnTo != "/auth/session" {
		t.Errorf("allow-listed return path = %q", state.ReturnTo)
	}
}

func sealedFlow(t *testing.T, state, verifier string, issuedAt time.Time) string {
	t.Helper()
	sealed, err := workos.Seal(authFlowState{State: state, CodeVerifier: verifier, ReturnTo: "/console/", IssuedAt: issuedAt.Unix()}, cookiePassword)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func TestCallbackRejectsInvalidFlows(t *testing.T) {
	f := newSessionFixture(t)
	exchanges := 0
	f.idp.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user_management/authenticate" {
			exchanges++
		}
		http.NotFound(w, r)
	})
	now := time.Now()
	cases := []struct {
		name    string
		path    string
		cookies []*http.Cookie
	}{
		{"provider reported an error", "/auth/callback?error=access_denied&state=s&code=c", []*http.Cookie{cookie(workOSFlowCookie, sealedFlow(t, "s", "v", now))}},
		{"no flow cookie", "/auth/callback?state=s&code=c", nil},
		{"garbage flow cookie", "/auth/callback?state=s&code=c", []*http.Cookie{cookie(workOSFlowCookie, "garbage")}},
		{"state mismatch", "/auth/callback?state=other&code=c", []*http.Cookie{cookie(workOSFlowCookie, sealedFlow(t, "s", "v", now))}},
		{"missing state", "/auth/callback?code=c", []*http.Cookie{cookie(workOSFlowCookie, sealedFlow(t, "s", "v", now))}},
		{"missing code", "/auth/callback?state=s", []*http.Cookie{cookie(workOSFlowCookie, sealedFlow(t, "s", "v", now))}},
		{"expired flow", "/auth/callback?state=s&code=c", []*http.Cookie{cookie(workOSFlowCookie, sealedFlow(t, "s", "v", now.Add(-11*time.Minute)))}},
		{"flow from the future", "/auth/callback?state=s&code=c", []*http.Cookie{cookie(workOSFlowCookie, sealedFlow(t, "s", "v", now.Add(time.Hour)))}},
		{"empty state", "/auth/callback?state=&code=c", []*http.Cookie{cookie(workOSFlowCookie, sealedFlow(t, "", "v", now))}},
		{"empty verifier", "/auth/callback?state=s&code=c", []*http.Cookie{cookie(workOSFlowCookie, sealedFlow(t, "s", "", now))}},
	}
	for _, test := range cases {
		response := f.browser("GET", test.path, "", test.cookies, nil)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d", test.name, response.Code)
		}
		if setCookie(response, workOSSessionCookie) != nil {
			t.Errorf("%s: a session cookie was issued", test.name)
		}
		if flow := setCookie(response, workOSFlowCookie); flow == nil || flow.MaxAge >= 0 {
			t.Errorf("%s: the single-use flow cookie was not cleared", test.name)
		}
	}
	if exchanges != 0 {
		t.Errorf("an invalid callback reached the code exchange %d times", exchanges)
	}
}

func TestCallbackIssuesHardenedSessionCookies(t *testing.T) {
	f := newSessionFixture(t)
	accessToken := f.token(nil)
	var exchanged map[string]any
	original := f.idp.server.Config.Handler
	f.idp.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user_management/authenticate" {
			original.ServeHTTP(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&exchanged)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": accessToken, "refresh_token": "refresh-1",
			"user": map[string]any{"id": testSubject, "email": "admin@example.com", "email_verified": true, "object": "user"}})
	})
	flow := sealedFlow(t, "state-1", "verifier-1", time.Now())
	response := f.browser("GET", "/auth/callback?state=state-1&code=code-1", "", []*http.Cookie{cookie(workOSFlowCookie, flow)}, nil)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != browserOrigin+"/console/" {
		t.Fatalf("callback: %d -> %q", response.Code, response.Header().Get("Location"))
	}
	if exchanged["code"] != "code-1" || exchanged["code_verifier"] != "verifier-1" {
		t.Errorf("exchange request = %v", exchanged)
	}
	session := setCookie(response, workOSSessionCookie)
	if session == nil || !session.HttpOnly || session.SameSite != http.SameSiteLaxMode || session.Path != "/" || session.MaxAge <= 0 {
		t.Errorf("session cookie = %+v", session)
	}
	if strings.Contains(session.Value, accessToken) || strings.Contains(session.Value, "refresh-1") {
		t.Error("the session cookie holds the tokens in clear text")
	}
	csrf := setCookie(response, workOSCSRFCookie)
	if csrf == nil || csrf.HttpOnly || csrf.SameSite != http.SameSiteStrictMode || len(csrf.Value) < 32 {
		t.Errorf("CSRF cookie = %+v (it must be script-readable, strict, and unguessable)", csrf)
	}
	if cleared := setCookie(response, workOSFlowCookie); cleared == nil || cleared.MaxAge >= 0 {
		t.Error("flow cookie not cleared after use")
	}
	// The issued session authenticates the user.
	if got := f.browser("GET", "/v1/services", "", []*http.Cookie{cookie(workOSSessionCookie, session.Value)}, nil); got.Code != http.StatusOK {
		t.Errorf("issued session rejected: %d %s", got.Code, bodyString(got))
	}
}

func TestSecureCookiesWhenConfigured(t *testing.T) {
	f := newSessionFixture(t)
	f.auth.config.CookieSecure = true
	login := f.browser("GET", "/auth/login", "", nil, nil)
	if flow := setCookie(login, workOSFlowCookie); flow == nil || !flow.Secure {
		t.Errorf("flow cookie = %+v", flow)
	}
	logout := f.browser("POST", "/auth/logout", "", nil, nil)
	for _, name := range []string{workOSSessionCookie, workOSCSRFCookie} {
		if c := setCookie(logout, name); c == nil || !c.Secure || c.MaxAge >= 0 {
			t.Errorf("%s = %+v", name, c)
		}
	}
}

func TestLogout(t *testing.T) {
	f := newSessionFixture(t)
	session := cookie(workOSSessionCookie, "anything")
	csrf := cookie(workOSCSRFCookie, "t")
	headers := map[string]string{"Origin": browserOrigin, "X-CSRF-Token": "t"}
	response := f.browser("POST", "/auth/logout", "", []*http.Cookie{session, csrf}, headers)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != browserOrigin+"/" {
		t.Errorf("logout: %d -> %q", response.Code, response.Header().Get("Location"))
	}
	for _, name := range []string{workOSSessionCookie, workOSCSRFCookie} {
		if c := setCookie(response, name); c == nil || c.MaxAge >= 0 || c.Value != "" {
			t.Errorf("%s not cleared: %+v", name, c)
		}
	}
	headers["Accept"] = "application/json"
	response = f.browser("POST", "/auth/logout", "", []*http.Cookie{session, csrf}, headers)
	if response.Code != http.StatusOK || !strings.Contains(bodyString(response), browserOrigin+"/") {
		t.Errorf("json logout: %d %s", response.Code, bodyString(response))
	}
	// GET cannot log a user out (no logout through links or image tags).
	if got := f.browser("GET", "/auth/logout", "", []*http.Cookie{session}, nil); got.Code == http.StatusSeeOther || setCookie(got, workOSSessionCookie) != nil {
		t.Errorf("GET logout: %d", got.Code)
	}
}

func TestConsoleAndSessionRoutesCarrySecurityHeaders(t *testing.T) {
	f := newSessionFixture(t)
	console := f.browser("GET", "/console/", "", nil, nil)
	if console.Code != http.StatusOK {
		t.Fatalf("console: %d", console.Code)
	}
	csp := console.Header().Get("Content-Security-Policy")
	for _, directive := range []string{"default-src 'self'", "frame-ancestors 'none'", "script-src 'self'", "base-uri 'self'", "form-action 'self'"} {
		if !strings.Contains(csp, directive) {
			t.Errorf("CSP %q lacks %q", csp, directive)
		}
	}
	if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
		t.Errorf("CSP allows unsafe sources: %s", csp)
	}
	for _, response := range []*httptest.ResponseRecorder{console, f.browser("GET", "/auth/session", "", nil, nil), f.browser("GET", "/auth/login", "", nil, nil)} {
		if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("headers = %v", response.Header())
		}
	}
	if got := f.browser("GET", "/auth/session", "", nil, nil); got.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated session probe: %d", got.Code)
	}
	if got := f.browser("GET", "/console", "", nil, nil); got.Code != http.StatusPermanentRedirect || got.Header().Get("Location") != "/console/" {
		t.Errorf("console redirect: %d %s", got.Code, got.Header().Get("Location"))
	}
	// Console paths cannot escape the embedded asset directory.
	for _, path := range []string{"/console/../workos_auth.go", "/console/%2e%2e/workos_auth.go", "/console/..%2fworkos_auth.go", "/console//etc/passwd"} {
		got := f.browser("GET", path, "", nil, nil)
		if strings.Contains(got.Body.String(), "package api") {
			t.Errorf("%s served source code", path)
		}
	}
}

// The session probe confirms only that the caller is authenticated; it returns
// the provider subject and nothing else.
func TestSessionProbeResponse(t *testing.T) {
	f := newSessionFixture(t)
	good := f.sealedSession(t, f.token(func(c jwt.MapClaims, _ *jwt.Token) { c["sid"] = "session_1" }))
	response := f.browser("GET", "/auth/session", "", []*http.Cookie{cookie(workOSSessionCookie, good)}, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("%d %s", response.Code, bodyString(response))
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 2 || body["authenticated"] != true || body["provider_subject"] != testSubject {
		t.Errorf("probe = %v", body)
	}
}

var _ = domain.UserID("")
