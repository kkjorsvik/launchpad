package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type routeCase struct {
	name    string
	method  string
	path    string
	body    string
	headers map[string]string
	allowed []domain.UserID // users who may reach the storage method
	call    string          // storage method expected for allowed users
	denied  int             // expected status for everyone else (403 unless noted)
}

var idempotency = map[string]string{"Idempotency-Key": "key-1"}

const digest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
const commit40 = "0123456789abcdef0123456789abcdef01234567"

func sensitiveRoutes() []routeCase {
	admin := []domain.UserID{userAdmin}
	adminOrOwnerA := []domain.UserID{userAdmin, userOwner}
	manageA := []domain.UserID{userAdmin, userOwner, userDev}
	viewA := []domain.UserID{userAdmin, userOwner, userDev, userViewer}
	return []routeCase{
		// User and membership administration: organization administrators only.
		{"list users", "GET", "/v1/users", "", nil, admin, "ListUsers", 403},
		{"provision user", "POST", "/v1/users", `{"subject":"sub-1","organization_role":"member"}`, nil, admin, "ProvisionUser", 403},
		{"provision admin", "POST", "/v1/users", `{"subject":"sub-1","organization_role":"admin"}`, nil, admin, "ProvisionUser", 403},
		{"set org membership", "PUT", "/v1/users/u-dev/membership", `{"role":"admin","status":"active"}`, nil, admin, "SetOrganizationMembership", 403},
		{"set user status", "PUT", "/v1/users/u-dev/status", `{"status":"suspended"}`, nil, admin, "SetUserStatus", 403},
		// Teams.
		{"create team", "POST", "/v1/teams", `{"slug":"c","name":"C"}`, nil, admin, "CreateTeam", 403},
		{"list team members", "GET", "/v1/teams/team-a/members", "", nil, adminOrOwnerA, "ListTeamUsers", 403},
		{"set team membership", "PUT", "/v1/teams/team-a/members/u-viewer", `{"role":"owner","status":"active"}`, nil, adminOrOwnerA, "SetTeamMembership", 403},
		{"unknown team membership", "PUT", "/v1/teams/team-zzz/members/u-viewer", `{"role":"owner","status":"active"}`, nil, nil, "", 403},
		{"projects list", "GET", "/v1/projects", "", nil, admin, "ListProjects", 403},
		{"project create", "POST", "/v1/projects", `{"slug":"p","name":"P"}`, nil, admin, "CreateProject", 403},
		// Service registration and visibility.
		{"register service", "POST", "/v1/services", `{"slug":"new-svc","name":"New","owning_team_id":"team-a"}`, nil, manageA, "CreateService", 403},
		{"register service for another team", "POST", "/v1/services", `{"slug":"new-svc","name":"New","owning_team_id":"team-b"}`, nil, []domain.UserID{userAdmin, userOtherDev, userOtherOwn}, "CreateService", 403},
		{"register service in unknown team", "POST", "/v1/services", `{"slug":"new-svc","name":"New","owning_team_id":"team-zzz"}`, nil, nil, "", 403},
		{"list releases", "GET", "/v1/services/svc-a/releases", "", nil, viewA, "ListServiceReleases", 403},
		{"list deployment requests", "GET", "/v1/services/svc-a/deployment-requests", "", nil, viewA, "ListDeploymentRequests", 403},
		{"list repository links", "GET", "/v1/services/svc-a/repositories", "", nil, viewA, "ListServiceRepositories", 403},
		// Repository links and verification.
		{"link repository", "POST", "/v1/services/svc-a/repositories", `{"repository_url":"https://github.com/acme/app","source_path":"."}`, nil, manageA, "LinkServiceRepository", 403},
		{"unlink repository", "DELETE", "/v1/services/svc-a/repositories/link-1", "", nil, manageA, "UnlinkServiceRepository", 403},
		{"verify repository", "POST", "/v1/services/svc-a/repositories/link-1/verify", "", nil, manageA, "RecordServiceRepositoryVerification", 403},
		{"link repository on unknown service", "POST", "/v1/services/svc-zzz/repositories", `{"repository_url":"https://github.com/acme/app"}`, nil, nil, "", 403},
		// Release registration.
		{"register release", "POST", "/v1/services/svc-a/releases", `{"source_commit":"` + commit40 + `","image_digest":"` + digest + `"}`, nil, manageA, "CreateRelease", 403},
		// Environment grants and configuration.
		{"list environments", "GET", "/v1/environments", "", nil, admin, "ListEnvironments", 403},
		{"create environment", "POST", "/v1/environments", `{"slug":"stage","name":"Stage","approval_policy":"required"}`, nil, admin, "CreateEnvironment", 403},
		{"list grants", "GET", "/v1/environments/env-dev/grants", "", nil, admin, "ListEnvironmentGrants", 403},
		{"create user grant", "POST", "/v1/environments/env-dev/grants", `{"user_id":"u-outsider","capability":"deployment.request"}`, nil, admin, "CreateEnvironmentGrant", 403},
		{"create team grant", "POST", "/v1/environments/env-prod/grants", `{"team_id":"team-a","capability":"deployment.approve"}`, nil, admin, "CreateEnvironmentGrant", 403},
		{"revoke grant", "DELETE", "/v1/environments/env-dev/grants/g-dev-request", "", nil, admin, "RevokeEnvironmentGrant", 403},
		{"grant on foreign environment", "POST", "/v1/environments/env-foreign/grants", `{"user_id":"u-outsider","capability":"deployment.request"}`, nil, nil, "", 403},
		{"revoke grant on foreign environment", "DELETE", "/v1/environments/env-foreign/grants/g-dev-request", "", nil, nil, "", 403},
		// Deployment requests: an environment grant is required; administrators have none here.
		{"request deployment", "POST", "/v1/services/svc-a/deployment-requests", `{"environment_id":"env-dev","release_id":"rel-1"}`, idempotency, []domain.UserID{userOwner, userDev}, "CreateDeploymentRequest", 403},
		{"request deployment to ungranted environment", "POST", "/v1/services/svc-a/deployment-requests", `{"environment_id":"env-prod","release_id":"rel-1"}`, idempotency, nil, "", 403},
		{"request deployment to unbound environment", "POST", "/v1/services/svc-b/deployment-requests", `{"environment_id":"env-prod","release_id":"rel-b"}`, idempotency, nil, "", 403},
		{"request deployment to foreign environment", "POST", "/v1/services/svc-a/deployment-requests", `{"environment_id":"env-foreign","release_id":"rel-1"}`, idempotency, nil, "", 403},
		{"request deployment of foreign service", "POST", "/v1/services/svc-foreign/deployment-requests", `{"environment_id":"env-dev","release_id":"rel-1"}`, idempotency, nil, "", 403},
		// Approvals: a separate grant, and unauthorized callers learn nothing (404).
		{"approve production deployment", "POST", "/v1/deployment-requests/req-prod/approval", `{"decision":"approved"}`, nil, []domain.UserID{userApprover}, "CreateApproval", 404},
		{"reject production deployment", "POST", "/v1/deployment-requests/req-prod/approval", `{"decision":"rejected"}`, nil, []domain.UserID{userApprover}, "CreateApproval", 404},
		{"approve another team's request", "POST", "/v1/deployment-requests/req-b/approval", `{"decision":"approved"}`, nil, nil, "", 404},
		{"approve unknown request", "POST", "/v1/deployment-requests/req-zzz/approval", `{"decision":"approved"}`, nil, nil, "", 404},
		// Invitations.
		{"list invitations", "GET", "/v1/invitations", "", nil, admin, "ListInvitations", 403},
		{"create invitation", "POST", "/v1/invitations", `{"email":"new@example.com","organization_role":"member"}`, nil, admin, "CreateInvitation", 403},
		{"create admin invitation", "POST", "/v1/invitations", `{"email":"new@example.com","organization_role":"admin"}`, nil, admin, "CreateInvitation", 403},
		{"create team invitation", "POST", "/v1/invitations", `{"email":"new@example.com","team_id":"team-a","team_role":"owner"}`, nil, admin, "CreateInvitation", 403},
		{"revoke invitation", "DELETE", "/v1/invitations/inv-1", "", nil, admin, "RevokeInvitation", 403},
	}
}

