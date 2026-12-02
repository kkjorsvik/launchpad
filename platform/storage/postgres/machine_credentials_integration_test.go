//go:build integration

package postgres

import (
	"crypto/sha256"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestMachineCredentialLifecycle(t *testing.T) {
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	org := f.organization
	admin := f.admin.ID
	m, err := s.CreateMachineIdentity(ctx, admin, org, "automation")
	if err != nil {
		t.Fatal(err)
	}
	release := domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: f.service.ID}
	report := domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID}
	g, err := s.CreateMachineGrant(ctx, admin, org, m.ID, release)
	if err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour)
	if _, token, err := s.IssueMachineCredential(ctx, admin, org, m.ID, []domain.MachineGrantID{g.ID}, expires); !errors.Is(err, domain.ErrConflict) || token != "" {
		t.Fatal("unregistered source accepted")
	}
	source := domain.MachineSource{System: "github-actions", Instance: "github.com"}
	if _, err := s.RegisterMachineSource(ctx, f.requester.ID, org, m.ID, source); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member source: %v", err)
	}
	if _, err := s.RegisterMachineSource(ctx, admin, org, m.ID, source); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterMachineSource(ctx, admin, org, m.ID, domain.MachineSource{System: "ci", Instance: "other"}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("source reassignment: %v", err)
	}
	if _, token, err := s.IssueMachineCredential(ctx, f.requester.ID, org, m.ID, []domain.MachineGrantID{g.ID}, expires); !errors.Is(err, domain.ErrAccessDenied) || token != "" {
		t.Fatal("unauthorized issue")
	}
	for _, ids := range [][]domain.MachineGrantID{nil, {g.ID, g.ID}, {"missing"}} {
		if _, token, err := s.IssueMachineCredential(ctx, admin, org, m.ID, ids, expires); err == nil || token != "" {
			t.Fatal("invalid grant IDs accepted")
		}
	}
	if _, token, err := s.IssueMachineCredential(ctx, admin, org, m.ID, []domain.MachineGrantID{g.ID}, time.Now().Add(-time.Second)); err == nil || token != "" {
		t.Fatal("expired issue accepted")
	}
	c, token, err := s.IssueMachineCredential(ctx, admin, org, m.ID, []domain.MachineGrantID{g.ID}, expires)
	if err != nil || token == "" || c.ID == "" {
		t.Fatalf("issue failed: %v", err)
	}
	var verifier []byte
	if err := s.pool.QueryRow(ctx, `SELECT verifier FROM machine_credentials WHERE id=$1`, c.ID).Scan(&verifier); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(token))
	if string(verifier) != string(digest[:]) || strings.Contains(string(verifier), token) {
		t.Fatal("incorrect stored verifier")
	}
	denyToken := func(value string) {
		t.Helper()
		if _, err := s.AuthenticateMachineCredential(ctx, value); !errors.Is(err, domain.ErrAccessDenied) {
			t.Fatalf("credential denial: %v", err)
		}
	}
	denyToken(token + "x")
	wrongSecret := token[:len(token)-2] + "AA"
	if wrongSecret == token {
		wrongSecret = token[:len(token)-2] + "BB"
	}
	denyToken(wrongSecret)
	p, err := s.AuthenticateMachineCredential(ctx, token)
	if err != nil || p.MachineIdentityID != m.ID || p.CredentialID != c.ID || p.Source != source || p.OrganizationID != org {
		t.Fatalf("principal=%+v err=%v", p, err)
	}
	if err := s.CheckMachinePrincipalAuthorization(ctx, p, release); err != nil {
		t.Fatal(err)
	}
	denyScope := func(principal domain.MachinePrincipal, scope domain.MachineScope) {
		t.Helper()
		if err := s.CheckMachinePrincipalAuthorization(ctx, principal, scope); !errors.Is(err, domain.ErrAccessDenied) {
			t.Fatalf("scope denial: %v", err)
		}
	}
	denyScope(p, report)
	grant2, err := s.CreateMachineGrant(ctx, admin, org, m.ID, report)
	if err != nil {
		t.Fatal(err)
	}
	denyScope(p, report) // new grant never expands old credential
	if _, err := s.pool.Exec(ctx, `INSERT INTO machine_credential_grants(organization_id,machine_identity_id,credential_id,grant_id) VALUES($1,$2,$3,$4)`, org, m.ID, c.ID, grant2.ID); err == nil {
		t.Fatal("credential scope expanded")
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM machine_credential_grants WHERE credential_id=$1`, c.ID); err == nil {
		t.Fatal("credential scope deleted")
	}

	updated, err := s.GetMachineCredential(ctx, admin, org, m.ID, c.ID)
	if err != nil || updated.LastUsedAt == nil || len(updated.GrantIDs) != 1 {
		t.Fatalf("credential metadata=%+v err=%v", updated, err)
	}
	machine, err := s.GetMachineIdentity(ctx, admin, org, m.ID)
	if err != nil || machine.LastUsedAt == nil {
		t.Fatalf("machine last use=%+v err=%v", machine, err)
	}
	changed := p
	changed.Source.Instance = "other"
	denyScope(changed, release)
	changed = p
	changed.AuthenticationMethod = "oidc"
	denyScope(changed, release)
	replacement, newToken, err := s.RotateMachineCredential(ctx, admin, org, m.ID, c.ID, expires)
	if err != nil || replacement.RotatedFrom == nil || *replacement.RotatedFrom != c.ID || newToken == token {
		t.Fatalf("rotation: %v", err)
	}
	denyToken(token)
	denyScope(p, release)
	if _, token, err := s.RotateMachineCredential(ctx, admin, org, m.ID, c.ID, expires); err == nil || token != "" {
		t.Fatal("double rotation accepted")
	}
	p2, err := s.AuthenticateMachineCredential(ctx, newToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CheckMachinePrincipalAuthorization(ctx, p2, release); err != nil {
		t.Fatal(err)
	}
	denyScope(p2, report)
	if _, err := s.RevokeMachineGrant(ctx, admin, org, m.ID, g.ID); err != nil {
		t.Fatal(err)
	}
	denyScope(p2, release)
	denyToken(newToken)
	if _, _, err := s.RotateMachineCredential(ctx, admin, org, m.ID, replacement.ID, expires); err == nil {
		t.Fatal("rotated revoked scope")
	}
	if _, err := s.CreateMachineGrant(ctx, admin, org, m.ID, release); err != nil {
		t.Fatal(err)
	}
	denyScope(p2, release) // regrant creates a new grant ID
	reportCred, reportToken, err := s.IssueMachineCredential(ctx, admin, org, m.ID, []domain.MachineGrantID{grant2.ID}, expires)
	if err != nil {
		t.Fatal(err)
	}
	reportP, err := s.AuthenticateMachineCredential(ctx, reportToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CheckMachinePrincipalAuthorization(ctx, reportP, report); err != nil {
		t.Fatal(err)
	}
	denyScope(reportP, release)
	if _, err := s.RevokeMachineCredential(ctx, admin, org, m.ID, reportCred.ID); err != nil {
		t.Fatal(err)
	}
	denyToken(reportToken)
	denyScope(reportP, report)
	expiring, expiringToken, err := s.IssueMachineCredential(ctx, admin, org, m.ID, []domain.MachineGrantID{grant2.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	expiringP, err := s.AuthenticateMachineCredential(ctx, expiringToken)
	if err != nil {
		t.Fatal(err)
	}
	// Force expiry by adjusting both timestamps in a disposable test DB,
	// without relying on wall-clock sleeps.
	if _, err := s.pool.Exec(ctx, `UPDATE machine_credentials SET created_at=clock_timestamp()-interval '2 hours',expires_at=clock_timestamp()-interval '1 hour' WHERE id=$1`, expiring.ID); err != nil {
		t.Fatal(err)
	}
	denyToken(expiringToken)
	denyScope(expiringP, report)
	last, lastToken, err := s.IssueMachineCredential(ctx, admin, org, m.ID, []domain.MachineGrantID{grant2.ID}, expires)
	if err != nil {
		t.Fatal(err)
	}
	lastP, err := s.AuthenticateMachineCredential(ctx, lastToken)
	if err != nil {
		t.Fatal(err)
	}
	// Machine audit attribution is transactional and distinct from human.
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := insertMachineAudit(ctx, tx, lastP, "test.machine", "release", "test", domain.AuditOutcome("succeeded"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var kind string
	var actor *domain.UserID
	var machineID domain.MachineIdentityID
	var credentialID domain.MachineCredentialID
	if err := s.pool.QueryRow(ctx, `SELECT actor_kind,actor_id,machine_actor_id,machine_credential_actor_id FROM audit_events WHERE action='test.machine'`).Scan(&kind, &actor, &machineID, &credentialID); err != nil || kind != "machine" || actor != nil || machineID != m.ID || credentialID != last.ID {
		t.Fatalf("audit attribution: %v", err)
	}
	if _, err := s.DisableMachineIdentity(ctx, admin, org, m.ID); err != nil {
		t.Fatal(err)
	}
	denyToken(lastToken)
	denyScope(lastP, report)
	if _, token, err := s.IssueMachineCredential(ctx, admin, org, m.ID, []domain.MachineGrantID{grant2.ID}, expires); err == nil || token != "" {
		t.Fatal("disabled issue accepted")
	}
	credentials, err := s.ListMachineCredentials(ctx, admin, org, m.ID)
	if err != nil || len(credentials) != 5 {
		t.Fatalf("credential list=%d err=%v", len(credentials), err)
	}
	var auditText string
	if err := s.pool.QueryRow(ctx, `SELECT string_agg(row_to_json(a)::text,'') FROM audit_events a WHERE organization_id=$1`, org).Scan(&auditText); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{token, newToken, reportToken, expiringToken, lastToken} {
		if strings.Contains(auditText, secret) {
			t.Fatal("plaintext audit leak")
		}
	}
}

func TestCredentialRotationRollbackAndIsolation(t *testing.T) {
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	org := f.organization
	admin := f.admin.ID
	m, err := s.CreateMachineIdentity(ctx, admin, org, "ci")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterMachineSource(ctx, admin, org, m.ID, domain.MachineSource{System: "ci", Instance: "test"}); err != nil {
		t.Fatal(err)
	}
	scope := domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: f.service.ID}
	g, err := s.CreateMachineGrant(ctx, admin, org, m.ID, scope)
	if err != nil {
		t.Fatal(err)
	}
	c, token, err := s.IssueMachineCredential(ctx, admin, org, m.ID, []domain.MachineGrantID{g.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	const foreign domain.OrganizationID = "org_foreign"
	if _, err := s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'foreign','Foreign','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('foreign-admin',$1,$2,'admin','active',now())`, foreign, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetMachineCredential(ctx, admin, foreign, m.ID, c.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign get: %v", err)
	}
	if _, _, err := s.RotateMachineCredential(ctx, admin, foreign, m.ID, c.ID, time.Now().Add(time.Hour)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign rotation: %v", err)
	}
	if _, err := s.RevokeMachineCredential(ctx, admin, foreign, m.ID, c.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign revoke: %v", err)
	}
	p, err := s.AuthenticateMachineCredential(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	wrong := p
	wrong.OrganizationID = foreign
	if err := s.CheckMachinePrincipalAuthorization(ctx, wrong, scope); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatal("foreign principal accepted")
	}
	if _, err := s.pool.Exec(ctx, `CREATE FUNCTION fail_credential_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='machine_credential.rotate' THEN RAISE EXCEPTION 'audit canary'; END IF; RETURN NEW; END; $$; CREATE TRIGGER fail_credential_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_credential_audit()`); err != nil {
		t.Fatal(err)
	}
	if _, plaintext, err := s.RotateMachineCredential(ctx, admin, org, m.ID, c.ID, time.Now().Add(time.Hour)); err == nil || plaintext != "" || strings.Contains(err.Error(), "audit canary") {
		t.Fatal("unsafe rollback")
	}
	if _, err := s.AuthenticateMachineCredential(ctx, token); err != nil {
		t.Fatal("old credential revoked by failed rotation")
	}
	list, err := s.ListMachineCredentials(ctx, admin, org, m.ID)
	if err != nil || len(list) != 1 || list[0].RevokedAt != nil {
		t.Fatal("partial rotation persisted")
	}
}

