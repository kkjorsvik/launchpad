//go:build integration

package postgres

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type lifecycleFixture struct {
	store          *Store
	ctx            context.Context
	organization   domain.OrganizationID
	admin          domain.User
	requester      domain.User
	approver       domain.User
	secondApprover domain.User
	noGrantUser    domain.User
	team           domain.Team
	service        domain.Service
	required       domain.Environment
	independent    domain.Environment
	notRequired    domain.Environment
	unbound        domain.Environment
	link           domain.ServiceRepository
	release        domain.Release
}

func newLifecycleFixture(t *testing.T) *lifecycleFixture {
	t.Helper()
	ctx := t.Context()
	store := integrationStore(t)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate lifecycle test schema: %v", err)
	}
	const organizationID = domain.OrganizationID("org_lifecycle")
	admin, err := store.BootstrapOrganization(ctx, organizationID, "lifecycle", "Lifecycle Tests", "https://issuer.example", "admin")
	if err != nil {
		t.Fatalf("bootstrap lifecycle organization: %v", err)
	}
	requester := provisionLifecycleUser(t, store, ctx, admin.ID, organizationID, "requester")
	approver := provisionLifecycleUser(t, store, ctx, admin.ID, organizationID, "approver")
	secondApprover := provisionLifecycleUser(t, store, ctx, admin.ID, organizationID, "second-approver")
	noGrantUser := provisionLifecycleUser(t, store, ctx, admin.ID, organizationID, "no-grant")
	team, err := store.CreateTeam(ctx, admin.ID, organizationID, "release-owners", "Release Owners")
	if err != nil {
		t.Fatalf("create lifecycle team: %v", err)
	}
	required, err := store.CreateEnvironment(ctx, admin.ID, organizationID, "required", "Required Approval", domain.ApprovalRequired)
	if err != nil {
		t.Fatalf("create approval-required environment: %v", err)
	}
	independent, err := store.CreateEnvironment(ctx, admin.ID, organizationID, "independent", "Independent Approval", domain.ApprovalRequiredByDifferentUser)
	if err != nil {
		t.Fatalf("create independent-approval environment: %v", err)
	}
	notRequired, err := store.CreateEnvironment(ctx, admin.ID, organizationID, "automatic", "No Approval", domain.ApprovalNotRequired)
	if err != nil {
		t.Fatalf("create no-approval environment: %v", err)
	}
	unbound, err := store.CreateEnvironment(ctx, admin.ID, organizationID, "unbound", "Unbound", domain.ApprovalNotRequired)
	if err != nil {
		t.Fatalf("create unbound environment: %v", err)
	}
	service, err := store.CreateService(ctx, admin.ID, organizationID, team.ID, nil,
		[]domain.EnvironmentID{required.ID, independent.ID, notRequired.ID}, "catalog", "Catalog")
	if err != nil {
		t.Fatalf("create lifecycle service: %v", err)
	}
	link, err := store.LinkServiceRepository(ctx, admin.ID, organizationID, service.ID, "https://github.com/example/catalog", "services/catalog")
	if err != nil {
		t.Fatalf("link lifecycle source repository: %v", err)
	}
	release, err := store.CreateRelease(ctx, admin.ID, organizationID, service.ID, "",
		[]domain.ReleaseSourceRegistration{{ServiceRepositoryID: link.ID, Commit: strings.Repeat("a", 40)}}, "sha256:"+strings.Repeat("b", 64))
	if err != nil {
		t.Fatalf("create lifecycle release: %v", err)
	}
	f := &lifecycleFixture{store: store, ctx: ctx, organization: organizationID, admin: admin, requester: requester,
		approver: approver, secondApprover: secondApprover, noGrantUser: noGrantUser, team: team, service: service,
		required: required, independent: independent, notRequired: notRequired, unbound: unbound, link: link, release: release}
	grantLifecycle(t, f, requester.ID, required.ID, domain.CapabilityRequestDeployment)
	grantLifecycle(t, f, requester.ID, independent.ID, domain.CapabilityRequestDeployment)
	grantLifecycle(t, f, requester.ID, independent.ID, domain.CapabilityApproveDeployment)
	grantLifecycle(t, f, requester.ID, notRequired.ID, domain.CapabilityRequestDeployment)
	for _, user := range []domain.User{approver, secondApprover} {
		grantLifecycle(t, f, user.ID, required.ID, domain.CapabilityApproveDeployment)
		grantLifecycle(t, f, user.ID, independent.ID, domain.CapabilityApproveDeployment)
	}
	return f
}

func provisionLifecycleUser(t *testing.T, store *Store, ctx context.Context, adminID domain.UserID, organizationID domain.OrganizationID, subject string) domain.User {
	t.Helper()
	user, err := store.ProvisionUser(ctx, adminID, organizationID, "https://issuer.example", subject, domain.OrganizationMember)
	if err != nil {
		t.Fatalf("provision %s: %v", subject, err)
	}
	return user
}

func grantLifecycle(t *testing.T, fixture *lifecycleFixture, userID domain.UserID, environmentID domain.EnvironmentID, capability domain.Capability) domain.EnvironmentGrant {
	t.Helper()
	grant, err := fixture.store.CreateEnvironmentGrant(fixture.ctx, fixture.admin.ID, fixture.organization, environmentID,
		domain.GrantPrincipal{Kind: domain.GrantPrincipalUser, UserID: userID}, capability)
	if err != nil {
		t.Fatalf("grant %s on %s to %s: %v", capability, environmentID, userID, err)
	}
	return grant
}

func createLifecycleRequest(t *testing.T, f *lifecycleFixture, actor domain.UserID, environmentID domain.EnvironmentID, releaseID domain.ReleaseID, key string) domain.DeploymentRequest {
	t.Helper()
	request, created, err := f.store.CreateDeploymentRequest(f.ctx, actor, f.organization, f.service.ID, environmentID, releaseID, key)
	if err != nil || !created {
		t.Fatalf("create deployment request: created=%v err=%v", created, err)
	}
	return request
}

