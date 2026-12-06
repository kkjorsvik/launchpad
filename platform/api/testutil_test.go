package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

// These tests exercise the HTTP layer only. The repository is an in-memory test
// double that records which methods the handlers call; it says nothing about
// PostgreSQL transaction or constraint behavior.

const testOrg domain.OrganizationID = "org-1"

// Users in the fixture world.
const (
	userAdmin    domain.UserID = "u-admin"    // organization admin, no environment grants
	userOwner    domain.UserID = "u-owner"    // team-a owner
	userDev      domain.UserID = "u-dev"      // team-a developer (team grant: request on env-dev)
	userViewer   domain.UserID = "u-viewer"   // team-a viewer
	userOtherDev domain.UserID = "u-otherdev" // team-b developer
	userOtherOwn domain.UserID = "u-otherown" // team-b owner
	userOutsider domain.UserID = "u-outsider" // organization member with no team
	userApprover domain.UserID = "u-approver" // organization member with a direct approve grant on env-prod
	userSuspend  domain.UserID = "u-suspended"
	userGhost    domain.UserID = "u-ghost" // authenticates, but has no platform record
)

var allUsers = []domain.UserID{userAdmin, userOwner, userDev, userViewer, userOtherDev, userOtherOwn, userOutsider, userApprover}

var epoch = time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)

// world builds trusted authorization snapshots. It always returns the same
// organization: team-a (svc-a, bound to env-dev and env-prod) and team-b
// (svc-b, bound to env-dev).
type world struct {
	suspendedMembership bool
	grants              []domain.EnvironmentGrant
}

func newWorld() *world {
	w := &world{}
	w.grants = []domain.EnvironmentGrant{
		{ID: "g-dev-request", OrganizationID: testOrg, EnvironmentID: "env-dev", Principal: domain.GrantPrincipal{Kind: domain.GrantPrincipalTeam, TeamID: "team-a"},
			Capability: domain.CapabilityRequestDeployment, GrantedBy: userAdmin, GrantedAt: epoch},
		{ID: "g-prod-approve", OrganizationID: testOrg, EnvironmentID: "env-prod", Principal: domain.GrantPrincipal{Kind: domain.GrantPrincipalUser, UserID: userApprover},
			Capability: domain.CapabilityApproveDeployment, GrantedBy: userAdmin, GrantedAt: epoch},
	}
	return w
}

