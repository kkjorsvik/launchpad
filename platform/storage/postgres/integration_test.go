//go:build integration

package postgres

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

const integrationDatabaseEnv = "LAUNCHPAD_TEST_DATABASE_URL"

// Each test gets a new schema in a PostgreSQL instance started by the runner.
// Remote hosts and databases/roles outside that runner are rejected.
func integrationStore(t *testing.T) *Store {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv(integrationDatabaseEnv))
	if dsn == "" {
		t.Fatalf("%s is required; run platform/scripts/test-postgres-integration.sh", integrationDatabaseEnv)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse isolated PostgreSQL settings: %v", err)
	}
	if ip := net.ParseIP(config.ConnConfig.Host); ip == nil || !ip.IsLoopback() {
		t.Fatalf("integration database host must be loopback, got %q", config.ConnConfig.Host)
	}
	if !strings.HasPrefix(config.ConnConfig.Database, "launchpad_it_") || !strings.HasPrefix(config.ConnConfig.User, "launchpad_it_") {
		t.Fatal("integration tests require the runner's unique database and role")
	}
	base, err := Open(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect to isolated PostgreSQL: %v", err)
	}
	schema := "it_" + randomHex(t, 12)
	if _, err := base.pool.Exec(t.Context(), "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		base.Close()
		t.Fatalf("create isolated test schema: %v", err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	config.MaxConns = 12
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		base.Close()
		t.Fatalf("open schema-scoped connection pool: %v", err)
	}
	store := &Store{pool: pool}
	t.Cleanup(func() {
		store.Close()
		if _, err := base.pool.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE"); err != nil {
			t.Errorf("drop isolated test schema: %v", err)
		}
		base.Close()
	})
	return store
}

func randomHex(t *testing.T, size int) string {
	t.Helper()
	value := make([]byte, size)
	if _, err := rand.Read(value); err != nil {
		t.Fatalf("generate isolated test identifier: %v", err)
	}
	return hex.EncodeToString(value)
}

func TestMigrationsFreshAndRepeatable(t *testing.T) {
	ctx := t.Context()
	store := integrationStore(t)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("apply fresh migrations: %v", err)
	}
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != len(names) {
		t.Fatalf("migration ledger has %d rows, want %d", count, len(names))
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("repeat migrations: %v", err)
	}
	var repeated int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&repeated); err != nil || repeated != count {
		t.Fatalf("repeat changed ledger count to %d (err %v), want %d", repeated, err, count)
	}
	for _, name := range names {
		version, err := migrationVersion(name)
		if err != nil {
			t.Fatal(err)
		}
		script, err := migrationFiles.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(script)
		want := hex.EncodeToString(digest[:])
		var got string
		if err := store.pool.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE version=$1`, version).Scan(&got); err != nil {
			t.Fatalf("read migration %d checksum: %v", version, err)
		}
		if got != want {
			t.Errorf("migration %d checksum=%q, want %q", version, got, want)
		}
	}
}

func TestMigrationChecksumMismatchFails(t *testing.T) {
	ctx := t.Context()
	store := integrationStore(t)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE schema_migrations SET checksum='tampered' WHERE version=1`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err == nil || !strings.Contains(err.Error(), "checksum differs") {
		t.Fatalf("Migrate error = %v, want checksum mismatch", err)
	}
}

