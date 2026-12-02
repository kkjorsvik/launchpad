//go:build integration

package postgres

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func kubernetesBindingSettings() domain.DestinationBindingSettings {
	return domain.DestinationBindingSettings{DestinationType: domain.DestinationKubernetes, Enabled: true, Locator: map[string]string{"cluster_id": "home-k3s", "namespace": "sites", "workload_kind": "deployment", "workload_name": "website"}}
}
func s3BindingSettings() domain.DestinationBindingSettings {
	return domain.DestinationBindingSettings{DestinationType: domain.DestinationS3, Enabled: true, Locator: map[string]string{"account_id": "123456789012", "region": "us-east-1", "bucket": "example-site", "prefix": ""}}
}

func TestDestinationTypesRevisionLifecycle(t *testing.T) {
	for _, test := range []struct {
		name               string
		initial, alternate func() domain.DestinationBindingSettings
	}{
		{"kubernetes", kubernetesBindingSettings, s3BindingSettings},
		{"s3", s3BindingSettings, kubernetesBindingSettings},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newLifecycleFixture(t)
			s := f.store
			ctx := f.ctx
			org := f.organization
			admin := f.admin.ID
			initial := test.initial()
			invalid := test.initial()
			invalid.Locator["credential"] = "canary"
			if _, err := s.CreateDestinationBinding(ctx, admin, org, f.service.ID, f.required.ID, invalid); !errors.Is(err, domain.ErrInvalidDestinationBinding) {
				t.Fatalf("invalid create: %v", err)
			}
			if _, err := s.CreateDestinationBinding(ctx, f.requester.ID, org, f.service.ID, f.required.ID, initial); !errors.Is(err, domain.ErrAccessDenied) {
				t.Fatalf("unauthorized create: %v", err)
			}
			b, err := s.CreateDestinationBinding(ctx, admin, org, f.service.ID, f.required.ID, initial)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(b.Current.DestinationBindingSettings, initial) {
				t.Fatalf("initial roundtrip: %+v", b.Current)
			}
			if _, err := s.ReviseDestinationBinding(ctx, admin, org, b.ID, 1, invalid); !errors.Is(err, domain.ErrInvalidDestinationBinding) {
				t.Fatalf("invalid revise: %v", err)
			}
			if _, err := s.ReviseDestinationBinding(ctx, f.requester.ID, org, b.ID, 1, test.alternate()); !errors.Is(err, domain.ErrAccessDenied) {
				t.Fatalf("unauthorized revise: %v", err)
			}
			// Changing destination types is a new revision, not a different binding.
			var wg sync.WaitGroup
			results := make(chan error, 2)
			for _, replacement := range []domain.DestinationBindingSettings{test.alternate(), bindingSettings()} {
				wg.Go(func() { _, err := s.ReviseDestinationBinding(ctx, admin, org, b.ID, 1, replacement); results <- err })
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
				t.Fatalf("concurrent results %d/%d", successes, conflicts)
			}
			alternate := test.alternate()
			updated, err := s.ReviseDestinationBinding(ctx, admin, org, b.ID, 2, alternate)
			if err != nil || updated.Current.Revision != 3 || !reflect.DeepEqual(updated.Current.DestinationBindingSettings, alternate) {
				t.Fatalf("type change=%+v err=%v", updated, err)
			}
			disabled, err := s.DisableDestinationBinding(ctx, admin, org, b.ID, 3)
			if err != nil || disabled.Current.Enabled || disabled.Current.Revision != 4 {
				t.Fatalf("disable=%+v err=%v", disabled, err)
			}
			alternate.Enabled = false
			if !reflect.DeepEqual(disabled.Current.DestinationBindingSettings, alternate) {
				t.Fatal("disable modified locator")
			}
			historical, err := s.GetDestinationBindingRevision(ctx, admin, org, b.ID, 1)
			if err != nil || !reflect.DeepEqual(historical.DestinationBindingSettings, initial) {
				t.Fatalf("history=%+v err=%v", historical, err)
			}
			if _, err := s.pool.Exec(ctx, `UPDATE destination_binding_revisions SET locator='{}' WHERE binding_id=$1 AND revision=1`, b.ID); err == nil {
				t.Fatal("historical locator mutable")
			}
			list, err := s.ListDestinationBindings(ctx, admin, org)
			if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0].Current.DestinationBindingSettings, alternate) {
				t.Fatalf("list=%+v err=%v", list, err)
			}
			const foreign domain.OrganizationID = "org_other"
			if _, err := s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'other','Other','active',now())`, foreign); err != nil {
				t.Fatal(err)
			}
			if _, err := s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('foreign-admin',$1,$2,'admin','active',now())`, foreign, admin); err != nil {
				t.Fatal(err)
			}
			if _, err := s.GetDestinationBinding(ctx, admin, foreign, b.ID); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("foreign read: %v", err)
			}
			if _, err := s.GetDestinationBindingRevision(ctx, admin, foreign, b.ID, 1); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("foreign history: %v", err)
			}
			if _, err := s.ReviseDestinationBinding(ctx, admin, foreign, b.ID, 4, initial); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("foreign revise: %v", err)
			}
			if _, err := s.pool.Exec(ctx, `CREATE FUNCTION fail_type_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.target_kind='destination_binding' THEN RAISE EXCEPTION 'audit canary'; END IF; RETURN NEW; END; $$; CREATE TRIGGER fail_type_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_type_audit()`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ReviseDestinationBinding(ctx, admin, org, b.ID, 4, initial); err == nil {
				t.Fatal("audit rollback failed")
			}
			current, err := s.GetDestinationBinding(ctx, admin, org, b.ID)
			if err != nil || current.Current.Revision != 4 || current.Current.Enabled {
				t.Fatalf("partial mutation=%+v err=%v", current, err)
			}
			if _, err := s.GetDestinationBindingRevision(ctx, admin, org, b.ID, 5); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("partial revision: %v", err)
			}
			var count int
			if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE target_kind='destination_binding' AND target_id=$1 AND actor_id=$2 AND outcome='succeeded'`, b.ID, admin).Scan(&count); err != nil || count != 4 {
				t.Fatalf("audit count=%d err=%v", count, err)
			}
		})
	}
}