func (w *world) snapshot(user domain.UserID) (domain.AuthorizationContext, bool) {
	orgRole := domain.OrganizationMember
	if user == userAdmin {
		orgRole = domain.OrganizationAdmin
	}
	known := user == userGhost
	for _, candidate := range append(append([]domain.UserID{}, allUsers...), userSuspend) {
		known = known || candidate == user
	}
	if !known || user == userGhost {
		return domain.AuthorizationContext{}, false
	}
	status := domain.UserActive
	if user == userSuspend {
		status = domain.UserSuspended
	}
	membershipStatus := domain.MembershipActive
	if w.suspendedMembership {
		membershipStatus = domain.MembershipSuspended
	}
	snapshot := domain.AuthorizationContext{
		User:         domain.User{ID: user, Status: status, CreatedAt: epoch},
		Organization: domain.Organization{ID: testOrg, Slug: "acme", Name: "Acme", Status: domain.OrganizationActive},
		OrganizationMemberships: []domain.OrganizationMembership{
			{ID: "om-" + domain.OrganizationMemberID(user), OrganizationID: testOrg, UserID: user, Role: orgRole, Status: membershipStatus}},
		Teams: []domain.Team{{ID: "team-a", OrganizationID: testOrg, Slug: "a", Name: "A"}, {ID: "team-b", OrganizationID: testOrg, Slug: "b", Name: "B"}},
		Services: []domain.Service{
			{ID: "svc-a", Revision: 1, OrganizationID: testOrg, OwningTeamID: "team-a", Slug: "svc-a", Name: "Service A"},
			{ID: "svc-b", Revision: 1, OrganizationID: testOrg, OwningTeamID: "team-b", Slug: "svc-b", Name: "Service B"}},
		Environments: []domain.Environment{
			{ID: "env-dev", OrganizationID: testOrg, Slug: "dev", Name: "Dev", ApprovalPolicy: domain.ApprovalNotRequired},
			{ID: "env-prod", OrganizationID: testOrg, Slug: "prod", Name: "Prod", ApprovalPolicy: domain.ApprovalRequiredByDifferentUser}},
		ServiceEnvironments: []domain.ServiceEnvironment{
			{ID: "se-1", ServiceID: "svc-a", EnvironmentID: "env-dev"},
			{ID: "se-2", ServiceID: "svc-a", EnvironmentID: "env-prod"},
			{ID: "se-3", ServiceID: "svc-b", EnvironmentID: "env-dev"}},
		EnvironmentGrants: w.grants,
	}
	team := func(id domain.TeamID, role domain.TeamRole) {
		snapshot.TeamMemberships = append(snapshot.TeamMemberships, domain.Membership{
			ID: domain.MembershipID("m-" + string(user) + "-" + string(id)), TeamID: id, UserID: user, Role: role, Status: domain.MembershipActive})
	}
	switch user {
	case userOwner:
		team("team-a", domain.TeamOwner)
	case userDev:
		team("team-a", domain.TeamDeveloper)
	case userViewer:
		team("team-a", domain.TeamViewer)
	case userOtherDev:
		team("team-b", domain.TeamDeveloper)
	case userOtherOwn:
		team("team-b", domain.TeamOwner)
	}
	return snapshot, true
}

type call struct {
	Method string
	Actor  domain.UserID
	Org    domain.OrganizationID
	Args   []any
}

// fakeRepo implements Repository, ManagementRepository and WorkerRepository.
type fakeRepo struct {
	mu    sync.Mutex
	world *world

	loads    int
	calls    []call
	failWith error // returned by every mutating/list method when set

	pendingRequests map[domain.DeploymentRequestID]domain.DeploymentRequest
	lastRequest     *domain.DeploymentRequest

	summaries      []domain.DeploymentRequestSummary
	mutateSnapshot func(*domain.AuthorizationContext)
	claim          func(workerID string) (domain.JobLease, error)
	heartbeatErr   error
	completeErr    error
	completeCalled int
}

func newFakeRepo() *fakeRepo {
	f := &fakeRepo{world: newWorld(), pendingRequests: map[domain.DeploymentRequestID]domain.DeploymentRequest{}}
	f.pendingRequests["req-prod"] = domain.DeploymentRequest{ID: "req-prod", ServiceID: "svc-a", EnvironmentID: "env-prod", ReleaseID: "rel-1",
		RequestedBy: userDev, IdempotencyKey: "k", CreatedAt: epoch}
	f.pendingRequests["req-b"] = domain.DeploymentRequest{ID: "req-b", ServiceID: "svc-b", EnvironmentID: "env-dev", ReleaseID: "rel-b",
		RequestedBy: userOtherDev, IdempotencyKey: "k", CreatedAt: epoch}
	return f
}

func (f *fakeRepo) record(method string, actor domain.UserID, org domain.OrganizationID, args ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{Method: method, Actor: actor, Org: org, Args: args})
	return f.failWith
}

// mutations returns every call except snapshot loads and read-only methods.
func (f *fakeRepo) mutations() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []call
	for _, c := range f.calls {
		if !strings.HasPrefix(c.Method, "List") && !strings.HasPrefix(c.Method, "Load") {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeRepo) allCalls() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

func (f *fakeRepo) loadCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loads
}