func contains(users []domain.UserID, user domain.UserID) bool {
	for _, candidate := range users {
		if candidate == user {
			return true
		}
	}
	return false
}

// Every sensitive route is exercised by every kind of user. Only the listed
// users may reach the storage method; everyone else must be refused before any
// mutating or listing storage call.
func TestSensitiveRoutesEnforceAuthorizationBeforeStorage(t *testing.T) {
	for _, route := range sensitiveRoutes() {
		for _, user := range append(append([]domain.UserID{}, allUsers...), userSuspend) {
			f := newFixture(t)
			response := f.do(req{method: route.method, path: route.path, body: route.body, user: user, header: route.headers})
			label := route.name + " as " + string(user)
			if contains(route.allowed, user) {
				if response.Code < 200 || response.Code > 299 {
					t.Errorf("%s: status %d (%s), want success", label, response.Code, bodyString(response))
				}
				found := false
				for _, c := range f.repo.allCalls() {
					if c.Method == route.call {
						found = true
						if c.Actor != user && c.Actor != "" {
							t.Errorf("%s: storage acted as %q, want the authenticated user", label, c.Actor)
						}
						if c.Org != testOrg && c.Org != "" {
							t.Errorf("%s: storage org = %q", label, c.Org)
						}
					}
				}
				if !found {
					t.Errorf("%s: expected storage call %s, got %+v", label, route.call, f.repo.allCalls())
				}
				continue
			}
			if response.Code != route.denied {
				t.Errorf("%s: status %d (%s), want %d", label, response.Code, bodyString(response), route.denied)
			}
			if got := f.repo.mutations(); len(got) != 0 {
				t.Errorf("%s: refused request reached mutating storage: %+v", label, got)
			}
			for _, c := range f.repo.allCalls() {
				if strings.HasPrefix(c.Method, "List") {
					t.Errorf("%s: refused request listed %s", label, c.Method)
				}
			}
			if response.Code == 403 {
				mustContain(t, bodyString(response), `"access_denied"`)
			}
		}
	}
}