func auditActionCount(t *testing.T, f *lifecycleFixture, action string) int {
	t.Helper()
	var count int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1 AND action=$2`, f.organization, action).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestReleasePersistenceIdentitySourcesAndRollback(t *testing.T) {
	f := newLifecycleFixture(t)
	release, err := f.store.LoadRelease(f.ctx, f.release.ID)
	if err != nil {
		t.Fatalf("load source release: %v", err)
	}
	if release.ServiceID != f.service.ID || release.SourceCommit != strings.Repeat("a", 40) || len(release.Sources) != 1 {
		t.Fatalf("loaded release identity/sources = %+v", release)
	}
	if auditActionCount(t, f, "release.create") != 1 {
		t.Fatalf("successful release audit count=%d, want 1", auditActionCount(t, f, "release.create"))
	}
	source := release.Sources[0]
	if source.ServiceRepositoryID != f.link.ID || source.RepositoryID != f.link.Repository.ID ||
		source.RepositoryURL != f.link.Repository.CanonicalURL || source.SourcePath != f.link.SourcePath || source.Commit != strings.Repeat("a", 40) {
		t.Fatalf("release source snapshot = %+v", source)
	}
	if _, err := f.store.CreateRelease(f.ctx, f.admin.ID, f.organization, f.service.ID, "",
		[]domain.ReleaseSourceRegistration{{ServiceRepositoryID: f.link.ID, Commit: strings.Repeat("a", 40)}}, "sha256:"+strings.Repeat("b", 64)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate immutable release identity error=%v, want conflict", err)
	}
	if _, err := f.store.CreateRelease(f.ctx, f.admin.ID, f.organization, f.service.ID, strings.Repeat("a", 40), nil, "sha256:"+strings.Repeat("c", 64)); !errors.Is(err, domain.ErrInvalidReleaseSources) {
		t.Fatalf("legacy commit with linked source error=%v, want invalid sources", err)
	}
	for name, registrations := range map[string][]domain.ReleaseSourceRegistration{
		"missing source": nil,
		"unknown link":   {{ServiceRepositoryID: "not-a-link", Commit: strings.Repeat("c", 40)}},
		"duplicate link": {
			{ServiceRepositoryID: f.link.ID, Commit: strings.Repeat("c", 40)},
			{ServiceRepositoryID: f.link.ID, Commit: strings.Repeat("d", 40)},
		},
		"invalid revision": {{ServiceRepositoryID: f.link.ID, Commit: "abc123"}},
	} {
		t.Run(name, func(t *testing.T) {
			sourceCommit := ""
			if name == "missing source" {
				sourceCommit = strings.Repeat("e", 40)
			}
			_, err := f.store.CreateRelease(f.ctx, f.admin.ID, f.organization, f.service.ID, sourceCommit, registrations, "sha256:"+strings.Repeat("c", 64))
			if !errors.Is(err, domain.ErrInvalidReleaseSources) {
				t.Fatalf("CreateRelease error=%v, want invalid sources", err)
			}
		})
	}
	before := auditActionCount(t, f, "release.create")
	if _, err := f.store.pool.Exec(f.ctx, `CREATE FUNCTION reject_release_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='release.create' THEN RAISE EXCEPTION 'test release audit failure'; END IF; RETURN NEW; END; $$;
		CREATE TRIGGER reject_release_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION reject_release_audit()`); err != nil {
		t.Fatal(err)
	}
	_, err = f.store.CreateRelease(f.ctx, f.admin.ID, f.organization, f.service.ID, "",
		[]domain.ReleaseSourceRegistration{{ServiceRepositoryID: f.link.ID, Commit: strings.Repeat("c", 40)}}, "sha256:"+strings.Repeat("c", 64))
	if err == nil {
		t.Fatal("release succeeded when audit insertion failed")
	}
	var partialReleases, partialSources int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM releases WHERE organization_id=$1 AND image_digest=$2`, f.organization, "sha256:"+strings.Repeat("c", 64)).Scan(&partialReleases); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM release_sources rs JOIN releases r ON r.id=rs.release_id WHERE r.organization_id=$1 AND r.image_digest=$2`, f.organization, "sha256:"+strings.Repeat("c", 64)).Scan(&partialSources); err != nil {
		t.Fatal(err)
	}
	if partialReleases != 0 || partialSources != 0 || auditActionCount(t, f, "release.create") != before {
		t.Fatalf("failed release transaction left releases=%d sources=%d audit=%d before=%d", partialReleases, partialSources, auditActionCount(t, f, "release.create"), before)
	}
	if err := f.store.UnlinkServiceRepository(f.ctx, f.admin.ID, f.organization, f.service.ID, f.link.ID); err != nil {
		t.Fatalf("unlink repository after release creation: %v", err)
	}
	afterUnlink, err := f.store.LoadRelease(f.ctx, f.release.ID)
	if err != nil || len(afterUnlink.Sources) != 1 || afterUnlink.Sources[0].ServiceRepositoryID != f.link.ID || afterUnlink.Sources[0].SourcePath != f.link.SourcePath {
		t.Fatalf("release source snapshot after unlink=%+v err=%v", afterUnlink.Sources, err)
	}
}

func TestDeploymentRequestAuthorizationBindingAndQueueStates(t *testing.T) {
	f := newLifecycleFixture(t)
	if _, _, err := f.store.CreateDeploymentRequest(f.ctx, f.noGrantUser.ID, f.organization, f.service.ID, f.required.ID, f.release.ID, "unauthorized"); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("request without grant error=%v, want access denied", err)
	}
	if _, _, err := f.store.CreateDeploymentRequest(f.ctx, f.requester.ID, f.organization, f.service.ID, f.unbound.ID, f.release.ID, "unbound"); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("request to unbound environment error=%v, want access denied", err)
	}
	otherService, err := f.store.CreateService(f.ctx, f.admin.ID, f.organization, f.team.ID, nil, nil, "other-service", "Other Service")
	if err != nil {
		t.Fatalf("create other service: %v", err)
	}
	otherRelease, err := f.store.CreateRelease(f.ctx, f.admin.ID, f.organization, otherService.ID, strings.Repeat("f", 40), nil, "sha256:"+strings.Repeat("f", 64))
	if err != nil {
		t.Fatalf("create other service release: %v", err)
	}
	if _, _, err := f.store.CreateDeploymentRequest(f.ctx, f.requester.ID, f.organization, f.service.ID, f.required.ID, otherRelease.ID, "wrong-service-release"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("request using another service's release error=%v, want not found", err)
	}
	request := createLifecycleRequest(t, f, f.requester.ID, f.required.ID, f.release.ID, "approval-required")
	automatic := createLifecycleRequest(t, f, f.requester.ID, f.notRequired.ID, f.release.ID, "approval-not-required")
	var requestJobCount, automaticJobCount int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE organization_id=$1 AND request_id=$2`, f.organization, request.ID).Scan(&requestJobCount); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE organization_id=$1 AND request_id=$2 AND status='queued' AND attempt_count=0`, f.organization, automatic.ID).Scan(&automaticJobCount); err != nil {
		t.Fatal(err)
	}
	if requestJobCount != 0 || automaticJobCount != 1 {
		t.Fatalf("request jobs required=%d automatic queued=%d, want 0 and 1", requestJobCount, automaticJobCount)
	}
	var requestAudit, queuedAudit int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1 AND action='deployment.request.create' AND target_id=$2`, f.organization, request.ID).Scan(&requestAudit); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1 AND action='deployment.job.queued' AND target_id=(SELECT id FROM jobs WHERE request_id=$2)`, f.organization, automatic.ID).Scan(&queuedAudit); err != nil {
		t.Fatal(err)
	}
	if requestAudit != 1 || queuedAudit != 1 {
		t.Fatalf("request/job audit counts=%d/%d, want 1/1", requestAudit, queuedAudit)
	}
	if _, created, err := f.store.CreateDeploymentRequest(f.ctx, f.requester.ID, f.organization, f.service.ID, f.notRequired.ID, f.release.ID, "approval-not-required"); err != nil || created {
		t.Fatalf("idempotent request create=%v err=%v, want existing request", created, err)
	}
	if _, _, err := f.store.CreateDeploymentRequest(f.ctx, f.requester.ID, f.organization, f.service.ID, f.required.ID, f.release.ID, "approval-not-required"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("idempotency key payload conflict error=%v, want conflict", err)
	}
	if err := f.store.SetUserStatus(f.ctx, f.admin.ID, f.organization, f.requester.ID, domain.UserSuspended); err != nil {
		t.Fatalf("suspend requester: %v", err)
	}
	if _, _, err := f.store.CreateDeploymentRequest(f.ctx, f.requester.ID, f.organization, f.service.ID, f.required.ID, f.release.ID, "suspended"); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("suspended requester error=%v, want access denied", err)
	}
	if _, err := f.store.ClaimDeploymentJob(f.ctx, f.organization, "worker-suspended"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("claim by suspended requester error=%v, want no eligible job", err)
	}
}

func TestRevokedGrantAndCrossOrganizationResourcesAreDenied(t *testing.T) {
	f := newLifecycleFixture(t)
	request := createLifecycleRequest(t, f, f.requester.ID, f.notRequired.ID, f.release.ID, "revoke-before-claim")
	grant, err := f.store.ListEnvironmentGrants(f.ctx, f.admin.ID, f.organization, f.notRequired.ID)
	if err != nil {
		t.Fatal(err)
	}
	var requestGrant domain.EnvironmentGrantID
	for _, item := range grant {
		if item.Principal.UserID == f.requester.ID && item.Capability == domain.CapabilityRequestDeployment {
			requestGrant = item.ID
		}
	}
	if requestGrant == "" {
		t.Fatal("request grant fixture not found")
	}
	if err := f.store.RevokeEnvironmentGrant(f.ctx, f.admin.ID, f.organization, f.notRequired.ID, requestGrant); err != nil {
		t.Fatalf("revoke request grant: %v", err)
	}
	if _, err := f.store.ClaimDeploymentJob(f.ctx, f.organization, "worker-revoked"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("claim after grant revocation error=%v, want no eligible job", err)
	}
	var stillQueued, attemptRows int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE request_id=$1 AND status='queued'`, request.ID).Scan(&stillQueued); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM deployments WHERE request_id=$1`, request.ID).Scan(&attemptRows); err != nil {
		t.Fatal(err)
	}
	if stillQueued != 1 || attemptRows != 0 {
		t.Fatalf("revoked queued job state queued=%d attempts=%d", stillQueued, attemptRows)
	}
	serviceOther, environmentOther, releaseOther := seedOtherOrganization(t, f)
	if _, err := f.store.CreateRelease(f.ctx, f.admin.ID, f.organization, serviceOther, strings.Repeat("c", 40), nil, "sha256:"+strings.Repeat("c", 64)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("create release for other organization service error=%v, want not found", err)
	}
	if _, _, err := f.store.CreateDeploymentRequest(f.ctx, f.requester.ID, f.organization, serviceOther, environmentOther, releaseOther, "cross-service"); !errors.Is(err, domain.ErrAccessDenied) && !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-organization request error=%v, want denial/not found", err)
	}
	if _, _, err := f.store.CreateDeploymentRequest(f.ctx, f.requester.ID, f.organization, f.service.ID, environmentOther, f.release.ID, "cross-env"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-organization environment error=%v, want not found", err)
	}
}

func seedOtherOrganization(t *testing.T, f *lifecycleFixture) (domain.ServiceID, domain.EnvironmentID, domain.ReleaseID) {
	t.Helper()
	statements := []string{
		`INSERT INTO organizations(id, slug, name, status, created_at) VALUES ('org_other','other','Other','active',now())`,
		`INSERT INTO users(id, identity_issuer, identity_subject, status, created_at) VALUES ('user_other','https://issuer.example','other-user','active',now())`,
		`INSERT INTO organization_memberships(id, organization_id, user_id, role, status, created_at) VALUES ('orgm_other','org_other','user_other','admin','active',now())`,
		`INSERT INTO teams(id, organization_id, slug, name, created_at) VALUES ('team_other','org_other','other-team','Other Team',now())`,
		`INSERT INTO environments(id, organization_id, slug, name, approval_policy, created_at) VALUES ('env_other','org_other','other-env','Other Environment','not_required',now())`,
		`INSERT INTO services(id, organization_id, owning_team_id, project_id, slug, name, created_at) VALUES ('service_other','org_other','team_other',NULL,'other-service','Other Service',now())`,
		`INSERT INTO service_environments(id, organization_id, service_id, environment_id, created_at) VALUES ('binding_other','org_other','service_other','env_other',now())`,
		`INSERT INTO releases(id, organization_id, service_id, source_commit, image_digest, created_by, created_at) VALUES ('release_other','org_other','service_other',$1,$2,'user_other',now())`,
	}
	for _, statement := range statements {
		if statement == statements[len(statements)-1] {
			if _, err := f.store.pool.Exec(f.ctx, statement, strings.Repeat("e", 40), "sha256:"+strings.Repeat("e", 64)); err != nil {
				t.Fatalf("seed other-organization release: %v", err)
			}
			continue
		}
		if _, err := f.store.pool.Exec(f.ctx, statement); err != nil {
			t.Fatalf("seed other-organization records: %v", err)
		}
	}
	return "service_other", "env_other", "release_other"
}

func TestApprovalAuthorizationDecisionsAndRollback(t *testing.T) {
	f := newLifecycleFixture(t)
	required := createLifecycleRequest(t, f, f.requester.ID, f.required.ID, f.release.ID, "approval-main")
	if _, err := f.store.CreateApproval(f.ctx, f.noGrantUser.ID, f.organization, required.ID, domain.ApprovalApproved); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("approval without grant error=%v, want access denied", err)
	}
	independent := createLifecycleRequest(t, f, f.requester.ID, f.independent.ID, f.release.ID, "approval-independent")
	if _, err := f.store.CreateApproval(f.ctx, f.requester.ID, f.organization, independent.ID, domain.ApprovalApproved); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("self-approval with explicit grant error=%v, want access denied", err)
	}
	if err := f.store.SetUserStatus(f.ctx, f.admin.ID, f.organization, f.approver.ID, domain.UserSuspended); err != nil {
		t.Fatalf("suspend approver: %v", err)
	}
	if _, err := f.store.CreateApproval(f.ctx, f.approver.ID, f.organization, required.ID, domain.ApprovalApproved); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("approval by suspended user error=%v, want access denied", err)
	}
	if err := f.store.SetUserStatus(f.ctx, f.admin.ID, f.organization, f.approver.ID, domain.UserActive); err != nil {
		t.Fatalf("reactivate approver: %v", err)
	}
	approved, err := f.store.CreateApproval(f.ctx, f.approver.ID, f.organization, required.ID, domain.ApprovalApproved)
	if err != nil {
		t.Fatalf("approve required request: %v", err)
	}
	if approved.Decision != domain.ApprovalApproved {
		t.Fatalf("approval decision=%s, want approved", approved.Decision)
	}
	if _, err := f.store.CreateApproval(f.ctx, f.secondApprover.ID, f.organization, required.ID, domain.ApprovalRejected); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate approval decision error=%v, want conflict", err)
	}
	var approvals, jobs int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM approvals WHERE organization_id=$1 AND request_id=$2`, f.organization, required.ID).Scan(&approvals); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE organization_id=$1 AND request_id=$2 AND status='queued'`, f.organization, required.ID).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if approvals != 1 || jobs != 1 {
		t.Fatalf("approved request rows approvals=%d queued jobs=%d, want 1/1", approvals, jobs)
	}
	if _, err := f.store.CreateApproval(f.ctx, f.secondApprover.ID, f.organization, independent.ID, domain.ApprovalApproved); err != nil {
		t.Fatalf("independent approver should be able to approve: %v", err)
	}
	rejectedRequest := createLifecycleRequest(t, f, f.requester.ID, f.required.ID, f.release.ID, "approval-rejected")
	if _, err := f.store.CreateApproval(f.ctx, f.approver.ID, f.organization, rejectedRequest.ID, domain.ApprovalRejected); err != nil {
		t.Fatalf("reject request: %v", err)
	}
	if _, err := f.store.CreateApproval(f.ctx, f.secondApprover.ID, f.organization, rejectedRequest.ID, domain.ApprovalApproved); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("approve rejected request error=%v, want conflict", err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE organization_id=$1 AND request_id=$2`, f.organization, rejectedRequest.ID).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if jobs != 0 || auditActionCount(t, f, "deployment.approval.reject") != 1 {
		t.Fatalf("rejected request jobs=%d rejection audits=%d", jobs, auditActionCount(t, f, "deployment.approval.reject"))
	}
	automatic := createLifecycleRequest(t, f, f.requester.ID, f.notRequired.ID, f.release.ID, "approval-not-allowed")
	if _, err := f.store.CreateApproval(f.ctx, f.approver.ID, f.organization, automatic.ID, domain.ApprovalApproved); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("approval on no-approval policy error=%v, want conflict", err)
	}
	failedRequest := createLifecycleRequest(t, f, f.requester.ID, f.required.ID, f.release.ID, "approval-rollback")
	if _, err := f.store.pool.Exec(f.ctx, `CREATE FUNCTION reject_job_queue_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='deployment.job.queued' THEN RAISE EXCEPTION 'test queued job audit failure'; END IF; RETURN NEW; END; $$;
		CREATE TRIGGER reject_job_queue_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION reject_job_queue_audit()`); err != nil {
		t.Fatal(err)
	}
	_, err = f.store.CreateApproval(f.ctx, f.approver.ID, f.organization, failedRequest.ID, domain.ApprovalApproved)
	if err == nil {
		t.Fatal("approval succeeded when queued-job audit failed")
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM approvals WHERE organization_id=$1 AND request_id=$2`, f.organization, failedRequest.ID).Scan(&approvals); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE organization_id=$1 AND request_id=$2`, f.organization, failedRequest.ID).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if approvals != 0 || jobs != 0 || auditActionCount(t, f, "deployment.approval.approve") != 2 {
		t.Fatalf("failed approval left approvals=%d jobs=%d approval audits=%d", approvals, jobs, auditActionCount(t, f, "deployment.approval.approve"))
	}
}