func (f *fakeRepo) LoadAuthorizationContext(_ context.Context, user domain.UserID, org domain.OrganizationID) (domain.AuthorizationContext, error) {
	f.mu.Lock()
	f.loads++
	f.mu.Unlock()
	if org != testOrg {
		return domain.AuthorizationContext{}, domain.ErrNotFound
	}
	snapshot, ok := f.world.snapshot(user)
	if !ok {
		return domain.AuthorizationContext{}, domain.ErrNotFound
	}
	if f.mutateSnapshot != nil {
		f.mutateSnapshot(&snapshot)
	}
	return snapshot, nil
}

func (f *fakeRepo) LoadDeploymentRequest(_ context.Context, id domain.DeploymentRequestID) (domain.DeploymentRequest, []domain.Approval, error) {
	if err := f.record("LoadDeploymentRequest", "", "", id); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.DeploymentRequest{}, nil, err
	}
	request, ok := f.pendingRequests[id]
	if !ok {
		return domain.DeploymentRequest{}, nil, domain.ErrNotFound
	}
	return request, nil, nil
}

func (f *fakeRepo) LoadRelease(_ context.Context, id domain.ReleaseID) (domain.Release, error) {
	f.record("LoadRelease", "", "", id)
	switch id {
	case "rel-1":
		return domain.Release{ID: "rel-1", ServiceID: "svc-a"}, nil
	case "rel-b":
		return domain.Release{ID: "rel-b", ServiceID: "svc-b"}, nil
	}
	return domain.Release{}, domain.ErrNotFound
}

func (f *fakeRepo) ListUsers(_ context.Context, actor domain.UserID, org domain.OrganizationID) ([]domain.OrganizationUser, error) {
	return nil, f.record("ListUsers", actor, org)
}

func (f *fakeRepo) ProvisionUser(_ context.Context, actor domain.UserID, org domain.OrganizationID, issuer, subject string, role domain.OrganizationRole) (domain.User, error) {
	return domain.User{ID: "u-new", Status: domain.UserActive, CreatedAt: epoch}, f.record("ProvisionUser", actor, org, issuer, subject, role)
}

func (f *fakeRepo) SetOrganizationMembership(_ context.Context, actor domain.UserID, org domain.OrganizationID, target domain.UserID, role domain.OrganizationRole, status domain.MembershipStatus) error {
	return f.record("SetOrganizationMembership", actor, org, target, role, status)
}

func (f *fakeRepo) SetUserStatus(_ context.Context, actor domain.UserID, org domain.OrganizationID, target domain.UserID, status domain.UserStatus) error {
	return f.record("SetUserStatus", actor, org, target, status)
}

func (f *fakeRepo) ListTeams(_ context.Context, actor domain.UserID, org domain.OrganizationID) ([]domain.Team, error) {
	err := f.record("ListTeams", actor, org)
	return []domain.Team{{ID: "team-a", Slug: "a", Name: "A"}, {ID: "team-b", Slug: "b", Name: "B"}}, err
}

func (f *fakeRepo) CreateTeam(_ context.Context, actor domain.UserID, org domain.OrganizationID, slug, name string) (domain.Team, error) {
	return domain.Team{ID: "team-new", Slug: slug, Name: name}, f.record("CreateTeam", actor, org, slug, name)
}

func (f *fakeRepo) ListTeamUsers(_ context.Context, actor domain.UserID, org domain.OrganizationID, team domain.TeamID) ([]domain.TeamUser, error) {
	return nil, f.record("ListTeamUsers", actor, org, team)
}

func (f *fakeRepo) SetTeamMembership(_ context.Context, actor domain.UserID, org domain.OrganizationID, team domain.TeamID, target domain.UserID, role domain.TeamRole, status domain.MembershipStatus) error {
	return f.record("SetTeamMembership", actor, org, team, target, role, status)
}

func (f *fakeRepo) ListProjects(_ context.Context, actor domain.UserID, org domain.OrganizationID) ([]domain.Project, error) {
	return nil, f.record("ListProjects", actor, org)
}