func TestMachineCredentialMigrationCompatibility(t *testing.T) {
	ctx := t.Context()
	s := integrationStore(t)
	applyMigrationsThrough(t, s, 15)
	const org domain.OrganizationID = "org_upgrade"
	admin, err := s.BootstrapOrganization(ctx, org, "upgrade", "Upgrade", "issuer", "admin")
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, admin.ID, org, "team", "Team")
	if err != nil {
		t.Fatal(err)
	}
	env, err := s.CreateEnvironment(ctx, admin.ID, org, "dev", "Dev", domain.ApprovalNotRequired)
	if err != nil {
		t.Fatal(err)
	}
	service, err := s.CreateService(ctx, admin.ID, org, team.ID, nil, []domain.EnvironmentID{env.ID}, "service", "Service")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO machine_identities(id,organization_id,name,status,created_by,updated_by,created_at,updated_at) VALUES ('machine_old',$1,'Old CI','active',$2,$2,now(),now())`, org, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO machine_grants(id,organization_id,machine_identity_id,capability,service_id,environment_id,granted_by,granted_at) VALUES ('grant_old',$1,'machine_old','deployment.report',$2,$3,$4,now())`, org, service.ID, env.ID, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO audit_events(id,organization_id,actor_id,action,target_kind,target_id,outcome,occurred_at) VALUES ('old-human',$1,$2,'old.human','machine_identity','machine_old','succeeded',now()),('old-system',$1,NULL,'old.system','job','job_old','success',now())`, org, admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	m, err := s.GetMachineIdentity(ctx, admin.ID, org, "machine_old")
	if err != nil || m.Name != "Old CI" || m.Source != nil || m.LastUsedAt != nil {
		t.Fatalf("old identity changed: %+v err=%v", m, err)
	}
	grants, err := s.ListMachineGrants(ctx, admin.ID, org, m.ID)
	if err != nil || len(grants) != 1 || grants[0].ID != "grant_old" || grants[0].Capability != domain.MachineCapabilityReportDeployment || grants[0].ServiceID != service.ID || grants[0].EnvironmentID == nil || *grants[0].EnvironmentID != env.ID {
		t.Fatalf("old grant changed: %+v err=%v", grants, err)
	}
	for id, expected := range map[string]string{"old-human": "human", "old-system": "system"} {
		var kind string
		var human *domain.UserID
		var machine *domain.MachineIdentityID
		if err := s.pool.QueryRow(ctx, `SELECT actor_kind,actor_id,machine_actor_id FROM audit_events WHERE id=$1`, id).Scan(&kind, &human, &machine); err != nil || kind != expected || machine != nil || (expected == "human" && (human == nil || *human != admin.ID)) || (expected == "system" && human != nil) {
			t.Fatalf("old audit changed: %s err=%v", id, err)
		}
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO audit_events(id,organization_id,actor_id,machine_actor_id,action,target_kind,target_id,outcome,occurred_at) VALUES ('mixed',$1,$2,'machine_old','mixed','job','old','success',now())`, org, admin.ID); err == nil {
		t.Fatal("mixed actor accepted")
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal("repeat migration failed", err)
	}
}