func TestFailedDeploymentRequestTransactionRollsBackRequestAndJob(t *testing.T) {
	f := newLifecycleFixture(t)
	before := auditActionCount(t, f, "deployment.job.queued") + auditActionCount(t, f, "deployment.request.create")
	var requestsBefore, jobsBefore int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM deployment_requests WHERE organization_id=$1`, f.organization).Scan(&requestsBefore); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE organization_id=$1`, f.organization).Scan(&jobsBefore); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.pool.Exec(f.ctx, `CREATE FUNCTION reject_request_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='deployment.request.create' THEN RAISE EXCEPTION 'test request audit failure'; END IF; RETURN NEW; END; $$;
		CREATE TRIGGER reject_request_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION reject_request_audit()`); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.store.CreateDeploymentRequest(f.ctx, f.requester.ID, f.organization, f.service.ID, f.notRequired.ID, f.release.ID, "request-rollback")
	if err == nil {
		t.Fatal("deployment request succeeded when request audit failed")
	}
	var requests, jobs int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM deployment_requests WHERE organization_id=$1 AND idempotency_key='request-rollback'`, f.organization).Scan(&requests); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE organization_id=$1`, f.organization).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	after := auditActionCount(t, f, "deployment.job.queued") + auditActionCount(t, f, "deployment.request.create")
	if requests != requestsBefore || jobs != jobsBefore || after != before {
		t.Fatalf("failed request transaction left requests=%d jobs=%d audit count=%d (before %d/%d/%d)", requests, jobs, after, requestsBefore, jobsBefore, before)
	}
}

