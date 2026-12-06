//go:build integration

package postgres

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestServiceLifecycleHTTP(t *testing.T) {
	f := newLifecycleFixture(t)
	s, ctx, org := f.store, f.ctx, f.organization
	if err := s.SetTeamMembership(ctx, f.admin.ID, org, f.team.ID, f.requester.ID, domain.TeamDeveloper, domain.MembershipActive); err != nil {
		t.Fatal(err)
	}
	grantLifecycle(t, f, f.requester.ID, f.unbound.ID, domain.CapabilityRequestDeployment)
	pending := createLifecycleRequest(t, f, f.requester.ID, f.required.ID, f.release.ID, "pending-service")
	pending, _, err := s.LoadDeploymentRequest(ctx, pending.ID)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := s.CreateDestinationBinding(ctx, f.admin.ID, org, f.service.ID, f.required.ID, bindingSettings())
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.CreateMachineIdentity(ctx, f.admin.ID, org, "synthetic reporter")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterMachineSource(ctx, f.admin.ID, org, m.ID, domain.MachineSource{System: "ci", Instance: "fixture"}); err != nil {
		t.Fatal(err)
	}
	g, err := s.CreateMachineGrant(ctx, f.admin.ID, org, m.ID, domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID})
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := s.IssueMachineCredential(ctx, f.admin.ID, org, m.ID, []domain.MachineGrantID{g.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	h, err := api.NewHandler(org, s, machineHTTPHumanAuth{admin: f.admin.ID, member: f.requester.ID})
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, who, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if who != "" {
			r.Header.Set("Authorization", "Bearer "+who)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	req := func(method, path, who, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := request(method, path, who, body)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	admin, dev := "synthetic-admin", "synthetic-member"
	base := "/v1/services/" + string(f.service.ID)
	type projection struct {
		ID           domain.ServiceID
		Name, Slug   string
		OwningTeamID domain.TeamID `json:"owning_team_id"`
		Revision     int64
		Environments []domain.EnvironmentID `json:"environment_ids"`
		Requestable  []domain.EnvironmentID `json:"requestable_environment_ids"`
	}
	read := func(w *httptest.ResponseRecorder) projection {
		t.Helper()
		var p projection
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	initial := read(req("GET", base, dev, "", 200))
	if initial.Revision != 1 || slices.Contains(initial.Requestable, f.unbound.ID) {
		t.Fatalf("initial %+v", initial)
	}
	locator, _ := json.Marshal(bindingSettings().Locator)
	report := fmt.Sprintf(`{"schema":1,"source":{"system":"ci","instance":"fixture"},"run":{"id":"prior","attempt":1},"kind":"deploy","target":{"service":{"id":%q},"environment":{"id":%q}},"release":{"artifacts":[{"name":"image","type":"oci-image","digest":%q}],"sources":[{"repository_url":%q,"commit":%q}]},"destination":{"type":"aws-ecs","locator":%s},"binding":{"id":%q,"revision":1},"events":[{"event_id":"finished","sequence":1,"kind":"finished","occurred_at":%q,"data":{"result":"succeeded","destination_effect":"changed"}}]}`, f.service.ID, f.required.ID, f.release.ImageDigest, f.link.Repository.CanonicalURL, f.release.SourceCommit, locator, binding.ID, time.Now().UTC().Format(time.RFC3339Nano))
	var observation struct{ Observation struct{ ID string } }
	if err := json.Unmarshal(req("POST", "/v1/deployment-observations", token, report, 201).Body.Bytes(), &observation); err != nil || observation.Observation.ID == "" {
		t.Fatal("missing observation ID", err)
	}
	obPath := "/v1/deployment-observations/" + observation.Observation.ID
	beforeObs := req("GET", obPath, admin, "", 200).Body.String()
	beforeRelease := req("GET", base+"/releases/"+string(f.release.ID), admin, "", 200).Body.String()
	rename := `{"expected_revision":1,"name":"Renamed"}`
	add := func(revision int, env domain.EnvironmentID) string {
		return fmt.Sprintf(`{"expected_revision":%d,"environment_id":%q}`, revision, env)
	}
	req("PUT", base, "", rename, 401)
	req("PUT", base, token, rename, 401)
	req("PUT", base, dev, `{"expected_revision":1,"name":"X","slug":"changed"}`, 400)
	req("PUT", base, dev, `{"expected_revision":0,"name":"X"}`, 400)
	req("PUT", base, dev, `{"expected_revision":1,"name":" "}`, 400)
	req("POST", base+"/environments", dev, add(1, f.unbound.ID), 403)
	renamed := read(req("PUT", base, dev, rename, 200))
	if renamed.Revision != 2 || renamed.Name != "Renamed" || renamed.Slug != initial.Slug || renamed.ID != initial.ID || renamed.OwningTeamID != initial.OwningTeamID || !reflect.DeepEqual(renamed.Environments, initial.Environments) {
		t.Fatalf("rename %+v", renamed)
	}
	req("PUT", base, admin, rename, 409)
	req("PUT", base, admin, `{"expected_revision":2,"name":"Renamed"}`, 200)
	added := read(req("POST", base+"/environments", admin, add(2, f.unbound.ID), 200))
	if added.Revision != 3 || !slices.Contains(added.Environments, f.unbound.ID) || slices.Contains(added.Requestable, f.unbound.ID) {
		t.Fatalf("added %+v", added)
	}
	req("POST", base+"/environments", admin, add(2, f.unbound.ID), 409)
	duplicate := read(req("POST", base+"/environments", admin, add(3, f.unbound.ID), 200))
	if !reflect.DeepEqual(added, duplicate) {
		t.Fatalf("duplicate %+v", duplicate)
	}
	if !slices.Contains(read(req("GET", base, dev, "", 200)).Requestable, f.unbound.ID) {
		t.Fatal("existing grant not reflected")
	}
	if auditActionCount(t, f, "service.rename") != 1 || auditActionCount(t, f, "service.environment.add") != 1 {
		t.Fatal("unexpected audit counts")
	}
	if req("GET", obPath, admin, "", 200).Body.String() != beforeObs || req("GET", base+"/releases/"+string(f.release.ID), admin, "", 200).Body.String() != beforeRelease {
		t.Fatal("history changed")
	}
	if got, err := s.GetDestinationBinding(ctx, f.admin.ID, org, binding.ID); err != nil || !reflect.DeepEqual(got, binding) {
		t.Fatalf("binding changed: %v", err)
	}
	if got, _, err := s.LoadDeploymentRequest(ctx, pending.ID); err != nil || !reflect.DeepEqual(got, pending) {
		t.Fatalf("request changed: %v", err)
	}
	if err := s.SetTeamMembership(ctx, f.admin.ID, org, f.team.ID, f.requester.ID, domain.TeamViewer, domain.MembershipActive); err != nil {
		t.Fatal(err)
	}
	req("PUT", base, dev, `{"expected_revision":3,"name":"Denied"}`, 403)
	extra, err := s.CreateEnvironment(ctx, f.admin.ID, org, "extra", "Extra", domain.ApprovalNotRequired)
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan int, 2)
	go func() { ch <- request("PUT", base, admin, `{"expected_revision":3,"name":"Concurrent"}`).Code }()
	go func() { ch <- request("POST", base+"/environments", admin, add(3, extra.ID)).Code }()
	a, b := <-ch, <-ch
	if !((a == 200 && b == 409) || (a == 409 && b == 200)) {
		t.Fatalf("concurrent status %d,%d", a, b)
	}
	state := read(req("GET", base, admin, "", 200))
	if state.Revision != 4 || (state.Name == "Concurrent") == slices.Contains(state.Environments, extra.ID) {
		t.Fatalf("concurrent state %+v", state)
	}
	if auditActionCount(t, f, "service.rename")+auditActionCount(t, f, "service.environment.add") != 3 {
		t.Fatal("concurrent audit count")
	}
	// Trigger a late transaction failure for both operations; neither may persist.
	rollbackEnv, err := s.CreateEnvironment(ctx, f.admin.ID, org, "rollback", "Rollback", domain.ApprovalNotRequired)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `CREATE FUNCTION fail_service_lifecycle_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action IN ('service.rename','service.environment.add') THEN RAISE EXCEPTION 'synthetic audit failure'; END IF; RETURN NEW; END; $$; CREATE TRIGGER fail_lifecycle_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_service_lifecycle_audit()`); err != nil {
		t.Fatal(err)
	}
	req("PUT", base, admin, `{"expected_revision":4,"name":"Rolled back"}`, 500)
	req("POST", base+"/environments", admin, add(4, rollbackEnv.ID), 500)
	if after := read(req("GET", base, admin, "", 200)); !reflect.DeepEqual(after, state) {
		t.Fatalf("rollback changed state %+v", after)
	}
	if auditActionCount(t, f, "service.rename")+auditActionCount(t, f, "service.environment.add") != 3 {
		t.Fatal("rollback audit count")
	}
	const foreign domain.OrganizationID = "org_foreign_lifecycle"
	if _, err := s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'foreign','Foreign','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('foreign-lifecycle-admin',$1,$2,'admin','active',now())`, foreign, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	ft, err := s.CreateTeam(ctx, f.admin.ID, foreign, "foreign-team", "Foreign Team")
	if err != nil {
		t.Fatal(err)
	}
	fe, err := s.CreateEnvironment(ctx, f.admin.ID, foreign, "foreign-env", "Foreign Env", domain.ApprovalNotRequired)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := s.CreateService(ctx, f.admin.ID, foreign, ft.ID, nil, []domain.EnvironmentID{fe.ID}, "foreign-service", "Foreign Service")
	if err != nil {
		t.Fatal(err)
	}
	req("POST", base+"/environments", admin, add(4, fe.ID), 404)
	req("PUT", "/v1/services/"+string(fs.ID), admin, rename, 403)
	req("POST", "/v1/services/"+string(fs.ID)+"/environments", admin, add(1, f.unbound.ID), 403)
}

func TestServiceLifecycleMigration(t *testing.T) {
	s := integrationStore(t)
	applyMigrationsThrough(t, s, 20)
	ctx := t.Context()
	org := domain.OrganizationID("org_legacy")
	admin, err := s.BootstrapOrganization(ctx, org, "legacy", "Legacy", "https://issuer.example", "admin")
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, admin.ID, org, "team", "Team")
	if err != nil {
		t.Fatal(err)
	}
	env, err := s.CreateEnvironment(ctx, admin.ID, org, "env", "Env", domain.ApprovalNotRequired)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := s.CreateService(ctx, admin.ID, org, team.ID, nil, []domain.EnvironmentID{env.ID}, "service", "Service")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	var revision int64
	var name string
	if err := s.pool.QueryRow(t.Context(), `SELECT revision,name FROM services WHERE id=$1`, svc.ID).Scan(&revision, &name); err != nil || revision != 1 || name != "Service" {
		t.Fatalf("migration revision=%d name=%q err=%v", revision, name, err)
	}
}
