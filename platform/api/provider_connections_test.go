package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

const validConnectionBody = `{"name":"Corporate GitHub","provider_type":"github","enabled":true,"configuration":{"app_id":"123","endpoint":"https://api.github.com"},"credential_references":{"private_key":"env:GITHUB_KEY"}}`

// Use the established trusted-world and HTTP harness, with an optional provider
// repository adapter. Existing fake repositories remain unchanged.
type connectionRepo struct {
	*fakeRepo
	connection domain.ProviderConnection
}

func newConnectionFixture(t *testing.T) (*connectionRepo, http.Handler) {
	t.Helper()
	var input providerConnectionInput
	if err := json.Unmarshal([]byte(validConnectionBody), &input); err != nil {
		t.Fatal(err)
	}
	repo := &connectionRepo{fakeRepo: newFakeRepo(), connection: domain.ProviderConnection{ID: "pc-1", OrganizationID: testOrg, ProviderConnectionSettings: domain.ProviderConnectionSettings{Name: input.Name, ProviderType: input.ProviderType, Enabled: true, Configuration: input.Configuration, CredentialReferences: input.CredentialReferences}, CreatedBy: userAdmin, UpdatedBy: userAdmin, CreatedAt: epoch, UpdatedAt: epoch}}
	h, err := NewHandler(testOrg, repo, fakeAuthenticator{})
	if err != nil {
		t.Fatal(err)
	}
	return repo, h
}
func (f *connectionRepo) CreateProviderConnection(_ context.Context, a domain.UserID, o domain.OrganizationID, s domain.ProviderConnectionSettings) (domain.ProviderConnection, error) {
	return f.connection, f.record("CreateProviderConnection", a, o, s)
}
func (f *connectionRepo) ListProviderConnections(_ context.Context, a domain.UserID, o domain.OrganizationID) ([]domain.ProviderConnection, error) {
	return []domain.ProviderConnection{f.connection}, f.record("ListProviderConnections", a, o)
}
func (f *connectionRepo) GetProviderConnection(_ context.Context, a domain.UserID, o domain.OrganizationID, id domain.ProviderConnectionID) (domain.ProviderConnection, error) {
	return f.connection, f.record("GetProviderConnection", a, o, id)
}
func (f *connectionRepo) UpdateProviderConnection(_ context.Context, a domain.UserID, o domain.OrganizationID, id domain.ProviderConnectionID, s domain.ProviderConnectionSettings) (domain.ProviderConnection, error) {
	return f.connection, f.record("UpdateProviderConnection", a, o, id, s)
}
func (f *connectionRepo) DisableProviderConnection(_ context.Context, a domain.UserID, o domain.OrganizationID, id domain.ProviderConnectionID) (domain.ProviderConnection, error) {
	c := f.connection
	c.Enabled = false
	return c, f.record("DisableProviderConnection", a, o, id)
}

func TestProviderConnectionAdminBoundary(t *testing.T) {
	routes := []req{
		{method: "POST", path: "/v1/provider-connections", body: validConnectionBody},
		{method: "GET", path: "/v1/provider-connections"},
		{method: "GET", path: "/v1/provider-connections/pc-1"},
		{method: "PUT", path: "/v1/provider-connections/pc-1", body: validConnectionBody},
		{method: "POST", path: "/v1/provider-connections/pc-1/disable"},
	}
	for _, route := range routes {
		t.Run(route.method+route.path, func(t *testing.T) {
			for _, user := range append(append([]domain.UserID{}, allUsers...), userSuspend, userGhost, "") {
				repo, h := newConnectionFixture(t)
				r := route
				r.user = user
				response := serve(h, r)
				if user == userAdmin {
					want := 200
					if r.method == "POST" && r.path == "/v1/provider-connections" {
						want = 201
					}
					if response.Code != want {
						t.Fatalf("admin status=%d body=%s", response.Code, response.Body)
					}
					calls := repo.allCalls()
					if len(calls) != 1 || calls[0].Actor != userAdmin || calls[0].Org != testOrg {
						t.Fatalf("wrong scoped call: %+v", calls)
					}
					if !strings.Contains(response.Body.String(), `"capabilities":["source-verification"]`) {
						t.Fatal("missing derived capabilities")
					}
					if strings.HasSuffix(r.path, "/disable") && !strings.Contains(response.Body.String(), `"enabled":false`) {
						t.Fatal("disable response enabled")
					}
				} else {
					if response.Code != http.StatusForbidden && response.Code != http.StatusUnauthorized {
						t.Fatalf("user %s status=%d", user, response.Code)
					}
					if len(repo.allCalls()) != 0 {
						t.Fatal("unauthorized repository call")
					}
				}
			}
			repo, h := newConnectionFixture(t)
			repo.world.suspendedMembership = true
			r := route
			r.user = userAdmin
			if got := serve(h, r); got.Code != http.StatusForbidden {
				t.Fatalf("suspended admin status=%d", got.Code)
			}
			if len(repo.allCalls()) != 0 {
				t.Fatal("suspended admin reached repository")
			}
		})
	}
}

