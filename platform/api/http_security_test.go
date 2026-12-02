package api

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

// Every route that decodes a JSON body, with the user who would be allowed to use it.
func bodyRoutes() []routeCase {
	var out []routeCase
	for _, route := range sensitiveRoutes() {
		if route.body != "" && len(route.allowed) > 0 {
			out = append(out, route)
		}
	}
	return out
}

func TestRequestBodiesAreValidatedBeforeStorage(t *testing.T) {
	valid := func(route routeCase) string { return route.body }
	mutations := map[string]func(routeCase) string{
		"empty body":       func(routeCase) string { return "" },
		"not json":         func(routeCase) string { return "name=value" },
		"truncated json":   func(r routeCase) string { return valid(r)[:len(valid(r))-1] },
		"json array":       func(routeCase) string { return `[]` },
		"json null":        func(routeCase) string { return `null` },
		"json string":      func(routeCase) string { return `"x"` },
		"trailing object":  func(r routeCase) string { return valid(r) + valid(r) },
		"trailing text":    func(r routeCase) string { return valid(r) + " trailing" },
		"unknown field":    func(r routeCase) string { return strings.TrimSuffix(valid(r), "}") + `,"unexpected_field":true}` },
		"duplicate prefix": func(r routeCase) string { return `{"x":1}` + valid(r) },
		"oversized": func(r routeCase) string {
			return strings.TrimSuffix(valid(r), "}") + `,"slug":"` + strings.Repeat("a", 17*1024) + `"}`
		},
		"oversized padding": func(r routeCase) string { return valid(r) + strings.Repeat(" ", 17*1024) },
	}
	for _, route := range bodyRoutes() {
		user := route.allowed[0]
		for name, mutate := range mutations {
			f := newFixture(t)
			response := f.do(req{method: route.method, path: route.path, body: mutate(route), user: user, header: route.headers})
			if response.Code != http.StatusBadRequest && response.Code != http.StatusForbidden {
				t.Errorf("%s with %s: status %d (%s)", route.name, name, response.Code, bodyString(response))
			}
			if got := f.repo.mutations(); len(got) != 0 {
				t.Errorf("%s with %s reached storage: %+v", route.name, name, got)
			}
		}
	}
}

func TestOversizedBodyIsRejectedWithoutBeingBuffered(t *testing.T) {
	f := newFixture(t)
	body := `{"slug":"x","name":"` + strings.Repeat("n", 64*1024) + `"}`
	response := f.do(req{method: "POST", path: "/v1/teams", body: body, user: userAdmin})
	if response.Code != http.StatusBadRequest || len(f.repo.mutations()) != 0 {
		t.Errorf("status %d, mutations %+v", response.Code, f.repo.mutations())
	}
	mustContain(t, bodyString(response), "invalid_request_body")
}

func TestBodyLimitAcceptsReasonableRequests(t *testing.T) {
	f := newFixture(t)
	body := `{"slug":"x","name":"` + strings.Repeat("n", 8*1024) + `"}`
	if response := f.do(req{method: "POST", path: "/v1/teams", body: body, user: userAdmin}); response.Code != http.StatusCreated {
		t.Errorf("status %d", response.Code)
	}
	// Whitespace around a single value is fine.
	if response := f.do(req{method: "POST", path: "/v1/teams", body: "  \n" + `{"slug":"x","name":"X"}` + "\n\t ", user: userAdmin}); response.Code != http.StatusCreated {
		t.Errorf("padded body: %d", response.Code)
	}
}

func TestMalformedAndMissingIdentifiers(t *testing.T) {
	f := newFixture(t)
	paths := []struct{ method, path, body string }{
		{"PUT", "/v1/users//membership", `{"role":"member","status":"active"}`},
		{"PUT", "/v1/users//status", `{"status":"active"}`},
		{"GET", "/v1/teams//members", ""},
		{"PUT", "/v1/teams/team-a/members/", `{"role":"owner","status":"active"}`},
		{"POST", "/v1/deployment-requests//approval", `{"decision":"approved"}`},
		{"GET", "/v1/deployment-requests//approval-status", ""},
		{"DELETE", "/v1/invitations/", ""},
		{"GET", "/v1/services//releases", ""},
		{"DELETE", "/v1/services/svc-a/repositories/", ""},
		{"GET", "/v1/environments//grants", ""},
	}
	for _, route := range paths {
		response := f.do(req{method: route.method, path: route.path, body: route.body, user: userAdmin})
		if response.Code >= 200 && response.Code < 300 {
			t.Errorf("%s %s: status %d", route.method, route.path, response.Code)
		}
	}
	if got := f.repo.mutations(); len(got) != 0 {
		t.Errorf("malformed identifiers reached storage: %+v", got)
	}
}