func TestConcurrentApprovalsAndClaimsAreExclusive(t *testing.T) {
	f := newLifecycleFixture(t)
	request := createLifecycleRequest(t, f, f.requester.ID, f.required.ID, f.release.ID, "concurrent-approval")
	secondStore := siblingStore(t, f.store)
	start := make(chan struct{})
	type approvalResult struct {
		actor domain.UserID
		item  domain.Approval
		err   error
	}
	approvalResults := make(chan approvalResult, 2)
	var group sync.WaitGroup
	for index, item := range []struct {
		store *Store
		user  domain.User
	}{{f.store, f.approver}, {secondStore, f.secondApprover}} {
		group.Add(1)
		go func(index int, store *Store, user domain.User) {
			defer group.Done()
			<-start
			approval, err := store.CreateApproval(f.ctx, user.ID, f.organization, request.ID, domain.ApprovalApproved)
			approvalResults <- approvalResult{actor: user.ID, item: approval, err: err}
		}(index, item.store, item.user)
	}
	close(start)
	group.Wait()
	close(approvalResults)
	var approvalsSucceeded, approvalsConflicted int
	for result := range approvalResults {
		if result.err == nil {
			approvalsSucceeded++
		} else if errors.Is(result.err, domain.ErrConflict) {
			approvalsConflicted++
		} else {
			t.Fatalf("concurrent approval returned unexpected error: %v", result.err)
		}
	}
	if approvalsSucceeded != 1 || approvalsConflicted != 1 {
		t.Fatalf("concurrent approvals succeeded=%d conflicted=%d, want 1/1", approvalsSucceeded, approvalsConflicted)
	}
	var approvalRows, jobRows int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM approvals WHERE organization_id=$1 AND request_id=$2 AND decision='approved'`, f.organization, request.ID).Scan(&approvalRows); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE organization_id=$1 AND request_id=$2`, f.organization, request.ID).Scan(&jobRows); err != nil {
		t.Fatal(err)
	}
	if approvalRows != 1 || jobRows != 1 || auditActionCount(t, f, "deployment.approval.approve") != 1 || auditActionCount(t, f, "deployment.job.queued") != 1 {
		t.Fatalf("concurrent approval consistency: approvals=%d jobs=%d approval audits=%d queued audits=%d", approvalRows, jobRows,
			auditActionCount(t, f, "deployment.approval.approve"), auditActionCount(t, f, "deployment.job.queued"))
	}

	start = make(chan struct{})
	type claimResult struct {
		worker string
		lease  domain.JobLease
		err    error
	}
	claimResults := make(chan claimResult, 2)
	for index, item := range []struct {
		store  *Store
		worker string
	}{{f.store, "claim-worker-a"}, {secondStore, "claim-worker-b"}} {
		group.Add(1)
		go func(index int, store *Store, worker string) {
			defer group.Done()
			<-start
			lease, err := store.ClaimDeploymentJob(f.ctx, f.organization, worker)
			claimResults <- claimResult{worker: worker, lease: lease, err: err}
		}(index, item.store, item.worker)
	}
	close(start)
	group.Wait()
	close(claimResults)
	var winningLease domain.JobLease
	var claimsSucceeded, claimsEmpty int
	for result := range claimResults {
		if result.err == nil {
			claimsSucceeded++
			winningLease = result.lease
		} else if errors.Is(result.err, domain.ErrNotFound) {
			claimsEmpty++
		} else {
			t.Fatalf("concurrent claim returned unexpected error: %v", result.err)
		}
	}
	if claimsSucceeded != 1 || claimsEmpty != 1 || winningLease.Job.AttemptCount != 1 || winningLease.LeaseToken == "" {
		t.Fatalf("concurrent claims succeeded=%d empty=%d winning lease=%+v", claimsSucceeded, claimsEmpty, winningLease)
	}
	if auditActionCount(t, f, "deployment.job.claim") != 1 {
		t.Fatalf("successful claim audit count=%d, want 1", auditActionCount(t, f, "deployment.job.claim"))
	}
	if _, err := f.store.HeartbeatDeploymentJob(f.ctx, f.organization, winningLease.Job.ID, "wrong-worker", winningLease.LeaseToken); !errors.Is(err, domain.ErrJobLeaseLost) {
		t.Fatalf("heartbeat by wrong worker error=%v, want lease lost", err)
	}
	if _, err := f.store.HeartbeatDeploymentJob(f.ctx, f.organization, winningLease.Job.ID, "claim-worker-a", "not-a-token"); !errors.Is(err, domain.ErrJobLeaseLost) {
		t.Fatalf("heartbeat with invalid token error=%v, want lease lost", err)
	}
	winningWorker := "claim-worker-a"
	if winningLease.Job.AttemptCount == 1 {
		var owner string
		if err := f.store.pool.QueryRow(f.ctx, `SELECT lease_owner FROM jobs WHERE id=$1`, winningLease.Job.ID).Scan(&owner); err != nil {
			t.Fatal(err)
		}
		winningWorker = owner
	}
	if expires, err := f.store.HeartbeatDeploymentJob(f.ctx, f.organization, winningLease.Job.ID, winningWorker, winningLease.LeaseToken); err != nil || !expires.After(time.Now()) {
		t.Fatalf("valid heartbeat expiry=%v err=%v", expires, err)
	}
	if _, err := f.store.CompleteDeploymentJob(f.ctx, f.organization, winningLease.Job.ID, winningWorker, winningLease.LeaseToken,
		domain.JobOutcomeSucceeded, ""); err != nil {
		t.Fatalf("complete exclusive claim: %v", err)
	}
	if _, err := f.store.CompleteDeploymentJob(f.ctx, f.organization, winningLease.Job.ID, winningWorker, winningLease.LeaseToken,
		domain.JobOutcomeSucceeded, ""); !errors.Is(err, domain.ErrJobLeaseLost) {
		t.Fatalf("duplicate completion error=%v, want lease lost", err)
	}
	if auditActionCount(t, f, "deployment.job.succeeded") != 1 {
		t.Fatalf("successful completion audit count=%d, want 1", auditActionCount(t, f, "deployment.job.succeeded"))
	}
}

