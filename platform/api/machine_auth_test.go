package api

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/machineidentity"
)

type testMachineAuthenticator struct {
	principal domain.MachinePrincipal
	err       error
	calls     int
	org       domain.OrganizationID
}

func (a *testMachineAuthenticator) AuthenticateMachineCredentialForOrganization(_ context.Context, org domain.OrganizationID, _ string) (domain.MachinePrincipal, error) {
	a.calls++
	a.org = org
	return a.principal, a.err
}
func generatedMachineToken(t *testing.T) (domain.MachineCredentialID, string) {
	t.Helper()
	id := domain.MachineCredentialID("mcred_00000000-0000-4000-8000-000000000000")
	token, _, err := machineidentity.Generate(id)
	if err != nil {
		t.Fatal(err)
	}
	return id, token
}
func TestMachineAuthenticationBoundary(t *testing.T) {
	id, token := generatedMachineToken(t)
	p := domain.MachinePrincipal{OrganizationID: testOrg, MachineIdentityID: "machine-1", CredentialID: id, AuthenticationMethod: domain.MachineAuthenticationCredential, Source: domain.MachineSource{System: "ci", Instance: "test"}}
	auth := &testMachineAuthenticator{principal: p}
	called := 0
	handler := RequireMachineAuthentication(testOrg, auth, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		got, ok := MachinePrincipalFromContext(r.Context())
		if !ok || got != p {
			t.Fatal("missing machine principal")
		}
		if _, ok := principalFromContext(r.Context()); ok {
			t.Fatal("machine became human principal")
		}
		w.WriteHeader(204)
	}))
	for _, header := range []string{"", "Bearer user:u-admin", "Bearer " + workerToken, "Basic " + token, "Bearer " + token + "x", "Bearer " + strings.Repeat("x", 300)} {
		response := serve(handler, req{method: "GET", path: "/", header: map[string]string{"Authorization": header, "Cookie": "launchpad_session=canary"}})
		if response.Code != 401 || auth.calls != 0 || called != 0 || strings.Contains(response.Body.String(), token) {
			t.Fatalf("invalid credential response=%d", response.Code)
		}
	}
	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Add("Authorization", "Bearer "+token)
	request.Header.Add("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 401 || auth.calls != 0 {
		t.Fatal("duplicate auth header accepted")
	}
	response = serve(handler, req{method: "GET", path: "/", header: map[string]string{"Authorization": "bearer " + token}})
	if response.Code != 204 || called != 1 || auth.calls != 1 || auth.org != testOrg || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("valid principal rejected")
	}
	// All verifier failures and malformed/foreign resolved principals have the
	// same response and never echo diagnostic or credential material.
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)
	for _, change := range []func(*testMachineAuthenticator){
		func(a *testMachineAuthenticator) { a.err = errors.New(token) },
		func(a *testMachineAuthenticator) { a.principal.OrganizationID = "other" },
		func(a *testMachineAuthenticator) { a.principal.CredentialID = "other" },
		func(a *testMachineAuthenticator) { a.principal.AuthenticationMethod = "oidc" },
		func(a *testMachineAuthenticator) { a.principal.Source.Instance = "https://example.com" },
	} {
		auth.principal = p
		auth.err = nil
		change(auth)
		r := serve(handler, req{method: "GET", path: "/", header: map[string]string{"Authorization": "Bearer " + token}})
		if r.Code != 401 || strings.Contains(r.Body.String(), token) {
			t.Fatal("unsafe auth failure")
		}
	}
	if strings.Contains(logs.String(), token) {
		t.Fatal("credential logged")
	}
}

// A deliberately permissive human/worker authenticator proves reserved
// machine tokens are rejected before reaching either verifier.
type countingHumanAuth struct{ calls int }

func (a *countingHumanAuth) Authenticate(context.Context, *http.Request) (Principal, error) {
	a.calls++
	return Principal{UserID: userAdmin}, nil
}
func (a *countingHumanAuth) AuthenticateExternal(context.Context, *http.Request) (domain.VerifiedExternalIdentity, error) {
	a.calls++
	return domain.VerifiedExternalIdentity{Issuer: "issuer", Subject: "user", Email: "admin@example.com"}, nil
}

type countingWorkerAuth struct{ calls int }

func (a *countingWorkerAuth) AuthenticateWorker(context.Context, *http.Request) error {
	a.calls++
	return nil
}