// An organization administrator holds no environment capabilities implicitly.
func TestOrganizationAdministratorDoesNotImplicitlyDeployOrApprove(t *testing.T) {
	f := newFixture(t)
	response := f.do(req{method: "POST", path: "/v1/services/svc-a/deployment-requests", user: userAdmin,
		body: `{"environment_id":"env-dev","release_id":"rel-1"}`, header: idempotency})
	if response.Code != http.StatusForbidden {
		t.Errorf("deployment request: %d", response.Code)
	}
	response = f.do(req{method: "POST", path: "/v1/deployment-requests/req-prod/approval", user: userAdmin, body: `{"decision":"approved"}`})
	if response.Code != http.StatusNotFound {
		t.Errorf("approval: %d", response.Code)
	}
	if len(f.repo.mutations()) != 0 {
		t.Errorf("mutations: %+v", f.repo.mutations())
	}
	// The same administrator must grant the capability explicitly to obtain it.
	f.repo.world.grants = append(f.repo.world.grants, domain.EnvironmentGrant{ID: "g-admin", OrganizationID: testOrg, EnvironmentID: "env-dev",
		Principal: domain.GrantPrincipal{Kind: domain.GrantPrincipalUser, UserID: userAdmin}, Capability: domain.CapabilityRequestDeployment, GrantedBy: userAdmin, GrantedAt: epoch})
	response = f.do(req{method: "POST", path: "/v1/services/svc-a/deployment-requests", user: userAdmin,
		body: `{"environment_id":"env-dev","release_id":"rel-1"}`, header: idempotency})
	if response.Code != http.StatusCreated {
		t.Errorf("explicit grant: %d %s", response.Code, bodyString(response))
	}
	// Approval remains a separate capability.
	response = f.do(req{method: "POST", path: "/v1/deployment-requests/req-prod/approval", user: userAdmin, body: `{"decision":"approved"}`})
	if response.Code != http.StatusNotFound {
		t.Errorf("approval with only a request grant: %d", response.Code)
	}
}