func (f *fakeRepo) CreateProject(_ context.Context, actor domain.UserID, org domain.OrganizationID, slug, name string) (domain.Project, error) {
	return domain.Project{ID: "proj-new", Slug: slug, Name: name}, f.record("CreateProject", actor, org, slug, name)
}

func (f *fakeRepo) CreateService(_ context.Context, actor domain.UserID, org domain.OrganizationID, team domain.TeamID, project *domain.ProjectID, envs []domain.EnvironmentID, slug, name string) (domain.Service, error) {
	return domain.Service{ID: "svc-new", Revision: 1, OwningTeamID: team, Slug: slug, Name: name}, f.record("CreateService", actor, org, team, project, envs, slug, name)
}

func (f *fakeRepo) ListServiceRepositories(_ context.Context, org domain.OrganizationID, service domain.ServiceID) ([]domain.ServiceRepository, error) {
	err := f.record("ListServiceRepositories", "", org, service)
	return []domain.ServiceRepository{{ID: "link-1", ServiceID: service, SourcePath: ".",
		Repository: domain.Repository{ID: "repo-1", CanonicalURL: "https://github.com/acme/app"}}}, err
}

func (f *fakeRepo) LinkServiceRepository(_ context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, url, path string) (domain.ServiceRepository, error) {
	return domain.ServiceRepository{ID: "link-new", ServiceID: service, SourcePath: path, LinkedAt: epoch,
		Repository: domain.Repository{ID: "repo-1", CanonicalURL: url}}, f.record("LinkServiceRepository", actor, org, service, url, path)
}

func (f *fakeRepo) UnlinkServiceRepository(_ context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, link domain.ServiceRepositoryID) error {
	return f.record("UnlinkServiceRepository", actor, org, service, link)
}

func (f *fakeRepo) RecordServiceRepositoryVerification(_ context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, link domain.ServiceRepositoryID, _ sourcecontrol.RepositoryVerification) (domain.ServiceRepository, error) {
	return domain.ServiceRepository{ID: link, ServiceID: service, LinkedAt: epoch}, f.record("RecordServiceRepositoryVerification", actor, org, service, link)
}

func (f *fakeRepo) ListServiceReleases(_ context.Context, org domain.OrganizationID, service domain.ServiceID) ([]domain.Release, error) {
	return nil, f.record("ListServiceReleases", "", org, service)
}

func (f *fakeRepo) CreateRelease(_ context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, commit string, sources []domain.ReleaseSourceRegistration, digest string) (domain.Release, error) {
	return domain.Release{ID: "rel-new", ServiceID: service, SourceCommit: commit, ImageDigest: digest, CreatedBy: actor, CreatedAt: epoch},
		f.record("CreateRelease", actor, org, service, commit, sources, digest)
}

func (f *fakeRepo) ListDeploymentRequests(_ context.Context, org domain.OrganizationID, service domain.ServiceID) ([]domain.DeploymentRequestSummary, error) {
	err := f.record("ListDeploymentRequests", "", org, service)
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.DeploymentRequestSummary
	if f.summaries != nil {
		return f.summaries, err
	}
	if f.lastRequest != nil {
		out = append(out, domain.DeploymentRequestSummary{Request: *f.lastRequest, Environment: domain.Environment{ID: f.lastRequest.EnvironmentID, ApprovalPolicy: domain.ApprovalNotRequired}})
	}
	return out, err
}

func (f *fakeRepo) CreateDeploymentRequest(_ context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, env domain.EnvironmentID, release domain.ReleaseID, key string) (domain.DeploymentRequest, bool, error) {
	request := domain.DeploymentRequest{ID: "req-new", ServiceID: service, EnvironmentID: env, ReleaseID: release, RequestedBy: actor, IdempotencyKey: key, CreatedAt: epoch}
	err := f.record("CreateDeploymentRequest", actor, org, service, env, release, key)
	f.mu.Lock()
	f.lastRequest = &request
	f.mu.Unlock()
	return request, true, err
}

