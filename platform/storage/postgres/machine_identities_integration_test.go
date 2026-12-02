//go:build integration

package postgres

import (
	"errors"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestMachineIdentityLifecycleAndGrants(t *testing.T) {
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	org := f.organization
	admin := f.admin.ID
	member := f.requester.ID
	release := domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: f.service.ID}
	report := domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID}
	if _, err := s.CreateMachineIdentity(ctx, member, org, "CI"); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member create: %v", err)
	}
	if _, err := s.CreateMachineIdentity(ctx, admin, org, " invalid"); !errors.Is(err, domain.ErrInvalidMachineIdentity) {
		t.Fatalf("invalid name: %v", err)
	}
	m, err := s.CreateMachineIdentity(ctx, admin, org, "CI")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID == "" || m.Status != domain.MachineIdentityActive || m.CreatedBy != admin || m.UpdatedBy != admin || !m.CreatedAt.Equal(m.UpdatedAt) {
		t.Fatalf("identity: %+v", m)
	}
	if _, err := s.CreateMachineIdentity(ctx, admin, org, "CI"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate name: %v", err)
	}
	second, err := s.CreateMachineIdentity(ctx, admin, org, "Other CI")
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == m.ID {
		t.Fatal("duplicate ID")
	}
	if _, err := s.GetMachineIdentity(ctx, member, org, m.ID); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member get: %v", err)
	}
	if _, err := s.ListMachineIdentities(ctx, member, org); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member list: %v", err)
	}
	if _, err := s.UpdateMachineIdentity(ctx, member, org, m.ID, "changed"); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member update: %v", err)
	}
	if _, err := s.DisableMachineIdentity(ctx, member, org, m.ID); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member disable: %v", err)
	}
	if _, err := s.CreateMachineGrant(ctx, member, org, m.ID, release); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member grant: %v", err)
	}
	// An identity ID is not a human membership, even if cast by a caller.
	if _, err := s.CreateMachineIdentity(ctx, domain.UserID(m.ID), org, "not allowed"); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("machine admin: %v", err)
	}
	deny := func(id domain.MachineIdentityID, scope domain.MachineScope) {
		t.Helper()
		if err := s.CheckMachineAuthorization(ctx, org, id, scope); !errors.Is(err, domain.ErrAccessDenied) {
			t.Fatalf("expected denial for %+v: %v", scope, err)
		}
	}
	deny(m.ID, release)
	deny(m.ID, report)
	g, err := s.CreateMachineGrant(ctx, admin, org, m.ID, release)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateMachineGrant(ctx, admin, org, m.ID, release); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate grant: %v", err)
	}
	if err := s.CheckMachineAuthorization(ctx, org, m.ID, release); err != nil {
		t.Fatal(err)
	}
	deny(m.ID, report)
	deny(second.ID, release)
	rg, err := s.CreateMachineGrant(ctx, admin, org, m.ID, report)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CheckMachineAuthorization(ctx, org, m.ID, report); err != nil {
		t.Fatal(err)
	}
	alternate := report
	alternate.EnvironmentID = &f.independent.ID
	deny(m.ID, alternate)
	unbound := report
	unbound.EnvironmentID = &f.unbound.ID
	if _, err := s.CreateMachineGrant(ctx, admin, org, m.ID, unbound); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unbound scope: %v", err)
	}
	invalid := report
	invalid.Capability = "deployment.request"
	if _, err := s.CreateMachineGrant(ctx, admin, org, m.ID, invalid); !errors.Is(err, domain.ErrInvalidMachineGrant) {
		t.Fatalf("invalid capability: %v", err)
	}
	deny(m.ID, invalid)
	otherService, err := s.CreateService(ctx, admin, org, f.team.ID, nil, []domain.EnvironmentID{f.required.ID}, "other-service", "Other Service")
	if err != nil {
		t.Fatal(err)
	}
	other := release
	other.ServiceID = otherService.ID
	deny(m.ID, other)
	other = report
	other.ServiceID = otherService.ID
	deny(m.ID, other)
	if _, err := s.RevokeMachineGrant(ctx, member, org, m.ID, g.ID); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member revoke: %v", err)
	}
	if _, err := s.ListMachineGrants(ctx, member, org, m.ID); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member grant list: %v", err)
	}
	if _, err := s.RevokeMachineGrant(ctx, admin, org, second.ID, g.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("wrong identity revoke: %v", err)
	}
	revoked, err := s.RevokeMachineGrant(ctx, admin, org, m.ID, g.ID)
	if err != nil || revoked.RevokedAt == nil || revoked.RevokedBy == nil || *revoked.RevokedBy != admin {
		t.Fatalf("revoke=%+v err=%v", revoked, err)
	}
	deny(m.ID, release)
	if err := s.CheckMachineAuthorization(ctx, org, m.ID, report); err != nil {
		t.Fatal("revocation spilled across capabilities", err)
	}
	if _, err := s.RevokeMachineGrant(ctx, admin, org, m.ID, g.ID); err != nil {
		t.Fatal(err)
	}
	renewed, err := s.CreateMachineGrant(ctx, admin, org, m.ID, release)
	if err != nil || renewed.ID == g.ID {
		t.Fatalf("renewed=%+v err=%v", renewed, err)
	}
	editor, err := s.ProvisionUser(ctx, admin, org, "https://issuer.example", "machine-editor", domain.OrganizationAdmin)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := s.UpdateMachineIdentity(ctx, editor.ID, org, m.ID, "Renamed CI")
	if err != nil || updated.CreatedBy != admin || updated.UpdatedBy != editor.ID || updated.ID != m.ID || updated.Name != "Renamed CI" {
		t.Fatalf("update=%+v err=%v", updated, err)
	}
	disabled, err := s.DisableMachineIdentity(ctx, admin, org, m.ID)
	if err != nil || disabled.Status != domain.MachineIdentityDisabled {
		t.Fatalf("disable=%+v err=%v", disabled, err)
	}
	deny(m.ID, release)
	deny(m.ID, report)
	if _, err := s.CreateMachineGrant(ctx, admin, org, m.ID, alternate); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("grant disabled: %v", err)
	}
	if m, err := s.UpdateMachineIdentity(ctx, admin, org, m.ID, "Disabled CI"); err != nil || m.Status != domain.MachineIdentityDisabled {
		t.Fatalf("rename reenabled=%+v err=%v", m, err)
	}
	if _, err := s.RevokeMachineGrant(ctx, admin, org, m.ID, rg.ID); err != nil {
		t.Fatal("disabled identity grant revocation failed", err)
	}
	grants, err := s.ListMachineGrants(ctx, admin, org, m.ID)
	if err != nil || len(grants) != 3 {
		t.Fatalf("grants=%+v err=%v", grants, err)
	}
	list, err := s.ListMachineIdentities(ctx, admin, org)
	if err != nil || len(list) != 2 || list[0].Status != domain.MachineIdentityDisabled {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	var auditCount int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1 AND target_kind IN ('machine_identity','machine_grant')`, org).Scan(&auditCount); err != nil || auditCount != 10 {
		t.Fatalf("audit count=%d err=%v", auditCount, err)
	}
	// Archive and organization isolation apply to both management and authorization.
	const foreign domain.OrganizationID = "org_foreign"
	if _, err := s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'foreign','Foreign','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('foreign-admin',$1,$2,'admin','active',now())`, foreign, admin); err != nil {
		t.Fatal(err)
	}
	foreignMachine, err := s.CreateMachineIdentity(ctx, admin, foreign, "CI")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetMachineIdentity(ctx, admin, foreign, m.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign read: %v", err)
	}
	if _, err := s.UpdateMachineIdentity(ctx, admin, foreign, m.ID, "other"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign update: %v", err)
	}
	if _, err := s.CreateMachineGrant(ctx, admin, foreign, foreignMachine.ID, release); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign service grant: %v", err)
	}
	if _, err := s.CreateMachineGrant(ctx, admin, org, foreignMachine.ID, report); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign identity grant: %v", err)
	}
	if err := s.CheckMachineAuthorization(ctx, foreign, m.ID, release); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("foreign permission: %v", err)
	}
	if _, err := s.CreateMachineGrant(ctx, admin, org, second.ID, release); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE organizations SET status='archived' WHERE id=$1`, org); err != nil {
		t.Fatal(err)
	}
	deny(second.ID, release)
	if _, err := s.ListMachineIdentities(ctx, admin, org); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("archived org: %v", err)
	}
}

func TestMachineAuditRollback(t *testing.T) {
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	org := f.organization
	admin := f.admin.ID
	m, err := s.CreateMachineIdentity(ctx, admin, org, "CI")
	if err != nil {
		t.Fatal(err)
	}
	scope := domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: f.service.ID}
	g, err := s.CreateMachineGrant(ctx, admin, org, m.ID, scope)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `CREATE FUNCTION fail_machine_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.target_kind IN ('machine_identity','machine_grant') THEN RAISE EXCEPTION 'audit canary'; END IF; RETURN NEW; END; $$; CREATE TRIGGER fail_machine_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_machine_audit()`); err != nil {
		t.Fatal(err)
	}
	_, createErr := s.CreateMachineIdentity(ctx, admin, org, "Rollback")
	_, updateErr := s.UpdateMachineIdentity(ctx, admin, org, m.ID, "Rollback")
	_, disableErr := s.DisableMachineIdentity(ctx, admin, org, m.ID)
	_, grantErr := s.CreateMachineGrant(ctx, admin, org, m.ID, domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID})
	_, revokeErr := s.RevokeMachineGrant(ctx, admin, org, m.ID, g.ID)
	for _, err := range []error{createErr, updateErr, disableErr, grantErr, revokeErr} {
		if err == nil || strings.Contains(err.Error(), "audit canary") {
			t.Fatalf("unsafe rollback result: %v", err)
		}
	}
	current, err := s.GetMachineIdentity(ctx, admin, org, m.ID)
	if err != nil || current.Name != "CI" || current.Status != domain.MachineIdentityActive {
		t.Fatalf("partial identity=%+v err=%v", current, err)
	}
	identities, err := s.ListMachineIdentities(ctx, admin, org)
	if err != nil || len(identities) != 1 {
		t.Fatalf("partial identity count=%d err=%v", len(identities), err)
	}
	grants, err := s.ListMachineGrants(ctx, admin, org, m.ID)
	if err != nil || len(grants) != 1 || grants[0].RevokedAt != nil {
		t.Fatalf("partial grant=%+v err=%v", grants, err)
	}
	if err := s.CheckMachineAuthorization(ctx, org, m.ID, scope); err != nil {
		t.Fatal(err)
	}
}