func TestProviderConnectionRejectsInvalidInputWithoutEcho(t *testing.T) {
	for _, body := range []string{
		strings.Replace(validConnectionBody, `"github"`, `"unsupported"`, 1),
		strings.Replace(validConnectionBody, `"app_id":"123"`, `"app_id":"raw-secret-canary"`, 1),
		strings.Replace(validConnectionBody, `"env:GITHUB_KEY"`, `"raw-secret-canary"`, 1),
		strings.Replace(validConnectionBody, `"app_id":"123"`, `"app_id":"123","password":"raw-secret-canary"`, 1),
		strings.Replace(validConnectionBody, `"enabled":true,`, ``, 1),
		strings.Replace(validConnectionBody, `"name":`, `"capabilities":["deployment-execution"],"name":`, 1),
		strings.Replace(validConnectionBody, `"name":`, `"organization_id":"other","name":`, 1),
		strings.Replace(validConnectionBody, `"name":`, `"id":"duplicate","name":`, 1),
		validConnectionBody + `{}`, `{"name":"raw-secret-canary"`,
	} {
		for _, method := range []string{"POST", "PUT"} {
			repo, h := newConnectionFixture(t)
			path := "/v1/provider-connections"
			if method == "PUT" {
				path += "/pc-1"
			}
			response := serve(h, req{method: method, path: path, body: body, user: userAdmin})
			if response.Code != http.StatusBadRequest || strings.Contains(response.Body.String(), "raw-secret-canary") {
				t.Fatalf("invalid input response=%d %s", response.Code, response.Body)
			}
			if len(repo.allCalls()) != 0 {
				t.Fatal("invalid input reached persistence")
			}
		}
	}
}

func TestProviderConnectionErrorsAndResponseSafety(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{domain.ErrNotFound, 404}, {domain.ErrConflict, 409}, {domain.ErrAccessDenied, 403}, {domain.ErrInvalidProviderConnection, 400}, {errors.New("raw-secret-canary"), 500}} {
		repo, h := newConnectionFixture(t)
		repo.failWith = tc.err
		response := serve(h, req{method: "GET", path: "/v1/provider-connections/other-org-id", user: userAdmin})
		if response.Code != tc.status || strings.Contains(response.Body.String(), "raw-secret-canary") {
			t.Fatalf("unsafe error: %d %s", response.Code, response.Body)
		}
	}
	for _, path := range []string{"/v1/provider-connections", "/v1/provider-connections/pc-1"} {
		for _, corrupt := range []func(*connectionRepo){func(r *connectionRepo) { r.connection.OrganizationID = "other" }, func(r *connectionRepo) { r.connection.CredentialReferences["private_key"] = "raw-secret-canary" }} {
			repo, h := newConnectionFixture(t)
			corrupt(repo)
			response := serve(h, req{method: "GET", path: path, user: userAdmin})
			if response.Code != 500 || strings.Contains(response.Body.String(), "raw-secret-canary") {
				t.Fatalf("unsafe response: %d %s", response.Code, response.Body)
			}
		}
	}
	repo, h := newConnectionFixture(t)
	response := serve(h, req{method: "DELETE", path: "/v1/provider-connections/pc-1", user: userAdmin})
	if response.Code < 400 || len(repo.allCalls()) != 0 {
		t.Fatal("destructive deletion exposed")
	}
}

func TestProviderConnectionArchivedOrganization(t *testing.T) {
	repo, h := newConnectionFixture(t)
	repo.mutateSnapshot = func(s *domain.AuthorizationContext) { s.Organization.Status = domain.OrganizationArchived }
	response := serve(h, req{method: "POST", path: "/v1/provider-connections", body: validConnectionBody, user: userAdmin})
	if response.Code != http.StatusForbidden || len(repo.allCalls()) != 0 {
		t.Fatalf("archived organization response=%d calls=%v", response.Code, repo.allCalls())
	}
}