// Viewers and revoked grants do not confer deployment rights.
func TestGrantStateIsHonoured(t *testing.T) {
	f := newFixture(t)
	body := `{"environment_id":"env-dev","release_id":"rel-1"}`
	if got := f.do(req{method: "POST", path: "/v1/services/svc-a/deployment-requests", user: userViewer, body: body, header: idempotency}).Code; got != 403 {
		t.Errorf("viewer via team grant: %d", got)
	}
	revoked := epoch.Add(1)
	f.repo.world.grants[0].RevokedAt = &revoked
	if got := f.do(req{method: "POST", path: "/v1/services/svc-a/deployment-requests", user: userDev, body: body, header: idempotency}).Code; got != 403 {
		t.Errorf("revoked grant: %d", got)
	}
	if len(f.repo.mutations()) != 0 {
		t.Errorf("mutations: %+v", f.repo.mutations())
	}
}

// Suspended organization membership removes every administrative right.
func TestSuspendedAdministratorIsRefused(t *testing.T) {
	f := newFixture(t)
	f.repo.world.suspendedMembership = true
	for _, route := range sensitiveRoutes() {
		response := f.do(req{method: route.method, path: route.path, body: route.body, user: userAdmin, header: route.headers})
		if response.Code != 403 && response.Code != 404 {
			t.Errorf("%s: status %d", route.name, response.Code)
		}
	}
	if len(f.repo.mutations()) != 0 {
		t.Errorf("mutations: %+v", f.repo.mutations())
	}
}

// Users are resolved from the authenticated principal alone. Request headers,
// query strings and bodies cannot choose the acting user or organization.
func TestIdentityCannotBeSuppliedByTheRequest(t *testing.T) {
	f := newFixture(t)
	response := f.do(req{method: "POST", path: "/v1/teams?user_id=u-admin&organization_id=org-2", user: userDev, body: `{"slug":"x","name":"X"}`,
		header: map[string]string{"X-User-Id": string(userAdmin), "X-Launchpad-User": string(userAdmin), "X-Forwarded-User": string(userAdmin), "X-Organization-Id": "org-2"}})
	if response.Code != http.StatusForbidden {
		t.Fatalf("status %d", response.Code)
	}
	// Even for an allowed action the storage actor is the authenticated user.
	response = f.do(req{method: "POST", path: "/v1/teams", user: userAdmin, body: `{"slug":"x","name":"X"}`,
		header: map[string]string{"X-User-Id": string(userDev)}})
	if response.Code != http.StatusCreated {
		t.Fatalf("status %d", response.Code)
	}
	mutations := f.repo.mutations()
	if len(mutations) != 1 || mutations[0].Actor != userAdmin || mutations[0].Org != testOrg {
		t.Errorf("mutations = %+v", mutations)
	}
}

// Ownership, role and identity fields that clients are not allowed to set are
// rejected as unknown fields before authorization or storage.
func TestClientSuppliedOwnershipAndRolesAreRejected(t *testing.T) {
	cases := []struct {
		name, method, path, body string
		user                     domain.UserID
		headers                  map[string]string
	}{
		{"service owner override", "POST", "/v1/services", `{"slug":"s","name":"S","owning_team_id":"team-a","owner":"team-b"}`, userDev, nil},
		{"service org override", "POST", "/v1/services", `{"slug":"s","name":"S","owning_team_id":"team-a","organization_id":"org-2"}`, userDev, nil},
		{"deployment requester", "POST", "/v1/services/svc-a/deployment-requests", `{"environment_id":"env-dev","release_id":"rel-1","requested_by":"u-admin"}`, userDev, idempotency},
		{"deployment approval inline", "POST", "/v1/services/svc-a/deployment-requests", `{"environment_id":"env-dev","release_id":"rel-1","approved":true}`, userDev, idempotency},
		{"approval decider", "POST", "/v1/deployment-requests/req-prod/approval", `{"decision":"approved","decided_by":"u-admin"}`, userApprover, nil},
		{"release creator", "POST", "/v1/services/svc-a/releases", `{"source_commit":"` + commit40 + `","image_digest":"` + digest + `","created_by":"u-admin"}`, userDev, nil},
		{"grant by", "POST", "/v1/environments/env-dev/grants", `{"user_id":"u-dev","capability":"deployment.request","granted_by":"u-owner"}`, userAdmin, nil},
		{"invitation creator", "POST", "/v1/invitations", `{"email":"a@example.com","created_by":"u-owner"}`, userAdmin, nil},
		{"team membership org role", "PUT", "/v1/teams/team-a/members/u-dev", `{"role":"owner","status":"active","organization_role":"admin"}`, userOwner, nil},
	}
	for _, test := range cases {
		f := newFixture(t)
		response := f.do(req{method: test.method, path: test.path, body: test.body, user: test.user, header: test.headers})
		if response.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d (%s), want 400", test.name, response.Code, bodyString(response))
		}
		if len(f.repo.mutations()) != 0 {
			t.Errorf("%s: reached storage: %+v", test.name, f.repo.mutations())
		}
	}
}