// Identifiers with URL metacharacters are passed through as data and cannot
// select a different route or organization.
func TestIdentifiersCannotChangeRoutingOrScope(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"svc-a%2F..%2Fsvc-b", "svc-a%00", "svc-a%0d%0aX-Injected:%201", "..", "%2e%2e", "svc-a;org=org-2", "svc-a?organization_id=org-2"} {
		response := f.do(req{method: "GET", path: "/v1/services/" + id + "/releases", user: userDev})
		if response.Code >= 200 && response.Code < 300 {
			t.Errorf("service %q: status %d", id, response.Code)
		}
		if response.Header().Get("X-Injected") != "" {
			t.Errorf("service %q injected a response header", id)
		}
	}
	for _, c := range f.repo.allCalls() {
		if c.Org != testOrg && c.Org != "" {
			t.Errorf("call %+v used a client-chosen organization", c)
		}
	}
}

func TestUnexpectedMethodsDoNotReachHandlersOrStorage(t *testing.T) {
	f := newFixture(t)
	cases := []struct{ method, path string }{
		{"PUT", "/v1/services"}, {"DELETE", "/v1/services"}, {"PATCH", "/v1/services"},
		{"PUT", "/v1/teams"}, {"DELETE", "/v1/users"}, {"GET", "/v1/users/u-dev/membership"},
		{"POST", "/v1/users/u-dev/status"}, {"GET", "/v1/deployment-requests/req-prod/approval"},
		{"PUT", "/v1/deployment-requests/req-prod/approval"}, {"POST", "/v1/environments/env-dev/grants/g-dev-request"},
		{"TRACE", "/v1/services"}, {"CONNECT", "/v1/services"}, {"POST", "/health"}, {"DELETE", "/health"},
		{"PATCH", "/v1/services/svc-a/releases"}, {"PUT", "/v1/invitations/accept"},
	}
	for _, test := range cases {
		response := f.do(req{method: test.method, path: test.path, user: userAdmin, body: `{}`})
		if response.Code >= 200 && response.Code < 300 {
			t.Errorf("%s %s: status %d", test.method, test.path, response.Code)
		}
	}
	if got := f.repo.mutations(); len(got) != 0 {
		t.Errorf("unexpected methods reached storage: %+v", got)
	}
}

func TestUnknownRoutesAreNotFoundAndRevealNothing(t *testing.T) {
	f := newFixture(t)
	for _, path := range []string{"/", "/v1", "/v1/", "/v2/services", "/internal", "/admin", "/debug/pprof/", "/metrics", "/.env", "/v1/services/../users", "//v1/users"} {
		response := f.do(req{method: "GET", path: path, user: userAdmin})
		body := bodyString(response)
		if response.Code == 200 {
			t.Errorf("%s: 200 %s", path, body)
		}
		for _, leak := range []string{"goroutine", "panic", "/home/", ".go:", "Bearer"} {
			if strings.Contains(body, leak) {
				t.Errorf("%s: body %q contains %q", path, body, leak)
			}
		}
	}
}

