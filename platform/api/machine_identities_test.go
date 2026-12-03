package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type machineAPIRepo struct {
	*fakeRepo
	MachineIdentityRepository
	machine    domain.MachineIdentity
	credential domain.MachineCredential
	secret     string
	err        error
	calls      int
}

func (r *machineAPIRepo) ListMachineIdentities(_ context.Context, actor domain.UserID, org domain.OrganizationID) ([]domain.MachineIdentity, error) {
	r.calls++
	if actor != userAdmin || org != testOrg {
		return nil, domain.ErrAccessDenied
	}
	return []domain.MachineIdentity{r.machine}, r.err
}
func (r *machineAPIRepo) IssueMachineCredential(_ context.Context, actor domain.UserID, org domain.OrganizationID, id domain.MachineIdentityID, _ []domain.MachineGrantID, _ time.Time) (domain.MachineCredential, string, error) {
	r.calls++
	if actor != userAdmin || org != testOrg || id != r.machine.ID {
		return domain.MachineCredential{}, "", domain.ErrAccessDenied
	}
	return r.credential, r.secret, r.err
}
func (r *machineAPIRepo) ListMachineCredentials(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID) ([]domain.MachineCredential, error) {
	r.calls++
	return []domain.MachineCredential{r.credential}, r.err
}
func (r *machineAPIRepo) GetMachineCredential(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID, domain.MachineCredentialID) (domain.MachineCredential, error) {
	r.calls++
	return r.credential, r.err
}
func (r *machineAPIRepo) AuthenticateMachineCredentialForOrganization(_ context.Context, org domain.OrganizationID, token string) (domain.MachinePrincipal, error) {
	if org != testOrg || token != r.secret {
		return domain.MachinePrincipal{}, domain.ErrAccessDenied
	}
	return domain.MachinePrincipal{OrganizationID: org, MachineIdentityID: r.machine.ID, CredentialID: r.credential.ID, AuthenticationMethod: domain.MachineAuthenticationCredential, Source: domain.MachineSource{System: "ci", Instance: "test"}}, nil
}