func (f *fakeRepo) CreateApproval(_ context.Context, actor domain.UserID, org domain.OrganizationID, request domain.DeploymentRequestID, decision domain.ApprovalDecision) (domain.Approval, error) {
	return domain.Approval{ID: "appr-1", RequestID: request, Decision: decision, DecidedBy: actor, DecidedAt: epoch}, f.record("CreateApproval", actor, org, request, decision)
}

func (f *fakeRepo) ListEnvironments(_ context.Context, actor domain.UserID, org domain.OrganizationID) ([]domain.Environment, error) {
	return nil, f.record("ListEnvironments", actor, org)
}

func (f *fakeRepo) CreateEnvironment(_ context.Context, actor domain.UserID, org domain.OrganizationID, slug, name string, policy domain.DeploymentApprovalPolicy) (domain.Environment, error) {
	return domain.Environment{ID: "env-new", Slug: slug, Name: name, ApprovalPolicy: policy}, f.record("CreateEnvironment", actor, org, slug, name, policy)
}

func (f *fakeRepo) ListEnvironmentGrants(_ context.Context, actor domain.UserID, org domain.OrganizationID, env domain.EnvironmentID) ([]domain.EnvironmentGrant, error) {
	return nil, f.record("ListEnvironmentGrants", actor, org, env)
}

func (f *fakeRepo) CreateEnvironmentGrant(_ context.Context, actor domain.UserID, org domain.OrganizationID, env domain.EnvironmentID, principal domain.GrantPrincipal, capability domain.Capability) (domain.EnvironmentGrant, error) {
	return domain.EnvironmentGrant{ID: "grant-new", EnvironmentID: env, Principal: principal, Capability: capability, GrantedBy: actor, GrantedAt: epoch},
		f.record("CreateEnvironmentGrant", actor, org, env, principal, capability)
}

func (f *fakeRepo) RevokeEnvironmentGrant(_ context.Context, actor domain.UserID, org domain.OrganizationID, env domain.EnvironmentID, grant domain.EnvironmentGrantID) error {
	return f.record("RevokeEnvironmentGrant", actor, org, env, grant)
}

func (f *fakeRepo) ListInvitations(_ context.Context, actor domain.UserID, org domain.OrganizationID) ([]domain.Invitation, error) {
	return nil, f.record("ListInvitations", actor, org)
}

func (f *fakeRepo) CreateInvitation(_ context.Context, actor domain.UserID, org domain.OrganizationID, email string, role domain.OrganizationRole, team *domain.TeamID, teamRole *domain.TeamRole) (domain.Invitation, string, error) {
	return domain.Invitation{ID: "inv-new", Email: email, OrganizationRole: role, TeamID: team, TeamRole: teamRole, CreatedBy: actor, CreatedAt: epoch, ExpiresAt: epoch.Add(24 * time.Hour)},
		"one-time-acceptance-token", f.record("CreateInvitation", actor, org, email, role, team, teamRole)
}

func (f *fakeRepo) RevokeInvitation(_ context.Context, actor domain.UserID, org domain.OrganizationID, id domain.InvitationID) error {
	return f.record("RevokeInvitation", actor, org, id)
}

func (f *fakeRepo) AcceptInvitation(_ context.Context, org domain.OrganizationID, identity domain.VerifiedExternalIdentity, token string) (domain.User, error) {
	return domain.User{ID: "u-accepted", Status: domain.UserActive}, f.record("AcceptInvitation", "", org, identity, token)
}

func (f *fakeRepo) ClaimDeploymentJob(_ context.Context, org domain.OrganizationID, workerID string) (domain.JobLease, error) {
	if err := f.record("ClaimDeploymentJob", "", org, workerID); err != nil {
		return domain.JobLease{}, err
	}
	if f.claim != nil {
		return f.claim(workerID)
	}
	return domain.JobLease{}, domain.ErrNotFound
}