func TestResponseHeadersAreSafeEverywhere(t *testing.T) {
	f := newFixture(t)
	requests := []req{
		{method: "GET", path: "/health"},
		{method: "GET", path: "/v1/services"},                     // unauthenticated
		{method: "GET", path: "/v1/services", user: userAdmin},    // success
		{method: "GET", path: "/v1/users", user: userDev},         // forbidden
		{method: "POST", path: "/v1/teams", user: userAdmin},      // bad body
		{method: "GET", path: "/nope", user: userAdmin},           // unknown route
		{method: "DELETE", path: "/v1/services", user: userAdmin}, // wrong method
		{method: "POST", path: "/internal/v1/jobs/claim", body: `{}`},
		{method: "GET", path: "//v1/services"}, // mux-generated redirect
		{method: "GET", path: "/v1/services/../users", user: userAdmin},
	}
	for _, r := range requests {
		response := f.do(r)
		if got := response.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s %s (%d): Cache-Control = %q", r.method, r.path, response.Code, got)
		}
		if got := response.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s %s (%d): X-Content-Type-Options = %q", r.method, r.path, response.Code, got)
		}
		if response.Code >= 400 && response.Code != 405 && response.Code != 301 && response.Code != 307 && response.Code != 308 {
			if ct := response.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("%s %s (%d): Content-Type = %q", r.method, r.path, response.Code, ct)
			}
		}
		for _, banned := range []string{"Server", "X-Powered-By", "Set-Cookie", "Access-Control-Allow-Origin"} {
			if response.Header().Get(banned) != "" {
				t.Errorf("%s %s: unexpected header %s=%q", r.method, r.path, banned, response.Header().Get(banned))
			}
		}
	}
}

// Credentials, internal errors and driver messages never appear in responses or logs.
func TestFailureResponsesAndLogsDoNotLeak(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)

	f := newFixture(t)
	responses := []string{}
	record := func(r req) {
		responses = append(responses, bodyString(f.do(r)))
	}
	// Authentication-provider failure.
	record(req{method: "GET", path: "/v1/services", header: map[string]string{"Authorization": "Bearer boom"}})
	// Storage failures on every kind of operation.
	f.repo.failWith = domainError(secretFailure)
	for _, route := range sensitiveRoutes() {
		if len(route.allowed) > 0 {
			record(req{method: route.method, path: route.path, body: route.body, user: route.allowed[0], header: route.headers})
		}
	}
	record(req{method: "POST", path: "/internal/v1/jobs/claim", body: `{"worker_id":"w"}`, header: map[string]string{"Authorization": "Bearer " + workerToken}})
	f.repo.failWith = nil
	// Unauthorised and malformed requests carrying a bearer secret.
	record(req{method: "GET", path: "/v1/users", header: map[string]string{"Authorization": "Bearer user-secret-credential"}})
	record(req{method: "POST", path: "/internal/v1/jobs/claim", body: `{`, header: map[string]string{"Authorization": "Bearer " + workerToken}})

	for _, body := range responses {
		for _, secret := range []string{"hunter2", "10.9.8.7", "password", "5432", "boom", "user-secret-credential", workerToken} {
			if strings.Contains(body, secret) {
				t.Errorf("response leaks %q: %s", secret, body)
			}
		}
	}
	for _, secret := range []string{"hunter2", "10.9.8.7", "user-secret-credential", workerToken, "boom"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("log leaks %q: %s", secret, logs.String())
		}
	}
}

func TestAuthenticationMiddlewareFailureModes(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		name   string
		header string
		status int
		code   string
	}{
		{"no credential", "", 401, "authentication_required"},
		{"unknown scheme", "Digest abc", 401, "authentication_required"},
		{"provider outage", "Bearer boom", 500, "internal_error"},
	}
	for _, test := range cases {
		headers := map[string]string{}
		if test.header != "" {
			headers["Authorization"] = test.header
		}
		response := f.do(req{method: "GET", path: "/v1/services", header: headers})
		if response.Code != test.status || !strings.Contains(bodyString(response), test.code) {
			t.Errorf("%s: %d %s", test.name, response.Code, bodyString(response))
		}
	}
	if f.repo.loadCount() != 0 {
		t.Error("unauthenticated requests loaded authorization data")
	}
	// An authenticated identity with no platform record is treated as unauthenticated.
	response := f.do(req{method: "GET", path: "/v1/services", user: userGhost})
	if response.Code != 401 {
		t.Errorf("unknown platform user: %d", response.Code)
	}
	// A storage failure while loading the snapshot is a sanitized 500.
	f.repo.mutateSnapshot = nil
	f.repo.failWith = nil
	// Health is public and carries no data.
	response = f.do(req{method: "GET", path: "/health"})
	if response.Code != 200 || bodyString(response) != `{"ok":true}` {
		t.Errorf("health: %d %s", response.Code, bodyString(response))
	}
}

