//go:build integration

package postgres

import (
	"errors"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"sync"
	"testing"
)

func bindingSettings() domain.DestinationBindingSettings {
	return domain.DestinationBindingSettings{DestinationType: domain.DestinationECS, Enabled: true, Locator: map[string]string{"account_id": "123456789012", "region": "us-east-1", "cluster": "test-cluster", "service": "test-service"}}
}

func TestDestinationBindingLifecycle(t *testing.T) {
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	org := f.organization
	admin := f.admin.ID
	member := f.requester.ID
	create := func(actor domain.UserID, environment domain.EnvironmentID, settings domain.DestinationBindingSettings) (domain.DestinationBinding, error) {
		return s.CreateDestinationBinding(ctx, actor, org, f.service.ID, environment, settings)
	}
	if _, err := create(member, f.required.ID, bindingSettings()); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member create: %v", err)
	}
	if _, err := create(admin, f.unbound.ID, bindingSettings()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unbound: %v", err)
	}
	invalid := bindingSettings()
	invalid.Locator["token"] = "canary"
	if _, err := create(admin, f.required.ID, invalid); !errors.Is(err, domain.ErrInvalidDestinationBinding) {
		t.Fatalf("invalid: %v", err)
	}
	pc, err := s.CreateProviderConnection(ctx, admin, org, providerSettings())
	if err != nil {
		t.Fatal(err)
	}
	withConnection := bindingSettings()
	withConnection.ExecutionConnectionID = &pc.ID
	if _, err := create(admin, f.required.ID, withConnection); !errors.Is(err, domain.ErrUnsupportedExecutionConnection) {
		t.Fatalf("source-only connection: %v", err)
	}
	if _, err := s.DisableProviderConnection(ctx, admin, org, pc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := create(admin, f.required.ID, withConnection); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("disabled connection: %v", err)
	}
	b, err := create(admin, f.required.ID, bindingSettings())
	if err != nil {
		t.Fatal(err)
	}
	if b.Current.Revision != 1 || b.Current.BindingID != b.ID || b.Current.CreatedBy != admin || !b.Current.Enabled {
		t.Fatalf("initial binding: %+v", b)
	}
	if _, err := create(admin, f.required.ID, bindingSettings()); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate pair: %v", err)
	}
	if _, err := s.ListDestinationBindings(ctx, member, org); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member list: %v", err)
	}
	if _, err := s.GetDestinationBinding(ctx, member, org, b.ID); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member get: %v", err)
	}
	if _, err := s.GetDestinationBindingRevision(ctx, member, org, b.ID, 1); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member history: %v", err)
	}
	if _, err := s.ReviseDestinationBinding(ctx, member, org, b.ID, 1, bindingSettings()); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member revise: %v", err)
	}
	if _, err := s.DisableDestinationBinding(ctx, member, org, b.ID, 1); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member disable: %v", err)
	}
	// Two concurrent updates with the same expected revision must have one winner.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, name := range []string{"new-a", "new-b"} {
		wg.Go(func() {
			settings := bindingSettings()
			settings.Locator["service"] = name
			_, err := s.ReviseDestinationBinding(ctx, admin, org, b.ID, 1, settings)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, domain.ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("unexpected concurrency results %d/%d", successes, conflicts)
	}
	current, err := s.GetDestinationBinding(ctx, admin, org, b.ID)
	if err != nil || current.Current.Revision != 2 {
		t.Fatalf("current=%+v err=%v", current, err)
	}
	disabled, err := s.DisableDestinationBinding(ctx, admin, org, b.ID, 2)
	if err != nil || disabled.Current.Enabled || disabled.Current.Revision != 3 {
		t.Fatalf("disable=%+v err=%v", disabled, err)
	}
	old, err := s.GetDestinationBindingRevision(ctx, admin, org, b.ID, 1)
	if err != nil || !old.Enabled || old.Locator["service"] != "test-service" {
		t.Fatalf("history=%+v err=%v", old, err)
	}
	list, err := s.ListDestinationBindings(ctx, admin, org)
	if err != nil || len(list) != 1 || list[0].Current.Enabled {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE destination_binding_revisions SET enabled=false WHERE binding_id=$1 AND revision=1`, b.ID); err == nil {
		t.Fatal("history mutable")
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE target_kind='destination_binding' AND target_id=$1 AND actor_id=$2 AND outcome='succeeded'`, b.ID, admin).Scan(&count); err != nil || count != 3 {
		t.Fatalf("audit count=%d err=%v", count, err)
	}
	const foreign domain.OrganizationID = "org_foreign"
	if _, err := s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'foreign','Foreign','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('foreign-admin',$1,$2,'admin','active',now())`, foreign, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDestinationBinding(ctx, admin, foreign, b.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign get: %v", err)
	}
	if _, err := s.GetDestinationBindingRevision(ctx, admin, foreign, b.ID, 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign history: %v", err)
	}
	if _, err := s.ReviseDestinationBinding(ctx, admin, foreign, b.ID, 3, bindingSettings()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign update: %v", err)
	}
	if _, err := s.CreateDestinationBinding(ctx, admin, foreign, f.service.ID, f.required.ID, bindingSettings()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign service/environment: %v", err)
	}
	foreignPC, err := s.CreateProviderConnection(ctx, admin, foreign, providerSettings())
	if err != nil {
		t.Fatal(err)
	}
	withConnection.ExecutionConnectionID = &foreignPC.ID
	if _, err := create(admin, f.independent.ID, withConnection); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign connection: %v", err)
	}
}

func TestDestinationBindingAuditRollback(t *testing.T) {
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	b, err := s.CreateDestinationBinding(ctx, f.admin.ID, f.organization, f.service.ID, f.required.ID, bindingSettings())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `CREATE FUNCTION fail_binding_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.target_kind='destination_binding' THEN RAISE EXCEPTION 'audit canary'; END IF; RETURN NEW; END; $$; CREATE TRIGGER fail_binding_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_binding_audit()`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateDestinationBinding(ctx, f.admin.ID, f.organization, f.service.ID, f.independent.ID, bindingSettings()); err == nil {
		t.Fatal("create succeeded without audit")
	}
	if _, err := s.ReviseDestinationBinding(ctx, f.admin.ID, f.organization, b.ID, 1, bindingSettings()); err == nil {
		t.Fatal("revision succeeded without audit")
	}
	if _, err := s.DisableDestinationBinding(ctx, f.admin.ID, f.organization, b.ID, 1); err == nil {
		t.Fatal("disable succeeded without audit")
	}
	current, err := s.GetDestinationBinding(ctx, f.admin.ID, f.organization, b.ID)
	if err != nil || current.Current.Revision != 1 || !current.Current.Enabled {
		t.Fatalf("rollback failed: %+v %v", current, err)
	}
	var bindings, revisions int
	if err := s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM destination_bindings),(SELECT count(*) FROM destination_binding_revisions)`).Scan(&bindings, &revisions); err != nil || bindings != 1 || revisions != 1 {
		t.Fatalf("partial rows %d/%d err=%v", bindings, revisions, err)
	}
}