func TestFailedMigrationRollsBackDDLAndLedger(t *testing.T) {
	ctx := t.Context()
	store := integrationStore(t)
	if _, err := store.pool.Exec(ctx, `CREATE TABLE audit_events (sentinel BOOLEAN)`); err != nil {
		t.Fatal(err)
	}
	err := store.Migrate(ctx)
	if err == nil || !strings.Contains(err.Error(), "apply migration 1") {
		t.Fatalf("Migrate error = %v, want first migration failure", err)
	}
	var organizations, users, ledgerRows int
	for table, destination := range map[string]*int{"organizations": &organizations, "users": &users} {
		if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name=$1`, table).Scan(destination); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&ledgerRows); err != nil {
		t.Fatal(err)
	}
	if organizations != 0 || users != 0 || ledgerRows != 0 {
		t.Fatalf("failed migration left organization table=%d user table=%d ledger rows=%d", organizations, users, ledgerRows)
	}
}

func TestConcurrentMigrationsSerialize(t *testing.T) {
	ctx := t.Context()
	first := integrationStore(t)
	second := siblingStore(t, first)
	start := make(chan struct{})
	results := make(chan error, 2)
	var group sync.WaitGroup
	for _, store := range []*Store{first, second} {
		group.Add(1)
		go func(store *Store) {
			defer group.Done()
			<-start
			results <- store.Migrate(ctx)
		}(store)
	}
	close(start)
	group.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("concurrent Migrate: %v", err)
		}
	}
	var count int
	if err := first.pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil || count != len(names) {
		t.Fatalf("ledger rows=%d, migrations=%d, err=%v", count, len(names), err)
	}
}

func TestMigrationTenPreservesRepositoryLinks(t *testing.T) {
	ctx := t.Context()
	store := integrationStore(t)
	applyMigrationsThrough(t, store, 9)
	seedLegacyRepository(t, store)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("upgrade schema through migration 10: %v", err)
	}
	var provider, externalID, defaultBranch string
	var repositoryCount, linkCount, unverifiedCount int
	var oldColumnExists bool
	if err := store.pool.QueryRow(ctx, `SELECT provider, provider_repository_id, provider_default_branch FROM repositories WHERE id='repo_legacy'`).Scan(&provider, &externalID, &defaultBranch); err != nil {
		t.Fatal(err)
	}
	for query, destination := range map[string]*int{
		`SELECT count(*) FROM repositories WHERE id='repo_legacy'`:                                                                         &repositoryCount,
		`SELECT count(*) FROM service_repositories WHERE id='link_legacy' AND service_id='service_legacy' AND repository_id='repo_legacy'`: &linkCount,
		`SELECT count(*) FROM service_repositories WHERE id='link_legacy' AND verified_at IS NULL`:                                         &unverifiedCount,
	} {
		if err := store.pool.QueryRow(ctx, query).Scan(destination); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='repositories' AND column_name='verified_at')`).Scan(&oldColumnExists); err != nil {
		t.Fatal(err)
	}
	if provider != "github" || externalID != "98765" || defaultBranch != "main" || repositoryCount != 1 || linkCount != 1 || unverifiedCount != 1 || oldColumnExists {
		t.Fatalf("upgrade changed repository/link: provider=%q id=%q branch=%q repositories=%d links=%d null verification=%d old column=%v", provider, externalID, defaultBranch, repositoryCount, linkCount, unverifiedCount, oldColumnExists)
	}
}