// Role strings are validated against the closed set, so a team owner cannot
// escalate by sending organization or invented roles.
func TestInvalidRolesAndCapabilitiesAreRejected(t *testing.T) {
	cases := []struct {
		name, method, path, body string
		user                     domain.UserID
	}{
		{"team role owner-ish", "PUT", "/v1/teams/team-a/members/u-dev", `{"role":"admin","status":"active"}`, userOwner},
		{"team role empty", "PUT", "/v1/teams/team-a/members/u-dev", `{"role":"","status":"active"}`, userOwner},
		{"team status", "PUT", "/v1/teams/team-a/members/u-dev", `{"role":"owner","status":"root"}`, userOwner},
		{"org role", "PUT", "/v1/users/u-dev/membership", `{"role":"superuser","status":"active"}`, userAdmin},
		{"org role from team vocabulary", "PUT", "/v1/users/u-dev/membership", `{"role":"owner","status":"active"}`, userAdmin},
		{"user status", "PUT", "/v1/users/u-dev/status", `{"status":"deleted"}`, userAdmin},
		{"provision role", "POST", "/v1/users", `{"subject":"s","organization_role":"owner"}`, userAdmin},
		{"provision blank subject", "POST", "/v1/users", `{"subject":"   ","organization_role":"member"}`, userAdmin},
		{"grant capability management", "POST", "/v1/environments/env-dev/grants", `{"user_id":"u-dev","capability":"organization.manage"}`, userAdmin},
		{"grant capability environment configure", "POST", "/v1/environments/env-dev/grants", `{"user_id":"u-dev","capability":"environment.configure"}`, userAdmin},
		{"grant capability empty", "POST", "/v1/environments/env-dev/grants", `{"user_id":"u-dev","capability":""}`, userAdmin},
		{"grant both principals", "POST", "/v1/environments/env-dev/grants", `{"user_id":"u-dev","team_id":"team-a","capability":"deployment.request"}`, userAdmin},
		{"grant no principal", "POST", "/v1/environments/env-dev/grants", `{"capability":"deployment.request"}`, userAdmin},
		{"environment policy", "POST", "/v1/environments", `{"slug":"x","name":"X","approval_policy":"never"}`, userAdmin},
		{"environment slug", "POST", "/v1/environments", `{"slug":"Bad Slug","name":"X","approval_policy":"required"}`, userAdmin},
		{"approval decision", "POST", "/v1/deployment-requests/req-prod/approval", `{"decision":"maybe"}`, userApprover},
		{"approval decision empty", "POST", "/v1/deployment-requests/req-prod/approval", `{}`, userApprover},
		{"invitation role", "POST", "/v1/invitations", `{"email":"a@example.com","organization_role":"owner"}`, userAdmin},
		{"invitation team role", "POST", "/v1/invitations", `{"email":"a@example.com","team_id":"team-a","team_role":"admin"}`, userAdmin},
		{"invitation team without role", "POST", "/v1/invitations", `{"email":"a@example.com","team_id":"team-a"}`, userAdmin},
		{"invitation display-name email", "POST", "/v1/invitations", `{"email":"Eve <eve@example.com>"}`, userAdmin},
		{"invitation empty email", "POST", "/v1/invitations", `{"email":""}`, userAdmin},
		{"service slug", "POST", "/v1/services", `{"slug":"-x","name":"S","owning_team_id":"team-a"}`, userOwner},
		{"service duplicate environments", "POST", "/v1/services", `{"slug":"s","name":"S","owning_team_id":"team-a","environment_ids":["env-dev","env-dev"]}`, userOwner},
		{"service missing team", "POST", "/v1/services", `{"slug":"s","name":"S"}`, userOwner},
		{"link non-https", "POST", "/v1/services/svc-a/repositories", `{"repository_url":"http://github.com/acme/app"}`, userOwner},
		{"link userinfo", "POST", "/v1/services/svc-a/repositories", `{"repository_url":"https://user:pw@github.com/acme/app"}`, userOwner},
		{"link traversal path", "POST", "/v1/services/svc-a/repositories", `{"repository_url":"https://github.com/acme/app","source_path":"../x"}`, userOwner},
		{"link absolute path", "POST", "/v1/services/svc-a/repositories", `{"repository_url":"https://github.com/acme/app","source_path":"/etc"}`, userOwner},
		{"release short commit", "POST", "/v1/services/svc-a/releases", `{"source_commit":"abc123","image_digest":"` + digest + `"}`, userOwner},
		{"release bad digest", "POST", "/v1/services/svc-a/releases", `{"source_commit":"` + commit40 + `","image_digest":"latest"}`, userOwner},
		{"release commit and sources", "POST", "/v1/services/svc-a/releases", `{"source_commit":"` + commit40 + `","image_digest":"` + digest + `","sources":[{"service_repository_id":"link-1","commit":"` + commit40 + `"}]}`, userOwner},
		{"release duplicate sources", "POST", "/v1/services/svc-a/releases", `{"image_digest":"` + digest + `","sources":[{"service_repository_id":"link-1","commit":"` + commit40 + `"},{"service_repository_id":"link-1","commit":"` + commit40 + `"}]}`, userOwner},
	}
	for _, test := range cases {
		f := newFixture(t)
		response := f.do(req{method: test.method, path: test.path, body: test.body, user: test.user})
		if response.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d (%s), want 400", test.name, response.Code, bodyString(response))
		}
		if len(f.repo.mutations()) != 0 {
			t.Errorf("%s: reached storage: %+v", test.name, f.repo.mutations())
		}
	}
}

