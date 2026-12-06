//go:build integration

package postgres

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestServiceDestinationReadHTTP(t *testing.T) {
	f := newLifecycleFixture(t)
	s, ctx, org := f.store, f.ctx, f.organization
	if err := s.SetTeamMembership(ctx, f.admin.ID, org, f.team.ID, f.requester.ID, domain.TeamViewer, domain.MembershipActive); err != nil {
		t.Fatal(err)
	}
	otherTeam, err := s.CreateTeam(ctx, f.admin.ID, org, "other-team", "Other")
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := s.CreateService(ctx, f.admin.ID, org, otherTeam.ID, nil, []domain.EnvironmentID{f.required.ID}, "hidden", "Hidden")
	if err != nil {
		t.Fatal(err)
	}
	empty, err := s.CreateService(ctx, f.admin.ID, org, f.team.ID, nil, []domain.EnvironmentID{f.required.ID}, "empty", "Empty")
	if err != nil {
		t.Fatal(err)
	}
	create := func(o domain.OrganizationID, svc domain.ServiceID, env domain.EnvironmentID, settings domain.DestinationBindingSettings) domain.DestinationBinding {
		t.Helper()
		b, err := s.CreateDestinationBinding(ctx, f.admin.ID, o, svc, env, settings)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	ecs := create(org, f.service.ID, f.required.ID, bindingSettings())
	kube := create(org, f.service.ID, f.independent.ID, domain.DestinationBindingSettings{DestinationType: domain.DestinationKubernetes, Enabled: true,
		Locator: map[string]string{"cluster_id": "private-cluster", "namespace": "apps", "workload_kind": "deployment", "workload_name": "website"}})
	s3 := create(org, f.service.ID, f.notRequired.ID, domain.DestinationBindingSettings{DestinationType: domain.DestinationS3, Enabled: true,
		Locator: map[string]string{"account_id": "123456789012", "region": "us-east-1", "bucket": "private-site-bucket", "prefix": "www"}})
	hiddenBinding := create(org, hidden.ID, f.required.ID, bindingSettings())
	revised := bindingSettings()
	revised.Locator["service"] = "changed-service"
	if _, err = s.ReviseDestinationBinding(ctx, f.admin.ID, org, ecs.ID, 1, revised); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DisableDestinationBinding(ctx, f.admin.ID, org, ecs.ID, 2); err != nil {
		t.Fatal(err)
	}
	const foreign domain.OrganizationID = "foreign_destination_org"
	if _, err = s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES($1,'foreign','Foreign','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES('foreign-dest-admin',$1,$2,'admin','active',now())`, foreign, f.admin.ID); err != nil {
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
	fb := create(foreign, fs.ID, fe.ID, bindingSettings())
	auth := machineHTTPHumanAuth{admin: f.admin.ID, member: f.requester.ID}
	h, err := api.NewHandler(org, s, auth)
	if err != nil {
		t.Fatal(err)
	}
	fh, err := api.NewHandler(foreign, s, auth)
	if err != nil {
		t.Fatal(err)
	}
	request := func(handler http.Handler, path, who string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if who != "" {
			r.Header.Set("Authorization", "Bearer "+who)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s got %d want %d: %s", who, path, w.Code, want, w.Body.String())
		}
		return w
	}
	base := "/v1/services/" + string(f.service.ID) + "/destination-bindings"
	hiddenBase := "/v1/services/" + string(hidden.ID) + "/destination-bindings"
	foreignBase := "/v1/services/" + string(fs.ID) + "/destination-bindings"
	revisionPath := func(base string, id domain.DestinationBindingID, rev int) string {
		return fmt.Sprintf("%s/%s/revisions/%d", base, id, rev)
	}
	type display struct {
		ID       domain.DestinationBindingID
		Revision int64
		Enabled  bool
		Display  map[string]string
	}
	assertReduced := func(w *httptest.ResponseRecorder) {
		t.Helper()
		for _, forbidden := range []string{"\"locator\"", "\"execution_connection_id\"", "\"created_by\"", "\"updated_by\"", "\"organization_id\"", "123456789012", "test-cluster", "private-cluster", "private-site-bucket", "credential_reference"} {
			if strings.Contains(w.Body.String(), forbidden) {
				t.Fatalf("reduced response leaked %s", forbidden)
			}
		}
	}
	for _, who := range []string{"synthetic-admin", "synthetic-member"} {
		w := request(h, base, who, 200)
		assertReduced(w)
		var got []display
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 3 {
			t.Fatal("invalid current list")
		}
		byID := map[domain.DestinationBindingID]display{}
		for _, d := range got {
			byID[d.ID] = d
		}
		if byID[ecs.ID].Revision != 3 || byID[ecs.ID].Enabled || byID[ecs.ID].Display["service"] != "changed-service" ||
			!reflect.DeepEqual(byID[kube.ID].Display, map[string]string{"namespace": "apps", "workload_kind": "deployment", "workload_name": "website"}) ||
			!reflect.DeepEqual(byID[s3.ID].Display, map[string]string{"region": "us-east-1", "prefix": "www"}) {
			t.Fatalf("bad projection %+v", byID)
		}
		old := request(h, revisionPath(base, ecs.ID, 1), who, 200)
		assertReduced(old)
		var oldDisplay display
		if json.Unmarshal(old.Body.Bytes(), &oldDisplay) != nil || oldDisplay.Revision != 1 || !oldDisplay.Enabled || oldDisplay.Display["service"] != "test-service" {
			t.Fatal("historical revision replaced by current")
		}
		request(h, revisionPath(base, ecs.ID, 4), who, 404)
		request(h, revisionPath(base, hiddenBinding.ID, 1), who, 404)
		request(h, revisionPath(base, fb.ID, 1), who, 404)
		request(h, foreignBase, who, 404)
		request(h, revisionPath(foreignBase, fb.ID, 1), who, 404)
		request(h, revisionPath(base, ecs.ID, 0), who, 400)
	}
	request(h, base, "", 401)
	request(h, base, "lpm1.synthetic", 401)
	if w := request(h, "/v1/services/"+string(empty.ID)+"/destination-bindings", "synthetic-member", 200); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatal("empty list not []")
	}
	request(h, hiddenBase, "synthetic-member", 404)
	request(h, revisionPath(hiddenBase, hiddenBinding.ID, 1), "synthetic-member", 404)
	request(h, hiddenBase, "synthetic-admin", 200)
	request(fh, foreignBase, "synthetic-member", 404)
	request(fh, foreignBase, "synthetic-admin", 200)
	// Full config remains admin-only, including history and inventory.
	adminBase := "/v1/destination-bindings"
	for _, path := range []string{adminBase, adminBase + "?limit=1", adminBase + "/" + string(ecs.ID), adminBase + "/" + string(ecs.ID) + "/revisions", adminBase + "/" + string(ecs.ID) + "/revisions/1"} {
		request(h, path, "synthetic-member", 403)
	}
	if w := request(h, adminBase+"/"+string(ecs.ID), "synthetic-admin", 200); !strings.Contains(w.Body.String(), "123456789012") || !strings.Contains(w.Body.String(), `"locator"`) {
		t.Fatal("admin contract lost locator")
	}
	type page struct {
		Items []json.RawMessage
		Next  *string `json:"next_after"`
	}
	readPage := func(path string) page {
		t.Helper()
		var p page
		w := request(h, path, "synthetic-admin", 200)
		if json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Items == nil {
			t.Fatal("bad page")
		}
		return p
	}
	var legacy []json.RawMessage
	if json.Unmarshal(request(h, adminBase, "synthetic-admin", 200).Body.Bytes(), &legacy) != nil || len(legacy) != 4 {
		t.Fatal("legacy list")
	}
	p := readPage(adminBase + "?limit=1")
	all := append([]json.RawMessage{}, p.Items...)
	for p.Next != nil {
		p = readPage(adminBase + "?limit=1&after=" + *p.Next)
		all = append(all, p.Items...)
	}
	if !reflect.DeepEqual(all, legacy) {
		t.Fatal("page order differs from legacy")
	}
	if p := readPage(adminBase + "?limit=100&service_id=" + string(f.service.ID) + "&enabled=false"); len(p.Items) != 1 || p.Next != nil || !strings.Contains(string(p.Items[0]), string(ecs.ID)) {
		t.Fatal("filters after pagination")
	}
	if p := readPage(adminBase + "?limit=1&environment_id=" + string(f.independent.ID)); len(p.Items) != 1 || p.Next != nil || !strings.Contains(string(p.Items[0]), string(kube.ID)) {
		t.Fatal("environment filter")
	}
	for _, query := range []string{"limit=0", "limit=101", "limit=1&limit=2", "after=", "after=unknown", "after=" + string(fb.ID), "limit=1&service_id=" + string(hidden.ID) + "&after=" + string(ecs.ID)} {
		request(h, adminBase+"?"+query, "synthetic-admin", 400)
	}
	// Enabled is a mutable filter, not part of the immutable cursor key.
	// Disabling the returned anchor must not invalidate continuation.
	enabledFirst := readPage(adminBase + "?limit=1&enabled=true")
	if enabledFirst.Next == nil || len(enabledFirst.Items) != 1 {
		t.Fatal("enabled page expected continuation")
	}
	var anchor struct {
		ID       domain.DestinationBindingID
		Revision int64
	}
	if json.Unmarshal(enabledFirst.Items[0], &anchor) != nil {
		t.Fatal("anchor decode")
	}
	if _, err := s.DisableDestinationBinding(ctx, f.admin.ID, org, anchor.ID, anchor.Revision); err != nil {
		t.Fatal(err)
	}
	enabledNext := readPage(adminBase + "?limit=1&enabled=true&after=" + *enabledFirst.Next)
	if len(enabledNext.Items) != 1 || strings.Contains(string(enabledNext.Items[0]), string(anchor.ID)) {
		t.Fatal("mutable filter invalidated cursor")
	}
	type revisionPage struct {
		Revisions []json.RawMessage
		Next      *int64 `json:"next_after_revision"`
	}
	revisions := adminBase + "/" + string(ecs.ID) + "/revisions"
	var r1, r2 revisionPage
	if json.Unmarshal(request(h, revisions+"?limit=2", "synthetic-admin", 200).Body.Bytes(), &r1) != nil || len(r1.Revisions) != 2 || r1.Next == nil || *r1.Next != 2 {
		t.Fatal("revision pagination first")
	}
	if json.Unmarshal(request(h, revisions+"?limit=2&after_revision=2", "synthetic-admin", 200).Body.Bytes(), &r2) != nil || len(r2.Revisions) != 1 || r2.Next != nil {
		t.Fatal("revision pagination second")
	}
	for i, item := range append(r1.Revisions, r2.Revisions...) {
		w := request(h, fmt.Sprintf("%s/%d", revisions, i+1), "synthetic-admin", 200)
		if strings.TrimSpace(w.Body.String()) != string(item) {
			t.Fatal("batch history differs from single revision")
		}
	}
	if w := request(h, revisions+"?after_revision=9223372036854775807", "synthetic-admin", 200); strings.TrimSpace(w.Body.String()) != `{"revisions":[],"next_after_revision":null}` {
		t.Fatal("overflow cursor")
	}
	if err := s.SetTeamMembership(ctx, f.admin.ID, org, f.team.ID, f.requester.ID, domain.TeamViewer, domain.MembershipSuspended); err != nil {
		t.Fatal(err)
	}
	request(h, base, "synthetic-member", 404)
	request(h, revisionPath(base, ecs.ID, 1), "synthetic-member", 404)
}
