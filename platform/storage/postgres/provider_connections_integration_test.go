//go:build integration

package postgres

import (
	"errors"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func providerSettings() domain.ProviderConnectionSettings {
	return domain.ProviderConnectionSettings{Name: "Corporate GitHub", ProviderType: "github", Enabled: true, Configuration: map[string]string{"app_id": "123", "endpoint": "https://api.github.com"}, CredentialReferences: map[string]domain.CredentialReference{"private_key": "file:/run/secrets/app.pem"}}
}

func TestProviderConnectionPersistence(t *testing.T) {
	ctx := t.Context()
	store := integrationStore(t)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	const org domain.OrganizationID = "org_provider"
	admin, err := store.BootstrapOrganization(ctx, org, "providers", "Providers", "https://issuer.example", "admin")
	if err != nil {
		t.Fatal(err)
	}
	member, err := store.ProvisionUser(ctx, admin.ID, org, "https://issuer.example", "member", domain.OrganizationMember)
	if err != nil {
		t.Fatal(err)
	}
	const otherOrg domain.OrganizationID = "org_other"
	otherAdmin, err := store.ProvisionUser(ctx, admin.ID, org, "https://issuer.example", "other-admin", domain.OrganizationMember)
	if err != nil {
		t.Fatal(err)
	}
	// Bootstrap is intentionally single-organization; seed the foreign scope
	// directly, as the integration harness does for boundary fixtures.
	if _, err := store.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'other','Other','active',now())`, otherOrg); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('other-membership',$1,$2,'admin','active',now())`, otherOrg, otherAdmin.ID); err != nil {
		t.Fatal(err)
	}
	settings := providerSettings()
	first, err := store.CreateProviderConnection(ctx, admin.ID, org, settings)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CreateProviderConnection(ctx, admin.ID, org, settings)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID || first.ID == "" || first.OrganizationID != org || first.CreatedBy != admin.ID || first.UpdatedBy != admin.ID || first.CreatedAt.IsZero() || !first.UpdatedAt.Equal(first.CreatedAt) {
		t.Fatalf("bad identity or metadata: %+v", first)
	}
	// Same type, configuration, and display name are allowed; identity is the ID.
	list, err := store.ListProviderConnections(ctx, admin.ID, org)
	if err != nil || len(list) != 2 {
		t.Fatalf("list count=%d err=%v", len(list), err)
	}
	empty, err := store.ListProviderConnections(ctx, otherAdmin.ID, otherOrg)
	if err != nil || len(empty) != 0 {
		t.Fatalf("cross-org list=%v err=%v", empty, err)
	}
	for _, id := range []domain.ProviderConnectionID{first.ID, "missing"} {
		if _, err := store.GetProviderConnection(ctx, otherAdmin.ID, otherOrg, id); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("cross-org get=%v", err)
		}
		if _, err := store.UpdateProviderConnection(ctx, otherAdmin.ID, otherOrg, id, settings); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("cross-org update=%v", err)
		}
		if _, err := store.DisableProviderConnection(ctx, otherAdmin.ID, otherOrg, id); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("cross-org disable=%v", err)
		}
	}
	// Test repository authorization independently of HTTP authorization.
	assertDenied := func(actor domain.UserID) {
		t.Helper()
		if _, e := store.CreateProviderConnection(ctx, actor, org, settings); !errors.Is(e, domain.ErrAccessDenied) {
			t.Fatalf("create authorization=%v", e)
		}
		if _, e := store.ListProviderConnections(ctx, actor, org); !errors.Is(e, domain.ErrAccessDenied) {
			t.Fatalf("list authorization=%v", e)
		}
		if _, e := store.GetProviderConnection(ctx, actor, org, first.ID); !errors.Is(e, domain.ErrAccessDenied) {
			t.Fatalf("get authorization=%v", e)
		}
		if _, e := store.UpdateProviderConnection(ctx, actor, org, first.ID, settings); !errors.Is(e, domain.ErrAccessDenied) {
			t.Fatalf("update authorization=%v", e)
		}
		if _, e := store.DisableProviderConnection(ctx, actor, org, first.ID); !errors.Is(e, domain.ErrAccessDenied) {
			t.Fatalf("disable authorization=%v", e)
		}
	}
	assertDenied(member.ID)
	assertDenied(otherAdmin.ID)
	_, err = store.pool.Exec(ctx, `INSERT INTO provider_connections SELECT * FROM provider_connections WHERE id=$1`, first.ID)
	if !errors.Is(translateConstraintError(err), domain.ErrConflict) {
		t.Fatalf("duplicate identity=%v", err)
	}
	// Updating with another active administrator preserves creation metadata.
	editor, err := store.ProvisionUser(ctx, admin.ID, org, "https://issuer.example", "editor", domain.OrganizationAdmin)
	if err != nil {
		t.Fatal(err)
	}
	settings.Name = "Rotated GitHub"
	settings.CredentialReferences["private_key"] = "env:ROTATED_KEY"
	updated, err := store.UpdateProviderConnection(ctx, editor.ID, org, first.ID, settings)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != first.ID || updated.Name != settings.Name || updated.UpdatedBy != editor.ID || updated.CreatedBy != admin.ID || !updated.CreatedAt.Equal(first.CreatedAt) || updated.UpdatedAt.Before(first.UpdatedAt) {
		t.Fatalf("update metadata=%+v", updated)
	}
	for range 2 {
		disabled, err := store.DisableProviderConnection(ctx, admin.ID, org, first.ID)
		if err != nil || disabled.Enabled {
			t.Fatalf("disable=%+v err=%v", disabled, err)
		}
	}
	got, err := store.GetProviderConnection(ctx, admin.ID, org, first.ID)
	if err != nil || got.Enabled || got.CredentialReferences["private_key"] != "env:ROTATED_KEY" {
		t.Fatalf("disabled get=%+v err=%v", got, err)
	}
	list, err = store.ListProviderConnections(ctx, admin.ID, org)
	if err != nil || len(list) != 2 || list[0].Enabled {
		t.Fatalf("disabled listing=%+v err=%v", list, err)
	}
	settings.Enabled = true
	if got, err = store.UpdateProviderConnection(ctx, admin.ID, org, first.ID, settings); err != nil || !got.Enabled {
		t.Fatalf("reenable=%+v err=%v", got, err)
	}
	var auditCount int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE target_kind='provider_connection' AND organization_id=$1 AND outcome='succeeded' AND actor_id IS NOT NULL`, org).Scan(&auditCount); err != nil || auditCount != 6 {
		t.Fatalf("audit count=%d err=%v", auditCount, err)
	}
	for _, action := range []string{"provider_connection.create", "provider_connection.update", "provider_connection.disable"} {
		var count int
		if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1 AND action=$2 AND target_kind='provider_connection'`, org, action).Scan(&count); err != nil || count != 2 {
			t.Fatalf("audit action %s count=%d err=%v", action, count, err)
		}
	}
	var auditText string
	if err := store.pool.QueryRow(ctx, `SELECT string_agg(row_to_json(a)::text, '') FROM audit_events a WHERE target_kind='provider_connection'`).Scan(&auditText); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"ROTATED_KEY", "app.pem", "api.github.com", "Rotated GitHub"} {
		if strings.Contains(auditText, forbidden) {
			t.Fatal("audit contains settings or references")
		}
	}
	if _, err := store.pool.Exec(ctx, `UPDATE users SET status='suspended' WHERE id=$1`, admin.ID); err != nil {
		t.Fatal(err)
	}
	assertDenied(admin.ID)
	if _, err := store.pool.Exec(ctx, `UPDATE users SET status='active' WHERE id=$1;`, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE organization_memberships SET status='suspended' WHERE organization_id=$1 AND user_id=$2`, org, admin.ID); err != nil {
		t.Fatal(err)
	}
	assertDenied(admin.ID)
	if _, err := store.pool.Exec(ctx, `UPDATE organization_memberships SET status='active' WHERE organization_id=$1 AND user_id=$2`, org, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE organizations SET status='archived' WHERE id=$1`, org); err != nil {
		t.Fatal(err)
	}
	assertDenied(admin.ID)
}