func TestClaimRechecksApprovalAuthorizationAndLeaseExpiryRecovery(t *testing.T) {
	f := newLifecycleFixture(t)
	request := createLifecycleRequest(t, f, f.requester.ID, f.required.ID, f.release.ID, "approval-recheck")
	if _, err := f.store.CreateApproval(f.ctx, f.approver.ID, f.organization, request.ID, domain.ApprovalApproved); err != nil {
		t.Fatalf("approve request: %v", err)
	}
	grants, err := f.store.ListEnvironmentGrants(f.ctx, f.admin.ID, f.organization, f.required.ID)
	if err != nil {
		t.Fatal(err)
	}
	var approverGrant domain.EnvironmentGrantID
	for _, grant := range grants {
		if grant.Principal.UserID == f.approver.ID && grant.Capability == domain.CapabilityApproveDeployment {
			approverGrant = grant.ID
		}
	}
	if approverGrant == "" {
		t.Fatal("approver grant fixture not found")
	}
	if err := f.store.RevokeEnvironmentGrant(f.ctx, f.admin.ID, f.organization, f.required.ID, approverGrant); err != nil {
		t.Fatalf("revoke approval grant after decision: %v", err)
	}
	if _, err := f.store.ClaimDeploymentJob(f.ctx, f.organization, "worker-after-revocation"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("claim with revoked approver grant error=%v, want no eligible job", err)
	}
	if _, err := f.store.CreateEnvironmentGrant(f.ctx, f.admin.ID, f.organization, f.required.ID,
		domain.GrantPrincipal{Kind: domain.GrantPrincipalUser, UserID: f.approver.ID}, domain.CapabilityApproveDeployment); err != nil {
		t.Fatalf("restore approval grant for lease test: %v", err)
	}
	leaseOne, err := f.store.ClaimDeploymentJob(f.ctx, f.organization, "lease-worker-one")
	if err != nil {
		t.Fatalf("first eligible claim: %v", err)
	}
	if _, err := f.store.pool.Exec(f.ctx, `UPDATE jobs SET lease_expires_at=clock_timestamp()-interval '1 second' WHERE id=$1`, leaseOne.Job.ID); err != nil {
		t.Fatal(err)
	}
	leaseTwo, err := f.store.ClaimDeploymentJob(f.ctx, f.organization, "lease-worker-two")
	if err != nil {
		t.Fatalf("claim after expired lease: %v", err)
	}
	if leaseTwo.Job.ID != leaseOne.Job.ID || leaseTwo.Job.AttemptCount != 2 || leaseTwo.LeaseToken == leaseOne.LeaseToken {
		t.Fatalf("reassigned lease one=%+v two=%+v", leaseOne, leaseTwo)
	}
	if _, err := f.store.HeartbeatDeploymentJob(f.ctx, f.organization, leaseOne.Job.ID, "lease-worker-one", leaseOne.LeaseToken); !errors.Is(err, domain.ErrJobLeaseLost) {
		t.Fatalf("expired worker heartbeat error=%v, want lease lost", err)
	}
	if _, err := f.store.CompleteDeploymentJob(f.ctx, f.organization, leaseOne.Job.ID, "lease-worker-one", leaseOne.LeaseToken,
		domain.JobOutcomeSucceeded, ""); !errors.Is(err, domain.ErrJobLeaseLost) {
		t.Fatalf("stale worker completion error=%v, want lease lost", err)
	}
	var expiredAttempts, activeAttempts int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM deployments WHERE job_id=$1 AND attempt=1 AND status='failed' AND outcome_code='worker_lease_expired' AND finished_at IS NOT NULL`, leaseOne.Job.ID).Scan(&expiredAttempts); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM deployments WHERE job_id=$1 AND attempt=2 AND status='running' AND finished_at IS NULL`, leaseOne.Job.ID).Scan(&activeAttempts); err != nil {
		t.Fatal(err)
	}
	if expiredAttempts != 1 || activeAttempts != 1 {
		t.Fatalf("lease recovery history expired=%d active=%d", expiredAttempts, activeAttempts)
	}
	if _, err := f.store.CompleteDeploymentJob(f.ctx, f.organization, leaseTwo.Job.ID, "lease-worker-two", leaseTwo.LeaseToken,
		domain.JobOutcomeRetry, ""); err != nil {
		t.Fatalf("record retryable attempt: %v", err)
	}
	var retryAt time.Time
	if err := f.store.pool.QueryRow(f.ctx, `SELECT available_at FROM jobs WHERE id=$1 AND status='retry_wait'`, leaseTwo.Job.ID).Scan(&retryAt); err != nil {
		t.Fatal(err)
	}
	if !retryAt.After(time.Now()) {
		t.Fatalf("retry availability %v should apply a backoff", retryAt)
	}
	if _, err := f.store.pool.Exec(f.ctx, `UPDATE jobs SET available_at=clock_timestamp()-interval '1 second' WHERE id=$1`, leaseTwo.Job.ID); err != nil {
		t.Fatal(err)
	}
	leaseThree, err := f.store.ClaimDeploymentJob(f.ctx, f.organization, "lease-worker-three")
	if err != nil || leaseThree.Job.AttemptCount != 3 {
		t.Fatalf("claim retry lease=%+v err=%v, want attempt 3", leaseThree, err)
	}
	if _, err := f.store.CompleteDeploymentJob(f.ctx, f.organization, leaseThree.Job.ID, "lease-worker-three", leaseThree.LeaseToken,
		domain.JobOutcomeSucceeded, ""); err != nil {
		t.Fatalf("complete recovered attempt: %v", err)
	}
	if _, err := f.store.CompleteDeploymentJob(f.ctx, f.organization, leaseThree.Job.ID, "lease-worker-three", leaseThree.LeaseToken,
		domain.JobOutcomeSucceeded, ""); !errors.Is(err, domain.ErrJobLeaseLost) {
		t.Fatalf("duplicate recovered completion error=%v, want lease lost", err)
	}
	var attempts int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM deployments WHERE job_id=$1`, leaseOne.Job.ID).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != 3 {
		t.Fatalf("attempt history has %d rows, want 3", attempts)
	}
}

func TestCompletionFailureRollsBackAttemptJobAndAudit(t *testing.T) {
	f := newLifecycleFixture(t)
	createLifecycleRequest(t, f, f.requester.ID, f.notRequired.ID, f.release.ID, "completion-rollback")
	lease, err := f.store.ClaimDeploymentJob(f.ctx, f.organization, "completion-worker")
	if err != nil {
		t.Fatalf("claim completion test job: %v", err)
	}
	beforeAudit := auditActionCount(t, f, "deployment.job.succeeded")
	if _, err := f.store.pool.Exec(f.ctx, `CREATE FUNCTION reject_attempt_finish() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF OLD.finished_at IS NULL AND NEW.finished_at IS NOT NULL THEN RAISE EXCEPTION 'test attempt completion failure'; END IF; RETURN NEW; END; $$;
		CREATE TRIGGER reject_attempt_finish BEFORE UPDATE ON deployments FOR EACH ROW EXECUTE FUNCTION reject_attempt_finish()`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CompleteDeploymentJob(f.ctx, f.organization, lease.Job.ID, "completion-worker", lease.LeaseToken, domain.JobOutcomeSucceeded, ""); err == nil {
		t.Fatal("completion succeeded when attempt persistence failed")
	}
	var jobStatus domain.JobStatus
	var leaseOwner string
	var activeAttempts, succeededAttempts int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT status, lease_owner FROM jobs WHERE id=$1`, lease.Job.ID).Scan(&jobStatus, &leaseOwner); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM deployments WHERE job_id=$1 AND status='running' AND finished_at IS NULL`, lease.Job.ID).Scan(&activeAttempts); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM deployments WHERE job_id=$1 AND status='succeeded'`, lease.Job.ID).Scan(&succeededAttempts); err != nil {
		t.Fatal(err)
	}
	if jobStatus != domain.JobRunning || leaseOwner != "completion-worker" || activeAttempts != 1 || succeededAttempts != 0 || auditActionCount(t, f, "deployment.job.succeeded") != beforeAudit {
		t.Fatalf("failed completion left job=%s owner=%s active=%d succeeded=%d audits=%d (before %d)", jobStatus, leaseOwner, activeAttempts, succeededAttempts,
			auditActionCount(t, f, "deployment.job.succeeded"), beforeAudit)
	}
	if _, err := f.store.pool.Exec(f.ctx, `DROP TRIGGER reject_attempt_finish ON deployments; DROP FUNCTION reject_attempt_finish()`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CompleteDeploymentJob(f.ctx, f.organization, lease.Job.ID, "completion-worker", lease.LeaseToken, domain.JobOutcomeSucceeded, ""); err != nil {
		t.Fatalf("complete after injected failure removed: %v", err)
	}
	if auditActionCount(t, f, "deployment.job.succeeded") != beforeAudit+1 {
		t.Fatal("successful retry after transaction rollback did not write its audit event")
	}
}

