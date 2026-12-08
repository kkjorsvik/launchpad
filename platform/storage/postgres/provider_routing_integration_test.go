//go:build integration

package postgres

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

func routingEvidence(t *testing.T, f *lifecycleFixture) *domain.SourceVerificationState {
	t.Helper()
	links, err := f.store.ListServiceRepositories(f.ctx, f.organization, f.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range links {
		if link.ID == f.link.ID {
			state := &domain.SourceVerificationState{ConnectionID: link.ProviderConnectionID, RoutingRevision: link.RoutingRevision}
			if state.ConnectionID != "" {
				c, err := f.store.LoadProviderConnection(f.ctx, f.organization, state.ConnectionID)
				if err != nil {
					t.Fatal(err)
				}
				state.ConnectionRevision = c.Revision
			}
			return state
		}
	}
	t.Fatal("link missing")
	return nil
}
func recordRoutedVerification(f *lifecycleFixture, state *domain.SourceVerificationState) (domain.ServiceRepository, error) {
	return f.store.RecordServiceRepositoryVerification(f.ctx, f.admin.ID, f.organization, f.service.ID, f.link.ID, sourcecontrol.RepositoryVerification{Provider: "github", ExternalID: "77", DefaultBranch: "main", VerifiedAt: time.Now().UTC(), VerificationState: state})
}

func TestProviderRoutingPersistenceAndStaleResults(t *testing.T) {
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	one, err := s.CreateProviderConnection(ctx, f.admin.ID, f.organization, providerSettings())
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.CreateProviderConnection(ctx, f.admin.ID, f.organization, providerSettings())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetServiceRepositoryConnection(ctx, f.requester.ID, f.organization, f.service.ID, f.link.ID, one.ID); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member assignment=%v", err)
	}
	if err := s.SetServiceRepositoryConnection(ctx, f.admin.ID, f.organization, f.service.ID, f.link.ID, one.ID); err != nil {
		t.Fatal(err)
	}
	initial := routingEvidence(t, f)
	if initial.ConnectionID != one.ID || initial.ConnectionRevision != 1 || initial.RoutingRevision != 1 {
		t.Fatalf("bad evidence=%+v", initial)
	}
	if _, err := recordRoutedVerification(f, nil); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("explicit verification without evidence=%v", err)
	}
	verified, err := recordRoutedVerification(f, initial)
	if err != nil || verified.VerifiedAt == nil || verified.ProviderConnectionID != one.ID {
		t.Fatalf("verification=%+v error=%v", verified, err)
	}
	// A connection update changes the revision and removes stale verified badges.
	settings := providerSettings()
	settings.Name = "Changed"
	updated, err := s.UpdateProviderConnection(ctx, f.admin.ID, f.organization, one.ID, settings)
	if err != nil || updated.Revision != 2 {
		t.Fatalf("update=%+v error=%v", updated, err)
	}
	links, err := s.ListServiceRepositories(ctx, f.organization, f.service.ID)
	if err != nil || links[0].VerifiedAt != nil {
		t.Fatal("stale verification timestamp survived")
	}
	if _, err := recordRoutedVerification(f, initial); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("old connection result persisted: %v", err)
	}
	release := func(state *domain.SourceVerificationState) (domain.Release, error) {
		return s.CreateRelease(ctx, f.admin.ID, f.organization, f.service.ID, "", []domain.ReleaseSourceRegistration{{ServiceRepositoryID: f.link.ID, Commit: strings.Repeat("c", 40), VerificationState: state}}, "sha256:"+strings.Repeat("d", 64))
	}
	if _, err := release(initial); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale release persisted: %v", err)
	}
	current := routingEvidence(t, f)
	if _, err := recordRoutedVerification(f, current); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DisableProviderConnection(ctx, f.admin.ID, f.organization, one.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := recordRoutedVerification(f, current); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("disabled result persisted: %v", err)
	}
	if _, err := release(current); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("disabled release persisted: %v", err)
	}
	if err := s.SetServiceRepositoryConnection(ctx, f.admin.ID, f.organization, f.service.ID, f.link.ID, one.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("disabled assignment=%v", err)
	}
	if err := s.SetServiceRepositoryConnection(ctx, f.admin.ID, f.organization, f.service.ID, f.link.ID, two.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := recordRoutedVerification(f, current); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("old route result persisted: %v", err)
	}
	newRoute := routingEvidence(t, f)
	if _, err := release(newRoute); err != nil {
		t.Fatal("current release failed", err)
	}
	if err := s.SetServiceRepositoryConnection(ctx, f.admin.ID, f.organization, f.service.ID, f.link.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := recordRoutedVerification(f, nil); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("cleared route accepted pre-assignment legacy evidence")
	}
	if _, err := recordRoutedVerification(f, newRoute); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("cleared route accepted explicit evidence")
	}
	if _, err := recordRoutedVerification(f, routingEvidence(t, f)); err != nil {
		t.Fatal("explicit legacy compatibility failed", err)
	}
	// Scope is also enforced by the FK, independently of API/repository code.
	const foreign domain.OrganizationID = "org_foreign"
	if _, err := s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'foreign','Foreign','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('foreign-admin',$1,$2,'admin','active',now())`, foreign, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	foreignConnection, err := s.CreateProviderConnection(ctx, f.admin.ID, foreign, providerSettings())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadProviderConnection(ctx, foreign, two.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("cross-org runtime lookup succeeded")
	}
	if err := s.SetServiceRepositoryConnection(ctx, f.admin.ID, f.organization, f.service.ID, f.link.ID, foreignConnection.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign connection assignment=%v", err)
	}
	if err := s.SetServiceRepositoryConnection(ctx, f.admin.ID, foreign, f.service.ID, f.link.ID, foreignConnection.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign link assignment=%v", err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE service_repositories SET provider_connection_id=$1 WHERE id=$2`, foreignConnection.ID, f.link.ID); !errors.Is(translateConstraintError(err), domain.ErrConflict) {
		t.Fatal("cross-org foreign key not enforced")
	}
	// One repository identity can be verified through independently routed links.
	other, err := s.LinkServiceRepository(ctx, f.admin.ID, f.organization, f.service.ID, "https://github.com/example/catalog", "other-path")
	if err != nil {
		t.Fatal(err)
	}
	if other.Repository.ID != f.link.Repository.ID {
		t.Fatal("routing duplicated repository identity")
	}
	if err := s.SetServiceRepositoryConnection(ctx, f.admin.ID, f.organization, f.service.ID, other.ID, two.ID); err != nil {
		t.Fatal(err)
	}
	var auditCount int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action='service.repository.connection.update' AND organization_id=$1`, f.organization).Scan(&auditCount); err != nil || auditCount != 4 {
		t.Fatalf("assignment audit count=%d err=%v", auditCount, err)
	}
}

func TestProviderRoutingAuditRollback(t *testing.T) {
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	c, err := s.CreateProviderConnection(ctx, f.admin.ID, f.organization, providerSettings())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetServiceRepositoryConnection(ctx, f.admin.ID, f.organization, f.service.ID, f.link.ID, c.ID); err != nil {
		t.Fatal(err)
	}
	state := routingEvidence(t, f)
	if _, err := recordRoutedVerification(f, state); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `CREATE FUNCTION fail_routing_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action IN ('provider_connection.update','provider_connection.disable','service.repository.connection.update') THEN RAISE EXCEPTION 'raw-secret-canary'; END IF; RETURN NEW; END; $$; CREATE TRIGGER fail_routing_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_routing_audit()`); err != nil {
		t.Fatal(err)
	}
	_, updateErr := s.UpdateProviderConnection(ctx, f.admin.ID, f.organization, c.ID, providerSettings())
	_, disableErr := s.DisableProviderConnection(ctx, f.admin.ID, f.organization, c.ID)
	assignmentErr := s.SetServiceRepositoryConnection(ctx, f.admin.ID, f.organization, f.service.ID, f.link.ID, "")
	for _, err := range []error{updateErr, disableErr, assignmentErr} {
		if err == nil || strings.Contains(err.Error(), "raw-secret-canary") {
			t.Fatalf("unsafe rollback error=%v", err)
		}
	}
	after := routingEvidence(t, f)
	if *after != *state {
		t.Fatalf("partial state survived: %+v", after)
	}
	links, err := s.ListServiceRepositories(ctx, f.organization, f.service.ID)
	if err != nil || links[0].VerifiedAt == nil {
		t.Fatal("verification invalidation was not rolled back")
	}
}

func TestMigrationTwelvePreservesLegacyAndConnections(t *testing.T) {
	ctx := t.Context()
	store := integrationStore(t)
	applyMigrationsThrough(t, store, 11)
	admin, err := store.BootstrapOrganization(ctx, "org_upgrade", "upgrade", "Upgrade", "issuer", "admin")
	if err != nil {
		t.Fatal(err)
	}
	team, err := store.CreateTeam(ctx, admin.ID, "org_upgrade", "team", "Team")
	if err != nil {
		t.Fatal(err)
	}
	service, err := store.CreateService(ctx, admin.ID, "org_upgrade", team.ID, nil, nil, "service", "Service")
	if err != nil {
		t.Fatal(err)
	}
	link, err := store.LinkServiceRepository(ctx, admin.ID, "org_upgrade", service.ID, "https://github.com/example/repo", ".")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE service_repositories SET verified_at=now() WHERE id=$1`, link.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `INSERT INTO provider_connections(id,organization_id,name,provider_type,enabled,configuration,credential_references,created_by,updated_by,created_at,updated_at) VALUES ('pc_old','org_upgrade','GitHub','github',true,'{"app_id":"123","endpoint":"https://api.github.com"}','{"private_key":"env:UPGRADE_KEY"}',$1,$1,now(),now())`, admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	links, err := store.ListServiceRepositories(ctx, "org_upgrade", service.ID)
	if err != nil || len(links) != 1 {
		t.Fatalf("links=%v error=%v", links, err)
	}
	if links[0].ProviderConnectionID != "" || links[0].RoutingRevision != 0 || links[0].VerifiedAt == nil || links[0].Repository.ID != link.Repository.ID {
		t.Fatalf("legacy link changed: %+v", links[0])
	}
	c, err := store.GetProviderConnection(ctx, admin.ID, "org_upgrade", "pc_old")
	if err != nil || c.Revision != 1 || c.CredentialReferences["private_key"] != "env:UPGRADE_KEY" {
		t.Fatalf("connection changed: %+v err=%v", c, err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal("repeat migration failed", err)
	}
}