func TestPersistenceScopingConstraintsAndAuditRollback(t *testing.T) {
	ctx := t.Context()
	store := integrationStore(t)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	const organizationID = domain.OrganizationID("org_it")
	admin, err := store.BootstrapOrganization(ctx, organizationID, "integration", "Integration", "https://issuer.example", "admin")
	if err != nil {
		t.Fatalf("bootstrap organization: %v", err)
	}
	team, err := store.CreateTeam(ctx, admin.ID, organizationID, "platform", "Platform")
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	member, err := store.ProvisionUser(ctx, admin.ID, organizationID, "https://issuer.example", "developer", domain.OrganizationMember)
	if err != nil {
		t.Fatalf("provision organization member: %v", err)
	}
	if err := store.SetTeamMembership(ctx, admin.ID, organizationID, team.ID, member.ID, domain.TeamDeveloper, domain.MembershipActive); err != nil {
		t.Fatalf("create team membership: %v", err)
	}
	teamUsers, err := store.ListTeamUsers(ctx, admin.ID, organizationID, team.ID)
	if err != nil || len(teamUsers) != 1 || teamUsers[0].User.ID != member.ID {
		t.Fatalf("team members=%+v, err=%v", teamUsers, err)
	}
	project, err := store.CreateProject(ctx, admin.ID, organizationID, "console", "Console")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	environment, err := store.CreateEnvironment(ctx, admin.ID, organizationID, "development", "Development", domain.ApprovalNotRequired)
	if err != nil {
		t.Fatalf("create environment: %v", err)
	}
	service, err := store.CreateService(ctx, admin.ID, organizationID, team.ID, &project.ID, []domain.EnvironmentID{environment.ID}, "api", "API")
	if err != nil {
		t.Fatalf("create service: %v", err)
	}
	var bindings int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM service_environments WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3`, organizationID, service.ID, environment.ID).Scan(&bindings); err != nil || bindings != 1 {
		t.Fatalf("service environment bindings=%d, err=%v", bindings, err)
	}
	link, err := store.LinkServiceRepository(ctx, admin.ID, organizationID, service.ID, "https://github.com/example/api", "services/api")
	if err != nil {
		t.Fatalf("link repository: %v", err)
	}
	verified, err := store.RecordServiceRepositoryVerification(ctx, admin.ID, organizationID, service.ID, link.ID,
		sourcecontrol.RepositoryVerification{Provider: "github", ExternalID: "98765", DefaultBranch: "main", VerifiedAt: time.Now().UTC()})
	if err != nil {
		t.Fatalf("verify repository link: %v", err)
	}
	if verified.VerifiedAt == nil || verified.Repository.ExternalID != "98765" {
		t.Fatalf("verification was not persisted: %+v", verified)
	}
	links, err := store.ListServiceRepositories(ctx, organizationID, service.ID)
	if err != nil || len(links) != 1 || links[0].ID != link.ID || links[0].VerifiedAt == nil {
		t.Fatalf("listed service repositories=%+v, err=%v", links, err)
	}
	if _, err := store.ListServiceRepositories(ctx, "another-org", service.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-organization listing error=%v, want not found", err)
	}
	_, err = store.pool.Exec(ctx, `INSERT INTO service_environments(id, organization_id, service_id, environment_id, created_at)
		VALUES ('invalid-binding', $1, $2, 'missing-environment', now())`, organizationID, service.ID)
	var foreignKeyErr *pgconn.PgError
	if !errors.As(err, &foreignKeyErr) || foreignKeyErr.Code != "23503" {
		t.Fatalf("invalid service environment binding error=%v, want foreign-key violation", err)
	}
	if _, err := store.LinkServiceRepository(ctx, admin.ID, organizationID, service.ID, "https://github.com/example/api", "../escape"); err == nil {
		t.Fatal("invalid repository source path was accepted")
	}
	if _, err := store.LinkServiceRepository(ctx, admin.ID, organizationID, service.ID, "https://github.com/example/api", "services/api"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate service/repository/path error=%v, want conflict", err)
	}
	secondService, err := store.CreateService(ctx, admin.ID, organizationID, team.ID, &project.ID, nil, "worker", "Worker")
	if err != nil {
		t.Fatalf("create second service: %v", err)
	}
	secondLink, err := store.LinkServiceRepository(ctx, admin.ID, organizationID, secondService.ID, "https://github.com/example/worker", ".")
	if err != nil {
		t.Fatalf("link second repository: %v", err)
	}
	_, err = store.RecordServiceRepositoryVerification(ctx, admin.ID, organizationID, secondService.ID, secondLink.ID,
		sourcecontrol.RepositoryVerification{Provider: "github", ExternalID: "98765", DefaultBranch: "main", VerifiedAt: time.Now().UTC()})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate provider repository ID error=%v, want conflict", err)
	}
	var auditBefore int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1`, organizationID).Scan(&auditBefore); err != nil {
		t.Fatal(err)
	}
	if auditBefore < 5 {
		t.Fatalf("expected audit rows for persisted operations, found %d", auditBefore)
	}
	if _, err := store.pool.Exec(ctx, `CREATE FUNCTION fail_service_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='service.create' THEN RAISE EXCEPTION 'test audit failure'; END IF; RETURN NEW; END; $$;
		CREATE TRIGGER fail_service_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_service_audit()`); err != nil {
		t.Fatal(err)
	}
	_, rollbackErr := store.CreateService(ctx, admin.ID, organizationID, team.ID, &project.ID, []domain.EnvironmentID{environment.ID}, "must-rollback", "Must Roll Back")
	if rollbackErr == nil {
		t.Fatal("service creation succeeded when its audit insert failed")
	}
	var partialServices, auditAfter int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM services WHERE organization_id=$1 AND slug='must-rollback'`, organizationID).Scan(&partialServices); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1`, organizationID).Scan(&auditAfter); err != nil {
		t.Fatal(err)
	}
	if partialServices != 0 || auditAfter != auditBefore {
		t.Fatalf("failed transaction left services=%d audit rows=%d (before %d)", partialServices, auditAfter, auditBefore)
	}
}