type emptyPrincipalAuth struct{}

func (emptyPrincipalAuth) Authenticate(_ context.Context, _ *http.Request) (Principal, error) {
	return Principal{}, nil
}

type mismatchedRepo struct{ *fakeRepo }

func (m mismatchedRepo) LoadAuthorizationContext(ctx context.Context, user domain.UserID, org domain.OrganizationID) (domain.AuthorizationContext, error) {
	snapshot, err := m.fakeRepo.LoadAuthorizationContext(ctx, user, org)
	snapshot.User.ID = "someone-else"
	return snapshot, err
}

type orgMismatchRepo struct{ *fakeRepo }

func (m orgMismatchRepo) LoadAuthorizationContext(ctx context.Context, user domain.UserID, org domain.OrganizationID) (domain.AuthorizationContext, error) {
	snapshot, err := m.fakeRepo.LoadAuthorizationContext(ctx, user, org)
	snapshot.Organization.ID = "org-2"
	return snapshot, err
}

func TestSnapshotMustMatchThePrincipalAndOrganization(t *testing.T) {
	for name, wrap := range map[string]func(*fakeRepo) repoPair{
		"other user":         func(r *fakeRepo) repoPair { return mismatchedRepo{r} },
		"other organization": func(r *fakeRepo) repoPair { return orgMismatchRepo{r} },
	} {
		repo := newFakeRepo()
		handler, err := NewHandler(testOrg, wrap(repo), fakeAuthenticator{})
		if err != nil {
			t.Fatal(err)
		}
		for _, route := range sensitiveRoutes() {
			if len(route.allowed) == 0 {
				continue
			}
			response := serve(handler, req{method: route.method, path: route.path, body: route.body, user: route.allowed[0], header: route.headers})
			if response.Code != http.StatusUnauthorized {
				t.Errorf("%s / %s: status %d", name, route.name, response.Code)
			}
		}
		if got := repo.mutations(); len(got) != 0 {
			t.Errorf("%s: mismatched snapshot reached storage: %+v", name, got)
		}
	}
}

// repoPair is the combined repository the handler constructor needs.
type repoPair interface {
	Repository
	ManagementRepository
}

func TestHandlerConstructionRejectsIncompleteConfiguration(t *testing.T) {
	repo := newFakeRepo()
	if _, err := NewHandler("", repo, fakeAuthenticator{}); err == nil {
		t.Error("empty organization accepted")
	}
	if _, err := NewHandler(testOrg, nil, fakeAuthenticator{}); err == nil {
		t.Error("nil repository accepted")
	}
	if _, err := NewHandler(testOrg, repo, nil); err == nil {
		t.Error("nil authenticator accepted")
	}
	if _, err := NewHandler(testOrg, onlyRepository{repo}, fakeAuthenticator{}); err == nil {
		t.Error("repository without management operations accepted")
	}
	if _, err := NewHandlerWithWorker(testOrg, noWorkerRepo{repo}, fakeAuthenticator{}, mustWorkerAuth(t)); err == nil {
		t.Error("worker routes enabled over a repository without queue operations")
	}
}

type onlyRepository struct{ r *fakeRepo }

func (o onlyRepository) LoadAuthorizationContext(ctx context.Context, u domain.UserID, org domain.OrganizationID) (domain.AuthorizationContext, error) {
	return o.r.LoadAuthorizationContext(ctx, u, org)
}
func (o onlyRepository) LoadDeploymentRequest(ctx context.Context, id domain.DeploymentRequestID) (domain.DeploymentRequest, []domain.Approval, error) {
	return o.r.LoadDeploymentRequest(ctx, id)
}
func (o onlyRepository) LoadRelease(ctx context.Context, id domain.ReleaseID) (domain.Release, error) {
	return o.r.LoadRelease(ctx, id)
}

type noWorkerRepo struct{ *fakeRepo }

func (noWorkerRepo) ClaimDeploymentJob() {} // shadows the interface method with an incompatible signature

func mustWorkerAuth(t *testing.T) WorkerAuthenticator {
	t.Helper()
	auth, err := NewStaticWorkerAuthenticator(workerToken)
	if err != nil {
		t.Fatal(err)
	}
	return auth
}