func TestSelfHostedProviderInstanceIdentity(t *testing.T) {
	f := newLifecycleFixture(t)
	for i, base := range []string{"https://forgejo-one.example.test", "https://forgejo-two.example.test:8443", "https://gitea.example.test/git"} {
		kind := domain.ProviderType("forgejo")
		if i == 2 {
			kind = "gitea"
		}
		c, err := f.store.CreateProviderConnection(f.ctx, f.admin.ID, f.organization, domain.ProviderConnectionSettings{Name: base, ProviderType: kind, Enabled: true, Configuration: map[string]string{"base_url": base}, CredentialReferences: map[string]domain.CredentialReference{"access_token": "env:TEST_SCM_TOKEN"}})
		if err != nil {
			t.Fatal(err)
		}
		link, err := f.store.LinkServiceRepository(f.ctx, f.admin.ID, f.organization, f.service.ID, base+"/owner/repo", ".")
		if err != nil {
			t.Fatal(err)
		}
		if err := f.store.SetServiceRepositoryConnection(f.ctx, f.admin.ID, f.organization, f.service.ID, link.ID, c.ID); err != nil {
			t.Fatal(err)
		}
		state := &domain.SourceVerificationState{ConnectionID: c.ID, ConnectionRevision: c.Revision, RoutingRevision: 1}
		verified, err := f.store.RecordServiceRepositoryVerification(f.ctx, f.admin.ID, f.organization, f.service.ID, link.ID, sourcecontrol.RepositoryVerification{Provider: string(kind), ExternalID: base + "#77", DefaultBranch: "main", VerifiedAt: time.Now().UTC(), VerificationState: state})
		if err != nil || verified.VerifiedAt == nil {
			t.Fatalf("verification %v", err)
		}
		if _, err := f.store.LoadProviderConnection(f.ctx, "other", c.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("cross-org access: %v", err)
		}
	}
}