func newMachineAPIRepo(t *testing.T) *machineAPIRepo {
	id, secret := generatedMachineToken(t)
	return &machineAPIRepo{fakeRepo: newFakeRepo(), machine: domain.MachineIdentity{ID: "machine-1", OrganizationID: testOrg, Name: "CI", Status: domain.MachineIdentityActive}, credential: domain.MachineCredential{ID: id, OrganizationID: testOrg, MachineIdentityID: "machine-1", GrantIDs: []domain.MachineGrantID{"grant-1"}}, secret: secret}
}
func TestMachineManagementPermissionsAndSecretResponses(t *testing.T) {
	repo := newMachineAPIRepo(t)
	worker, _ := NewStaticWorkerAuthenticator(workerToken)
	h, err := NewHandlerWithWorker(testOrg, repo, fakeAuthenticator{}, worker)
	if err != nil {
		t.Fatal(err)
	}
	base := "/v1/machine-identities"
	machine := base + "/machine-1"
	credentials := machine + "/credentials"
	input := `{"grant_ids":["grant-1"],"expires_at":"` + time.Now().Add(time.Hour).Format(time.RFC3339) + `"}`
	routes := []req{
		{method: "GET", path: base}, {method: "POST", path: base, body: `{"name":"CI"}`}, {method: "GET", path: machine}, {method: "PUT", path: machine, body: `{"name":"CI"}`}, {method: "POST", path: machine + "/disable"}, {method: "PUT", path: machine + "/source", body: `{"system":"ci","instance":"test"}`}, {method: "GET", path: machine + "/grants"}, {method: "POST", path: machine + "/grants", body: `{"capability":"release.register","service_id":"svc-a"}`}, {method: "POST", path: machine + "/grants/grant-1/revoke"}, {method: "GET", path: credentials}, {method: "POST", path: credentials, body: input}, {method: "GET", path: credentials + "/" + string(repo.credential.ID)}, {method: "POST", path: credentials + "/" + string(repo.credential.ID) + "/revoke"}, {method: "POST", path: credentials + "/" + string(repo.credential.ID) + "/rotate", body: `{"expires_at":"` + time.Now().Add(time.Hour).Format(time.RFC3339) + `"}`},
	}
	for _, route := range routes {
		for _, user := range []domain.UserID{"", userDev, userSuspend, userGhost} {
			r := route
			r.user = user
			response := serve(h, r)
			if response.Code != 401 && response.Code != 403 {
				t.Fatalf("%s %s non-admin=%d", r.method, r.path, response.Code)
			}
		}
		r := route
		r.header = map[string]string{"Authorization": "Bearer " + repo.secret}
		if response := serve(h, r); response.Code != 401 {
			t.Fatalf("machine admin route=%d", response.Code)
		}
	}
	if repo.calls != 0 {
		t.Fatal("unauthorized access reached repository")
	}
	response := serve(h, req{method: "POST", path: credentials, user: userAdmin, body: input})
	if response.Code != 201 || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("issue status=%d", response.Code)
	}
	var issued issuedMachineCredentialResponse
	if err := json.Unmarshal(response.Body.Bytes(), &issued); err != nil || issued.Secret != repo.secret || issued.Credential.ID != repo.credential.ID {
		t.Fatal("issuance response invalid")
	}
	for _, path := range []string{credentials, credentials + "/" + string(repo.credential.ID)} {
		response := serve(h, req{method: "GET", path: path, user: userAdmin})
		if response.Code != 200 || strings.Contains(response.Body.String(), repo.secret) || strings.Contains(response.Body.String(), `"secret"`) || strings.Contains(response.Body.String(), `"verifier"`) {
			t.Fatal("metadata response exposed secret")
		}
	}
	response = serve(h, req{method: "GET", path: "/v1/machine/self", header: map[string]string{"Authorization": "Bearer " + repo.secret}})
	if response.Code != 200 || strings.Contains(response.Body.String(), repo.secret) || !strings.Contains(response.Body.String(), `"machine_identity_id":"machine-1"`) {
		t.Fatal("machine self response invalid")
	}
	for _, path := range []string{"/v1/services", "/internal/v1/jobs/claim", "/v1/services/svc-a/releases"} {
		response := serve(h, req{method: "POST", path: path, header: map[string]string{"Authorization": "Bearer " + repo.secret}})
		if response.Code < 400 {
			t.Fatal("machine accepted unsupported operation")
		}
	}
	if response := serve(h, req{method: "GET", path: "/v1/machine/self", user: userAdmin}); response.Code != 401 {
		t.Fatal("human bearer accepted as machine")
	}
	repo.err = errors.New(repo.secret)
	response = serve(h, req{method: "POST", path: credentials, user: userAdmin, body: input})
	if response.Code != 500 || strings.Contains(response.Body.String(), repo.secret) {
		t.Fatal("error leaked plaintext")
	}
	repo.err = nil
	repo.credential.OrganizationID = "other"
	response = serve(h, req{method: "POST", path: credentials, user: userAdmin, body: input})
	if response.Code != 500 || strings.Contains(response.Body.String(), repo.secret) {
		t.Fatal("foreign issuance exposed")
	}
}

func TestMachineManagementStrictInput(t *testing.T) {
	repo := newMachineAPIRepo(t)
	h, _ := NewHandler(testOrg, repo, fakeAuthenticator{})
	path := "/v1/machine-identities/machine-1/credentials"
	for _, body := range []string{`{}`, `{"grant_ids":["grant-1"],"expires_at":"bad"}`, `{"secret":"canary","grant_ids":["grant-1"]}`, `{"grant_ids":["grant-1"],"expires_at":"2020-01-01T00:00:00Z"}`, strings.Repeat("x", 16385), `{} {}`} {
		r := serve(h, req{method: "POST", path: path, body: body, user: userAdmin})
		if r.Code != 400 || repo.calls != 0 || strings.Contains(r.Body.String(), "canary") {
			t.Fatalf("invalid input status=%d", r.Code)
		}
	}
}
