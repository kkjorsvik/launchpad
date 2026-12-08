package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/providers"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

type routingRepo struct {
	*fakeRepo
	links    []domain.ServiceRepository
	evidence *domain.SourceVerificationState
}

func newRoutingRepo() *routingRepo {
	r := &routingRepo{fakeRepo: newFakeRepo()}
	for _, id := range []string{"one", "two"} {
		r.links = append(r.links, domain.ServiceRepository{ID: domain.ServiceRepositoryID("link-" + id), ServiceID: "svc-a", ProviderConnectionID: domain.ProviderConnectionID("pc-" + id), RoutingRevision: 2, SourcePath: ".", Repository: domain.Repository{ID: domain.RepositoryID("repo-" + id), OrganizationID: testOrg, CanonicalURL: "https://github.com/acme/" + id}})
	}
	return r
}
func (r *routingRepo) ListServiceRepositories(_ context.Context, org domain.OrganizationID, service domain.ServiceID) ([]domain.ServiceRepository, error) {
	return r.links, r.record("ListServiceRepositories", "", org, service)
}
func (r *routingRepo) RecordServiceRepositoryVerification(_ context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, link domain.ServiceRepositoryID, v sourcecontrol.RepositoryVerification) (domain.ServiceRepository, error) {
	r.evidence = v.VerificationState
	return r.links[0], r.record("RecordServiceRepositoryVerification", actor, org, service, link)
}
func (r *routingRepo) SetServiceRepositoryConnection(_ context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, link domain.ServiceRepositoryID, id domain.ProviderConnectionID) error {
	return r.record("SetServiceRepositoryConnection", actor, org, service, link, id)
}

type testRouter struct {
	org     domain.OrganizationID
	clients map[domain.ProviderConnectionID]*fakeVerifier
	calls   []domain.ProviderConnectionID
	err     error
}

func (r *testRouter) SourceVerifier(_ context.Context, org domain.OrganizationID, link domain.ServiceRepository) (sourcecontrol.Verifier, domain.SourceVerificationState, error) {
	r.org = org
	r.calls = append(r.calls, link.ProviderConnectionID)
	state := domain.SourceVerificationState{ConnectionID: link.ProviderConnectionID, RoutingRevision: link.RoutingRevision, ConnectionRevision: 3}
	if r.err != nil {
		return nil, state, r.err
	}
	v, ok := r.clients[link.ProviderConnectionID]
	if !ok {
		return nil, state, sourcecontrol.ErrNotConfigured
	}
	return v, state, nil
}
func TestProviderRoutingVerificationAndRelease(t *testing.T) {
	repo := newRoutingRepo()
	one, two := &fakeVerifier{}, &fakeVerifier{}
	router := &testRouter{clients: map[domain.ProviderConnectionID]*fakeVerifier{"pc-one": one, "pc-two": two}}
	h, err := NewHandlerWithProviderRouting(testOrg, repo, fakeAuthenticator{}, nil, router)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"one", "two"} {
		response := serve(h, req{method: "POST", path: "/v1/services/svc-a/repositories/link-" + id + "/verify", user: userDev})
		if response.Code != 200 {
			t.Fatalf("verify %s: %d %s", id, response.Code, response.Body)
		}
		if repo.evidence == nil || repo.evidence.ConnectionID != domain.ProviderConnectionID("pc-"+id) || repo.evidence.ConnectionRevision != 3 {
			t.Fatal("missing trusted evidence")
		}
	}
	if one.repoCalls != 1 || two.repoCalls != 1 || router.org != testOrg {
		t.Fatal("incorrect route")
	}
	body := `{"sources":[{"service_repository_id":"link-one","commit":"` + strings.Repeat("a", 40) + `"},{"service_repository_id":"link-two","commit":"` + strings.Repeat("b", 40) + `"}],"image_digest":"sha256:` + strings.Repeat("c", 64) + `"}`
	response := serve(h, req{method: "POST", path: "/v1/services/svc-a/releases", body: body, user: userDev})
	if response.Code != 201 || one.commitCalls != 1 || two.commitCalls != 1 {
		t.Fatalf("release routing=%d %s", response.Code, response.Body)
	}
	calls := repo.allCalls()
	last := calls[len(calls)-1]
	registrations := last.Args[2].([]domain.ReleaseSourceRegistration)
	for i, id := range []domain.ProviderConnectionID{"pc-one", "pc-two"} {
		if registrations[i].VerificationState == nil || registrations[i].VerificationState.ConnectionID != id {
			t.Fatal("release lost routing evidence")
		}
	}
	// Neither malformed request claims nor provider failures may cause fallback or persistence.
	before := len(repo.mutations())
	router.err = errors.New("raw-secret-canary")
	response = serve(h, req{method: "POST", path: "/v1/services/svc-a/repositories/link-one/verify", user: userDev})
	if response.Code != 502 || strings.Contains(response.Body.String(), "raw-secret-canary") || len(repo.mutations()) != before {
		t.Fatalf("unsafe failed verification: %d %s", response.Code, response.Body)
	}
	response = serve(h, req{method: "POST", path: "/v1/services/svc-a/releases", body: body, user: userDev})
	if response.Code != 502 || len(repo.mutations()) != before {
		t.Fatal("failed commit verification persisted")
	}
	response = serve(h, req{method: "POST", path: "/v1/services/svc-a/releases", body: strings.Replace(body, `"commit":`, `"verification_state":{},"commit":`, 1), user: userDev})
	if response.Code != 400 {
		t.Fatal("untrusted evidence accepted")
	}
}