func TestProviderConnectionValidationAndAuditRollback(t *testing.T) {
	ctx := t.Context()
	store := integrationStore(t)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	const org domain.OrganizationID = "org_provider"
	admin, err := store.BootstrapOrganization(ctx, org, "providers", "Providers", "https://issuer.example", "admin")
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.CreateProviderConnection(ctx, admin.ID, org, providerSettings())
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*domain.ProviderConnectionSettings){
		func(s *domain.ProviderConnectionSettings) { s.Configuration["password"] = "raw-secret-canary" },
		func(s *domain.ProviderConnectionSettings) {
			s.CredentialReferences["private_key"] = "raw-secret-canary"
		},
		func(s *domain.ProviderConnectionSettings) {
			s.Configuration["endpoint"] = "https://raw-secret-canary@api.github.com"
		},
		func(s *domain.ProviderConnectionSettings) { s.ProviderType = "unsupported" },
		func(s *domain.ProviderConnectionSettings) { s.Configuration = nil },
	} {
		settings := providerSettings()
		mutate(&settings)
		_, createErr := store.CreateProviderConnection(ctx, admin.ID, org, settings)
		_, updateErr := store.UpdateProviderConnection(ctx, admin.ID, org, first.ID, settings)
		for _, err := range []error{createErr, updateErr} {
			if err == nil || strings.Contains(err.Error(), "raw-secret-canary") {
				t.Fatalf("unsafe validation result=%v", err)
			}
		}
	}
	// An audit trigger deliberately includes a canary in its error. Every write
	// must roll back and return a fixed error without that database message.
	if _, err := store.pool.Exec(ctx, `CREATE FUNCTION fail_provider_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.target_kind='provider_connection' THEN RAISE EXCEPTION 'raw-secret-canary'; END IF; RETURN NEW; END; $$; CREATE TRIGGER fail_provider_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_provider_audit()`); err != nil {
		t.Fatal(err)
	}
	settings := providerSettings()
	settings.Name = "Must roll back"
	_, createErr := store.CreateProviderConnection(ctx, admin.ID, org, settings)
	_, updateErr := store.UpdateProviderConnection(ctx, admin.ID, org, first.ID, settings)
	_, disableErr := store.DisableProviderConnection(ctx, admin.ID, org, first.ID)
	for _, err := range []error{createErr, updateErr, disableErr} {
		if err == nil || strings.Contains(err.Error(), "raw-secret-canary") {
			t.Fatalf("unsafe rollback result=%v", err)
		}
	}
	got, err := store.GetProviderConnection(ctx, admin.ID, org, first.ID)
	if err != nil || got.Name != first.Name || !got.Enabled || !got.UpdatedAt.Equal(first.UpdatedAt) {
		t.Fatalf("partial update survived: %+v err=%v", got, err)
	}
	var count, audits int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM provider_connections`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE target_kind='provider_connection'`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if count != 1 || audits != 1 {
		t.Fatalf("partial records: connections=%d audits=%d", count, audits)
	}
	var persisted string
	if err := store.pool.QueryRow(ctx, `SELECT row_to_json(c)::text FROM provider_connections c WHERE id=$1`, first.ID).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(persisted, "raw-secret-canary") {
		t.Fatal("secret persisted")
	}
}