func TestMachineBearerRejectedByOtherBoundaries(t *testing.T) {
	_, token := generatedMachineToken(t)
	human := &countingHumanAuth{}
	worker := &countingWorkerAuth{}
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("machine authorized at other boundary") })
	for _, handler := range []http.Handler{RequireAuthentication(human, next), RequireExternalAuthentication(human, next), RequireWorkerAuthentication(worker, next)} {
		request := httptest.NewRequest("GET", "/", nil)
		request.Header.Add("Authorization", "Bearer user:admin")
		request.Header.Add("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != 401 {
			t.Fatalf("boundary status=%d", response.Code)
		}
	}
	if human.calls != 0 || worker.calls != 0 {
		t.Fatal("machine credential passed to other verifier")
	}
}

func TestMachineRoutesWithWorkOSSession(t *testing.T) {
	f := newSessionFixture(t)
	repo := newMachineAPIRepo(t)
	h, err := NewHandler(testOrg, repo, f.auth)
	if err != nil {
		t.Fatal(err)
	}
	f.handler = f.auth.Wrap(h)
	sealed := f.sealedSession(t, f.token(nil))
	cookies := []*http.Cookie{cookie(workOSSessionCookie, sealed), cookie(workOSCSRFCookie, "csrf-test")}
	if r := f.browser("GET", "/v1/machine-identities", "", cookies, nil); r.Code != 200 {
		t.Fatalf("WorkOS admin read=%d", r.Code)
	}
	if r := f.browser("POST", "/v1/machine-identities", `{}`, cookies, map[string]string{"Origin": browserOrigin}); r.Code != 403 {
		t.Fatalf("WorkOS CSRF=%d", r.Code)
	}
	if r := f.browser("GET", "/v1/machine/self", "", cookies, nil); r.Code != 401 {
		t.Fatal("session accepted as machine")
	}
	bearer := map[string]string{"Authorization": "Bearer " + repo.secret}
	if r := f.browser("GET", "/v1/machine/self", "", cookies, bearer); r.Code != 200 || strings.Contains(r.Body.String(), repo.secret) {
		t.Fatal("machine bearer did not use separate route")
	}
	if r := f.browser("GET", "/v1/machine-identities", "", cookies, bearer); r.Code != 401 {
		t.Fatal("machine bearer fell back to WorkOS session")
	}
	if r := f.browser("GET", "/auth/session", "", cookies, bearer); r.Code != 401 {
		t.Fatal("machine token accepted for human session probe")
	}
}

func TestMachineRoutesWithGenericOIDCSession(t *testing.T) {
	f := newBrowserFixture(t, nil)
	f.login()
	repo := newMachineAPIRepo(t)
	h, err := NewHandler(testOrg, repo, f.auth)
	if err != nil {
		t.Fatal(err)
	}
	wrapped := f.auth.Wrap(h)
	origin, err := url.Parse(f.origin)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, authorization string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, f.origin+path, strings.NewReader(body))
		for _, c := range f.jar.Cookies(origin) {
			r.AddCookie(c)
		}
		if authorization != "" {
			r.Header.Set("Authorization", authorization)
		}
		r.Header.Set("Origin", f.origin)
		w := httptest.NewRecorder()
		wrapped.ServeHTTP(w, r)
		return w
	}
	if r := request("GET", "/v1/machine-identities", "", ""); r.Code != 200 {
		t.Fatalf("OIDC session read=%d", r.Code)
	}
	if r := request("POST", "/v1/machine-identities", `{}`, ""); r.Code != 403 {
		t.Fatalf("OIDC CSRF=%d", r.Code)
	}
	if r := request("GET", "/v1/machine/self", "", ""); r.Code != 401 {
		t.Fatal("OIDC session accepted as machine")
	}
	if r := request("GET", "/v1/machine/self", "", "Bearer "+repo.secret); r.Code != 200 || strings.Contains(r.Body.String(), repo.secret) {
		t.Fatal("machine bearer not isolated")
	}
	if r := request("GET", "/v1/machine-identities", "", "Bearer "+repo.secret); r.Code != 401 {
		t.Fatal("machine bearer fell back to OIDC session")
	}
	if r := request("GET", "/v1/machine-identities", "", "Bearer "+f.op.AccessToken(f.op.Subject, apiAudience)); r.Code != 200 {
		t.Fatalf("OIDC human bearer=%d", r.Code)
	}
	if strings.Contains(f.logs.String(), repo.secret) {
		t.Fatal("machine secret logged")
	}
}