func TestRepositoryConnectionAssignmentAdminBoundary(t *testing.T) {
	for _, user := range append(append([]domain.UserID{}, allUsers...), userSuspend, userGhost, "") {
		repo := newRoutingRepo()
		h, err := NewHandler(testOrg, repo, fakeAuthenticator{})
		if err != nil {
			t.Fatal(err)
		}
		response := serve(h, req{method: "PUT", path: "/v1/services/svc-a/repositories/link-one/provider-connection", body: `{"provider_connection_id":"pc-one"}`, user: user})
		if user == userAdmin {
			if response.Code != 204 {
				t.Fatalf("admin=%d", response.Code)
			}
			calls := repo.allCalls()
			if len(calls) != 1 || calls[0].Org != testOrg || calls[0].Actor != userAdmin {
				t.Fatal("incorrect assignment scope")
			}
		} else if (response.Code != 401 && response.Code != 403) || len(repo.allCalls()) != 0 {
			t.Fatalf("unauthorized assignment %s=%d", user, response.Code)
		}
	}
	for _, body := range []string{`{}`, `{"provider_connection_id":null}`, `{"provider_connection_id":"pc-one","configuration":{"secret":"canary"}}`} {
		repo := newRoutingRepo()
		h, _ := NewHandler(testOrg, repo, fakeAuthenticator{})
		if response := serve(h, req{method: "PUT", path: "/v1/services/svc-a/repositories/link-one/provider-connection", body: body, user: userAdmin}); response.Code != 400 || len(repo.allCalls()) != 0 {
			t.Fatal("invalid assignment accepted")
		}
	}
	repo := newRoutingRepo()
	h, _ := NewHandler(testOrg, repo, fakeAuthenticator{})
	if response := serve(h, req{method: "PUT", path: "/v1/services/svc-a/repositories/link-one/provider-connection", body: `{"provider_connection_id":""}`, user: userAdmin}); response.Code != 204 {
		t.Fatal("explicit legacy reset rejected")
	}
	// Even handlers created by old constructors must fail closed for selected links.
	legacy := &fakeVerifier{}
	h, _ = NewHandlerWithSourceControl(testOrg, repo, fakeAuthenticator{}, legacy)
	response := serve(h, req{method: "POST", path: "/v1/services/svc-a/repositories/link-one/verify", user: userDev})
	if response.Code != 503 || legacy.repoCalls != 0 {
		t.Fatal("explicit route fell back in legacy handler")
	}
}

type apiConnectionLoader struct{ connection domain.ProviderConnection }

func (l apiConnectionLoader) LoadProviderConnection(context.Context, domain.OrganizationID, domain.ProviderConnectionID) (domain.ProviderConnection, error) {
	return l.connection, nil
}
func TestRuntimeFailuresAtHTTPBoundary(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*domain.ProviderConnection)
	}{
		{"disabled", func(c *domain.ProviderConnection) { c.Enabled = false }},
		{"foreign", func(c *domain.ProviderConnection) { c.OrganizationID = "other" }},
		{"unauthorized reference", func(c *domain.ProviderConnection) {}},
		{"malformed", func(c *domain.ProviderConnection) { c.Configuration["token"] = "raw-secret-canary" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRoutingRepo()
			c := domain.ProviderConnection{ID: "pc-one", OrganizationID: testOrg, Revision: 1, ProviderConnectionSettings: domain.ProviderConnectionSettings{Name: "GitHub", ProviderType: "github", Enabled: true, Configuration: map[string]string{"app_id": "1", "endpoint": "https://api.github.com"}, CredentialReferences: map[string]domain.CredentialReference{"private_key": "env:PRIVATE_KEY"}}}
			tc.change(&c)
			deny, _ := providers.NewEnvCredentials("")
			legacy := &fakeVerifier{}
			runtime := providers.NewRuntime(apiConnectionLoader{c}, deny, legacy)
			h, _ := NewHandlerWithProviderRouting(testOrg, repo, fakeAuthenticator{}, nil, runtime)
			response := serve(h, req{method: "POST", path: "/v1/services/svc-a/repositories/link-one/verify", user: userDev})
			if response.Code != 503 || legacy.repoCalls != 0 || len(repo.mutations()) != 0 || strings.Contains(response.Body.String(), "raw-secret-canary") {
				t.Fatalf("unsafe failure: %d %s", response.Code, response.Body)
			}
		})
	}
}

func TestSelfHostedRepositoryLocator(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"https://SCM.example.test:8443/git/Team/Repo.git", "https://scm.example.test:8443/git/Team/Repo"},
		{"https://github.com:8443/Team/Repo", ""},
		{"https://scm.example.test:65536/Team/Repo", ""},
		{"https://scm.example.test:08443/Team/Repo", ""},
		{"https://github.com/Team/Repo.git", "https://github.com/team/repo"},
	} {
		got, ok := canonicalRepositoryURL(tc.raw)
		if ok != (tc.want != "") || (ok && got != tc.want) {
			t.Errorf("locator %s: %q %v", tc.raw, got, ok)
		}
	}
}