// Release sources must belong to the service being released, and the commit is
// verified against the repository linked to that service, never one supplied
// by the client.
func TestReleaseSourcesAreScopedToTheServiceLinks(t *testing.T) {
	f := newFixture(t)
	body := func(link string) string {
		return `{"image_digest":"` + digest + `","sources":[{"service_repository_id":"` + link + `","commit":"` + commit40 + `"}]}`
	}
	response := f.do(req{method: "POST", path: "/v1/services/svc-a/releases", user: userOwner, body: body("link-of-another-service")})
	if response.Code != http.StatusBadRequest {
		t.Errorf("foreign link: %d", response.Code)
	}
	if f.scm.commitCalls != 0 || len(f.repo.mutations()) != 0 {
		t.Errorf("foreign link reached verification or storage")
	}
	response = f.do(req{method: "POST", path: "/v1/services/svc-a/releases", user: userOwner, body: body("link-1")})
	if response.Code != http.StatusCreated || f.scm.commitCalls != 1 {
		t.Errorf("own link: %d %s (commit verifications=%d)", response.Code, bodyString(response), f.scm.commitCalls)
	}
	// Source control failure prevents release creation.
	f.scm.commitErr = domainError("commit missing")
	before := len(f.repo.mutations())
	response = f.do(req{method: "POST", path: "/v1/services/svc-a/releases", user: userOwner, body: body("link-1")})
	if response.Code == http.StatusCreated || len(f.repo.mutations()) != before {
		t.Errorf("failed verification still created a release: %d", response.Code)
	}
}

type domainError string

func (e domainError) Error() string { return string(e) }