func siblingStore(t *testing.T, source *Store) *Store {
	t.Helper()
	var schema string
	if err := source.pool.QueryRow(t.Context(), `SELECT current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	config, err := pgxpool.ParseConfig(strings.TrimSpace(os.Getenv(integrationDatabaseEnv)))
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	config.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{pool: pool}
	t.Cleanup(store.Close)
	return store
}

func applyMigrationsThrough(t *testing.T, store *Store, last int64) {
	t.Helper()
	ctx := t.Context()
	if _, err := store.pool.Exec(ctx, `CREATE TABLE schema_migrations (version BIGINT PRIMARY KEY, checksum TEXT NOT NULL, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		version, err := migrationVersion(name)
		if err != nil {
			t.Fatal(err)
		}
		if version > last {
			continue
		}
		script, err := migrationFiles.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(script)
		if _, err := store.pool.Exec(ctx, string(script)); err != nil {
			t.Fatalf("apply migration %s: %v", name, err)
		}
		if _, err := store.pool.Exec(ctx, `INSERT INTO schema_migrations(version, checksum) VALUES ($1, $2)`, version, hex.EncodeToString(digest[:])); err != nil {
			t.Fatal(err)
		}
	}
}

func seedLegacyRepository(t *testing.T, store *Store) {
	t.Helper()
	statements := []string{
		`INSERT INTO organizations(id, slug, name, status, created_at) VALUES ('org_legacy','legacy','Legacy','active',now())`,
		`INSERT INTO users(id, identity_issuer, identity_subject, status, created_at) VALUES ('user_legacy','issuer','subject','active',now())`,
		`INSERT INTO organization_memberships(id, organization_id, user_id, role, status, created_at) VALUES ('orgm_legacy','org_legacy','user_legacy','admin','active',now())`,
		`INSERT INTO teams(id, organization_id, slug, name, created_at) VALUES ('team_legacy','org_legacy','team','Team',now())`,
		`INSERT INTO projects(id, organization_id, slug, name, created_at) VALUES ('project_legacy','org_legacy','project','Project',now())`,
		`INSERT INTO services(id, organization_id, owning_team_id, project_id, slug, name, created_at) VALUES ('service_legacy','org_legacy','team_legacy','project_legacy','service','Service',now())`,
		`INSERT INTO repositories(id, organization_id, canonical_url, created_at, provider, provider_repository_id, provider_default_branch, verified_at) VALUES ('repo_legacy','org_legacy','https://github.com/example/repo',now(),'github','98765','main',now())`,
		`INSERT INTO service_repositories(id, organization_id, service_id, repository_id, source_path, linked_by, linked_at) VALUES ('link_legacy','org_legacy','service_legacy','repo_legacy','.','user_legacy',now())`,
	}
	for _, statement := range statements {
		if _, err := store.pool.Exec(t.Context(), statement); err != nil {
			t.Fatalf("seed pre-migration repository data: %v", err)
		}
	}
}