func TestClaimFailureRollsBackLeaseAttemptAndAudit(t *testing.T) {
	f := newLifecycleFixture(t)
	request := createLifecycleRequest(t, f, f.requester.ID, f.notRequired.ID, f.release.ID, "claim-rollback")
	if _, err := f.store.pool.Exec(f.ctx, `CREATE FUNCTION reject_attempt_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test deployment insert failure'; END; $$;
		CREATE TRIGGER reject_attempt_insert BEFORE INSERT ON deployments FOR EACH ROW EXECUTE FUNCTION reject_attempt_insert()`); err != nil {
		t.Fatal(err)
	}
	beforeAudit := auditActionCount(t, f, "deployment.job.claim")
	if _, err := f.store.ClaimDeploymentJob(f.ctx, f.organization, "claim-failure-worker"); err == nil {
		t.Fatal("claim succeeded when deployment attempt insert failed")
	}
	var status domain.JobStatus
	var attempts, deployments int
	var leaseOwner *string
	if err := f.store.pool.QueryRow(f.ctx, `SELECT status, attempt_count, lease_owner FROM jobs WHERE request_id=$1`, request.ID).Scan(&status, &attempts, &leaseOwner); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM deployments WHERE request_id=$1`, request.ID).Scan(&deployments); err != nil {
		t.Fatal(err)
	}
	if status != domain.JobQueued || attempts != 0 || leaseOwner != nil || deployments != 0 || auditActionCount(t, f, "deployment.job.claim") != beforeAudit {
		t.Fatalf("failed claim left status=%s attempts=%d owner=%v deployments=%d audit count=%d (before %d)", status, attempts, leaseOwner, deployments,
			auditActionCount(t, f, "deployment.job.claim"), beforeAudit)
	}
	if _, err := f.store.pool.Exec(f.ctx, `DROP TRIGGER reject_attempt_insert ON deployments; DROP FUNCTION reject_attempt_insert()`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.ClaimDeploymentJob(f.ctx, f.organization, "claim-retry-worker"); err != nil {
		t.Fatalf("claim after injected failure removed: %v", err)
	}
}

func TestApprovalRechecksServiceEnvironmentBinding(t *testing.T) {
	f := newLifecycleFixture(t)
	request := createLifecycleRequest(t, f, f.requester.ID, f.required.ID, f.release.ID, "approval-binding-recheck")
	if _, err := f.store.pool.Exec(f.ctx, `DELETE FROM service_environments WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3`,
		f.organization, f.service.ID, f.required.ID); err != nil {
		t.Fatal(err)
	}
	beforeAudit := auditActionCount(t, f, "deployment.approval.approve")
	if _, err := f.store.CreateApproval(f.ctx, f.approver.ID, f.organization, request.ID, domain.ApprovalApproved); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("approval after service binding removal error=%v, want access denied", err)
	}
	var approvals, jobs int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM approvals WHERE organization_id=$1 AND request_id=$2`, f.organization, request.ID).Scan(&approvals); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE organization_id=$1 AND request_id=$2`, f.organization, request.ID).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if approvals != 0 || jobs != 0 || auditActionCount(t, f, "deployment.approval.approve") != beforeAudit {
		t.Fatalf("binding-rejected approval left approvals=%d jobs=%d audits=%d", approvals, jobs, auditActionCount(t, f, "deployment.approval.approve"))
	}
}

func TestRetryLimitFailsWithoutFurtherClaims(t *testing.T) {
	f := newLifecycleFixture(t)
	request := createLifecycleRequest(t, f, f.requester.ID, f.notRequired.ID, f.release.ID, "retry-limit")
	var jobID domain.JobID
	for attempt := uint32(1); attempt <= maximumDeploymentAttempts; attempt++ {
		worker := "retry-worker-" + string(rune('0'+attempt))
		lease, err := f.store.ClaimDeploymentJob(f.ctx, f.organization, worker)
		if err != nil {
			t.Fatalf("claim attempt %d: %v", attempt, err)
		}
		if lease.Job.AttemptCount != attempt || (jobID != "" && lease.Job.ID != jobID) {
			t.Fatalf("claim attempt %d has job=%s attempt_count=%d", attempt, lease.Job.ID, lease.Job.AttemptCount)
		}
		jobID = lease.Job.ID
		job, err := f.store.CompleteDeploymentJob(f.ctx, f.organization, lease.Job.ID, worker, lease.LeaseToken, domain.JobOutcomeRetry, "")
		if err != nil {
			t.Fatalf("complete retry attempt %d: %v", attempt, err)
		}
		if attempt < maximumDeploymentAttempts && job.Status != domain.JobRetryWait {
			t.Fatalf("attempt %d job status=%s, want retry_wait", attempt, job.Status)
		}
		if attempt == maximumDeploymentAttempts && job.Status != domain.JobFailed {
			t.Fatalf("attempt limit job status=%s, want failed", job.Status)
		}
		if attempt < maximumDeploymentAttempts {
			if _, err := f.store.pool.Exec(f.ctx, `UPDATE jobs SET available_at=clock_timestamp()-interval '1 second' WHERE id=$1`, job.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := f.store.ClaimDeploymentJob(f.ctx, f.organization, "retry-worker-six"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("claim after retry limit error=%v, want no eligible job", err)
	}
	var attempts, exhausted int
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM deployments WHERE request_id=$1`, request.ID).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if err := f.store.pool.QueryRow(f.ctx, `SELECT count(*) FROM deployments WHERE request_id=$1 AND attempt=$2 AND outcome_code='attempt_limit_exceeded' AND status='failed'`, request.ID, maximumDeploymentAttempts).Scan(&exhausted); err != nil {
		t.Fatal(err)
	}
	if attempts != int(maximumDeploymentAttempts) || exhausted != 1 {
		t.Fatalf("retry history attempts=%d exhausted=%d, want %d/1", attempts, exhausted, maximumDeploymentAttempts)
	}
}