// Verification of repositories and listing of services honour visibility.
func TestServiceVisibility(t *testing.T) {
	f := newFixture(t)
	expect := map[domain.UserID][]string{
		userAdmin: {"svc-a", "svc-b"}, userOwner: {"svc-a"}, userDev: {"svc-a"}, userViewer: {"svc-a"},
		userOtherDev: {"svc-b"}, userOtherOwn: {"svc-b"}, userOutsider: {}, userApprover: {},
	}
	for user, want := range expect {
		response := f.do(req{method: "GET", path: "/v1/services", user: user})
		var got []struct {
			ID                        string   `json:"id"`
			RequestableEnvironmentIDs []string `json:"requestable_environment_ids"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || response.Code != 200 {
			t.Fatalf("%s: %d %v", user, response.Code, err)
		}
		if len(got) != len(want) {
			t.Errorf("%s sees %v, want %v", user, got, want)
			continue
		}
		for index, id := range want {
			if got[index].ID != id {
				t.Errorf("%s sees %v, want %v", user, got, want)
			}
		}
	}
	// Requestable environments reflect grants, not roles.
	response := f.do(req{method: "GET", path: "/v1/services", user: userAdmin})
	mustContain(t, bodyString(response), `"requestable_environment_ids":[]`)
	response = f.do(req{method: "GET", path: "/v1/services", user: userDev})
	mustContain(t, bodyString(response), `"requestable_environment_ids":["env-dev"]`)
}

// listTeams reveals only teams the caller may see.
func TestTeamListingVisibility(t *testing.T) {
	f := newFixture(t)
	ids := func(user domain.UserID) string {
		response := f.do(req{method: "GET", path: "/v1/teams", user: user})
		if response.Code != 200 {
			t.Fatalf("%s: %d", user, response.Code)
		}
		return bodyString(response)
	}
	if got := ids(userAdmin); !strings.Contains(got, "team-a") || !strings.Contains(got, "team-b") {
		t.Errorf("admin: %s", got)
	}
	if got := ids(userDev); !strings.Contains(got, "team-a") || strings.Contains(got, "team-b") {
		t.Errorf("developer: %s", got)
	}
	if got := ids(userOutsider); got != "[]" {
		t.Errorf("outsider: %s", got)
	}
}

// Approval status and approvals do not reveal request existence to callers
// without a relationship to the service or environment.
func TestApprovalStatusDoesNotDiscloseExistence(t *testing.T) {
	f := newFixture(t)
	unknown := f.do(req{method: "GET", path: "/v1/deployment-requests/req-zzz/approval-status", user: userOutsider})
	hidden := f.do(req{method: "GET", path: "/v1/deployment-requests/req-b/approval-status", user: userOutsider})
	if unknown.Code != 404 || hidden.Code != 404 || bodyString(unknown) != bodyString(hidden) {
		t.Errorf("unknown=%d %q hidden=%d %q", unknown.Code, bodyString(unknown), hidden.Code, bodyString(hidden))
	}
	visible := f.do(req{method: "GET", path: "/v1/deployment-requests/req-prod/approval-status", user: userApprover})
	if visible.Code != 200 {
		t.Errorf("approver: %d %s", visible.Code, bodyString(visible))
	}
	// A request whose release belongs to another service is not served.
	f.repo.pendingRequests["req-mismatch"] = domain.DeploymentRequest{ID: "req-mismatch", ServiceID: "svc-a", EnvironmentID: "env-prod", ReleaseID: "rel-b", RequestedBy: userDev, CreatedAt: epoch}
	if got := f.do(req{method: "GET", path: "/v1/deployment-requests/req-mismatch/approval-status", user: userApprover}).Code; got != 404 {
		t.Errorf("release/service mismatch: %d", got)
	}
}

// Storage-reported denials and conflicts are surfaced with stable codes.
func TestStorageErrorsAreMappedWithoutLeakingDetails(t *testing.T) {
	cases := map[string]struct {
		err    error
		status int
		code   string
	}{
		"not found":     {domain.ErrNotFound, 404, "not_found"},
		"access denied": {domain.ErrAccessDenied, 403, "access_denied"},
		"last admin":    {domain.ErrLastAdmin, 409, "last_active_administrator"},
		"last owner":    {domain.ErrLastTeamOwner, 409, "last_active_team_owner"},
		"conflict":      {domain.ErrConflict, 409, "conflict"},
		"invitation":    {domain.ErrInvalidInvitation, 400, "invalid_invitation"},
		"internal":      {domainError(secretFailure), 500, "internal_error"},
	}
	for name, test := range cases {
		f := newFixture(t)
		f.repo.failWith = test.err
		response := f.do(req{method: "POST", path: "/v1/teams", user: userAdmin, body: `{"slug":"x","name":"X"}`})
		if response.Code != test.status || !strings.Contains(bodyString(response), test.code) {
			t.Errorf("%s: %d %s", name, response.Code, bodyString(response))
		}
		for _, secret := range []string{"hunter2", "10.9.8.7", "password"} {
			if strings.Contains(bodyString(response), secret) {
				t.Errorf("%s: response leaks %q", name, secret)
			}
		}
	}
}