func TestConcurrentCredentialRotation(t *testing.T) {
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	org := f.organization
	admin := f.admin.ID
	m, err := s.CreateMachineIdentity(ctx, admin, org, "ci")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterMachineSource(ctx, admin, org, m.ID, domain.MachineSource{System: "ci", Instance: "test"}); err != nil {
		t.Fatal(err)
	}
	scope := domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: f.service.ID}
	g, err := s.CreateMachineGrant(ctx, admin, org, m.ID, scope)
	if err != nil {
		t.Fatal(err)
	}
	c, old, err := s.IssueMachineCredential(ctx, admin, org, m.ID, []domain.MachineGrantID{g.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		token string
		err   error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			_, token, err := s.RotateMachineCredential(ctx, admin, org, m.ID, c.ID, time.Now().Add(time.Hour))
			results <- result{token, err}
		})
	}
	wg.Wait()
	close(results)
	winners, conflicts := 0, 0
	for r := range results {
		if r.err == nil {
			winners++
			if _, err := s.AuthenticateMachineCredential(ctx, r.token); err != nil {
				t.Fatal(err)
			}
		} else if errors.Is(r.err, domain.ErrConflict) && r.token == "" {
			conflicts++
		} else {
			t.Fatalf("unexpected rotation result: %v", r.err)
		}
	}
	if winners != 1 || conflicts != 1 {
		t.Fatalf("rotation winners=%d conflicts=%d", winners, conflicts)
	}
	if _, err := s.AuthenticateMachineCredential(ctx, old); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatal("predecessor still valid")
	}
}