func (f *fakeRepo) HeartbeatDeploymentJob(_ context.Context, org domain.OrganizationID, job domain.JobID, workerID, token string) (time.Time, error) {
	if err := f.record("HeartbeatDeploymentJob", "", org, job, workerID, token); err != nil {
		return time.Time{}, err
	}
	return epoch.Add(time.Minute), f.heartbeatErr
}

func (f *fakeRepo) CompleteDeploymentJob(_ context.Context, org domain.OrganizationID, job domain.JobID, workerID, token string, outcome domain.JobOutcome, code string) (domain.Job, error) {
	if err := f.record("CompleteDeploymentJob", "", org, job, workerID, token, outcome, code); err != nil {
		return domain.Job{}, err
	}
	return domain.Job{ID: job, Status: domain.JobFailed}, f.completeErr
}

// fakeAuthenticator accepts "Bearer user:<id>". Anything else is rejected.
// "Bearer boom" simulates an identity-provider outage with a secret-bearing error.
type fakeAuthenticator struct{ issuer string }

const secretFailure = "dial tcp 10.9.8.7:5432: password authentication failed for user admin password=hunter2"

func (a fakeAuthenticator) Authenticate(_ context.Context, r *http.Request) (Principal, error) {
	header := r.Header.Get("Authorization")
	switch {
	case header == "Bearer boom":
		return Principal{}, errors.New(secretFailure)
	case strings.HasPrefix(header, "Bearer user:"):
		return Principal{UserID: domain.UserID(strings.TrimPrefix(header, "Bearer user:"))}, nil
	}
	return Principal{}, ErrUnauthenticated
}

func (a fakeAuthenticator) IdentityIssuer() string { return a.issuer }

const workerToken = "worker-token-0123456789abcdef0123456789abcdef"

type fixture struct {
	t       *testing.T
	repo    *fakeRepo
	handler http.Handler
	scm     *fakeVerifier
}

type fakeVerifier struct {
	mu           sync.Mutex
	repoCalls    int
	commitCalls  int
	commitErr    error
	repositoryEr error
}

func (v *fakeVerifier) VerifyRepository(context.Context, string, string) (sourcecontrol.RepositoryVerification, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.repoCalls++
	return sourcecontrol.RepositoryVerification{Provider: "github", ExternalID: "1", DefaultBranch: "main", VerifiedAt: epoch}, v.repositoryEr
}

func (v *fakeVerifier) VerifyCommit(context.Context, string, string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.commitCalls++
	return v.commitErr
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	repo := newFakeRepo()
	scm := &fakeVerifier{}
	workerAuth, err := NewStaticWorkerAuthenticator(workerToken)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewHandlerWithWorkerAndSourceControl(testOrg, repo, fakeAuthenticator{issuer: "https://issuer.test"}, workerAuth, scm)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, repo: repo, handler: handler, scm: scm}
}

type req struct {
	method, path string
	body         string
	user         domain.UserID
	header       map[string]string
}

func (f *fixture) do(r req) *httptest.ResponseRecorder {
	f.t.Helper()
	return serve(f.handler, r)
}

func serve(handler http.Handler, r req) *httptest.ResponseRecorder {
	var body io.Reader
	if r.body != "" {
		body = strings.NewReader(r.body)
	}
	request := httptest.NewRequest(r.method, r.path, body)
	if r.user != "" {
		request.Header.Set("Authorization", "Bearer user:"+string(r.user))
	}
	for key, value := range r.header {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func bodyString(recorder *httptest.ResponseRecorder) string {
	return strings.TrimSpace(recorder.Body.String())
}

func mustContain(t *testing.T, haystack, needle string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Fatalf("%q does not contain %q", haystack, needle)
	}
}

func bytesOf(s string) *bytes.Reader { return bytes.NewReader([]byte(s)) }
