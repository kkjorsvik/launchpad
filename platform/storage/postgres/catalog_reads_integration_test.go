//go:build integration

package postgres

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestCatalogReadHTTP(t *testing.T) {
	f := newLifecycleFixture(t)
	s, ctx, org := f.store, f.ctx, f.organization
	if err := s.SetTeamMembership(ctx, f.admin.ID, org, f.team.ID, f.requester.ID, domain.TeamViewer, domain.MembershipActive); err != nil {
		t.Fatal(err)
	}
	project, err := s.CreateProject(ctx, f.admin.ID, org, "visible", "Visible Project")
	if err != nil {
		t.Fatal(err)
	}
	hiddenProject, err := s.CreateProject(ctx, f.admin.ID, org, "hidden", "Hidden Project")
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := s.CreateProject(ctx, f.admin.ID, org, "orphan", "Orphan Project")
	if err != nil {
		t.Fatal(err)
	}
	otherTeam, err := s.CreateTeam(ctx, f.admin.ID, org, "other", "Other Team")
	if err != nil {
		t.Fatal(err)
	}
	visible, err := s.CreateService(ctx, f.admin.ID, org, f.team.ID, &project.ID, []domain.EnvironmentID{f.required.ID}, "website", "Website")
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := s.CreateService(ctx, f.admin.ID, org, otherTeam.ID, &hiddenProject.ID, nil, "private", "Private")
	if err != nil {
		t.Fatal(err)
	}
	empty, err := s.CreateService(ctx, f.admin.ID, org, f.team.ID, nil, nil, "empty", "Empty")
	if err != nil {
		t.Fatal(err)
	}
	// Deterministic tied timestamps are seeded through the established legacy
	// INSERT trigger; no immutability constraint is modified.
	const digest = "sha256:"
	tie := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	insert := func(tenant domain.OrganizationID, service domain.ServiceID, id string, timestamp time.Time) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, `INSERT INTO releases(id,organization_id,service_id,source_commit,image_digest,created_by,created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, id, tenant, service, strings.Repeat("a", 40), digest+strings.Repeat("b", 64), f.admin.ID, timestamp); err != nil {
			t.Fatal(err)
		}
	}
	for i := 26; i >= 0; i-- {
		insert(org, visible.ID, fmt.Sprintf("rel_tie_%02d", i), tie)
	}
	insert(org, hidden.ID, "rel_hidden", tie)
	machine, err := s.CreateMachineIdentity(ctx, f.admin.ID, org, "fixture reporter")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.RegisterMachineSource(ctx, f.admin.ID, org, machine.ID, domain.MachineSource{System: "ci", Instance: "fixture"}); err != nil {
		t.Fatal(err)
	}
	grant, err := s.CreateMachineGrant(ctx, f.admin.ID, org, machine.ID, domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: visible.ID})
	if err != nil {
		t.Fatal(err)
	}
	cred, token, err := s.IssueMachineCredential(ctx, f.admin.ID, org, machine.ID, []domain.MachineGrantID{grant.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	principal, err := s.AuthenticateMachineCredential(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	typed, err := s.CreateMachineRelease(ctx, principal, visible.ID, strings.Repeat("c", 40), nil, "", []domain.ArtifactSpec{
		{Name: "image", Type: domain.ArtifactOCIImage, Digest: digest + strings.Repeat("d", 64), MediaType: "application/vnd.oci.image.manifest.v1+json", Locator: map[string]string{"registry": "registry.example.com", "repository": "example/site"}},
		{Name: "site", Type: domain.ArtifactStaticBundle, Digest: digest + strings.Repeat("e", 64), MediaType: "application/zip", Locator: map[string]string{"bucket": "fixture-bucket", "key": "site.zip", "version_id": "v1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	const foreign domain.OrganizationID = "org_foreign_catalog"
	if _, err = s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES($1,'foreign','Foreign','active',now());
	`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES('foreign-catalog-admin',$1,$2,'admin','active',now())`, foreign, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	ft, err := s.CreateTeam(ctx, f.admin.ID, foreign, "foreign-team", "Foreign Team")
	if err != nil {
		t.Fatal(err)
	}
	fp, err := s.CreateProject(ctx, f.admin.ID, foreign, "foreign-project", "Foreign Project")
	if err != nil {
		t.Fatal(err)
	}
	fs, err := s.CreateService(ctx, f.admin.ID, foreign, ft.ID, &fp.ID, nil, "foreign-service", "Foreign Service")
	if err != nil {
		t.Fatal(err)
	}
	insert(foreign, fs.ID, "rel_foreign", tie)
	auth := machineHTTPHumanAuth{admin: f.admin.ID, member: f.requester.ID}
	h, err := api.NewHandler(org, s, auth)
	if err != nil {
		t.Fatal(err)
	}
	fh, err := api.NewHandler(foreign, s, auth)
	if err != nil {
		t.Fatal(err)
	}
	request := func(handler http.Handler, path, credential string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if credential != "" {
			r.Header.Set("Authorization", "Bearer "+credential)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), token) {
			t.Fatalf("%s: got %d want %d body=%s", path, w.Code, want, w.Body.String())
		}
		return w
	}
	base := "/v1/services/" + string(visible.ID)
	list := base + "/releases"
	hiddenBase := "/v1/services/" + string(hidden.ID)
	foreignBase := "/v1/services/" + string(fs.ID)
	for _, who := range []string{"synthetic-admin", "synthetic-member"} {
		request(h, base, who, 200)
		request(h, base+"/releases/"+string(typed.ID), who, 200)
		request(h, base+"/releases/rel_missing", who, 404)
		request(h, base+"/releases/rel_hidden", who, 404)
		request(h, foreignBase, who, 404)
		request(h, base+"/releases/rel_foreign", who, 404)
		request(h, list+"?limit=2&after=rel_foreign", who, 400)
		request(h, list+"?limit=2&after=rel_hidden", who, 400)
		request(h, list+"?limit=2&after=rel_missing", who, 400)
		for _, bad := range []string{"limit=0", "limit=101", "limit=2&limit=3", "after=", "limit=2&unknown=1"} {
			request(h, list+"?"+bad, who, 400)
		}
	}
	request(h, hiddenBase, "synthetic-member", 404)
	request(h, hiddenBase+"/releases/rel_hidden", "synthetic-member", 404)
	request(h, hiddenBase+"/releases?limit=1", "synthetic-member", 403)
	request(h, hiddenBase+"/releases", "synthetic-member", 403)
	request(h, hiddenBase+"/releases/rel_hidden", "synthetic-admin", 200)
	request(h, list, "", 401)
	request(h, list+"?limit=1", token, 401)
	request(fh, foreignBase+"/releases/rel_foreign", "synthetic-admin", 200)
	request(fh, base, "synthetic-member", 401)
	request(fh, foreignBase+"/releases?limit=1", "synthetic-member", 401)

	type page struct {
		Items []json.RawMessage
		Next  *string `json:"next_after"`
	}
	readPage := func(path string) page {
		t.Helper()
		var p page
		w := request(h, path, "synthetic-member", 200)
		if json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Items == nil {
			t.Fatalf("invalid page: %s", w.Body.String())
		}
		return p
	}
	var legacy []json.RawMessage
	if err := json.Unmarshal(request(h, list, "synthetic-member", 200).Body.Bytes(), &legacy); err != nil || len(legacy) != 28 {
		t.Fatalf("legacy length=%d err=%v", len(legacy), err)
	}
	var detail map[string]any
	if err := json.Unmarshal(request(h, list+"/"+string(typed.ID), "synthetic-member", 200).Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail["created_by_machine_id"] != string(machine.ID) || detail["created_by_credential_id"] != string(cred.ID) || len(detail["artifacts"].([]any)) != 2 {
		t.Fatal("typed actor/artifact projection changed")
	}
	var legacyFirst map[string]any
	_ = json.Unmarshal(legacy[0], &legacyFirst)
	if !reflect.DeepEqual(detail, legacyFirst) {
		t.Fatal("detail differs from legacy list")
	}
	// A linked source snapshot on the lifecycle service must also be identical.
	w := request(h, "/v1/services/"+string(f.service.ID)+"/releases/"+string(f.release.ID), "synthetic-member", 200)
	var linked map[string]any
	if json.Unmarshal(w.Body.Bytes(), &linked) != nil || len(linked["sources"].([]any)) != 1 {
		t.Fatal("linked source snapshot omitted")
	}
	first := readPage(list + "?limit=4")
	if len(first.Items) != 4 || first.Next == nil || !reflect.DeepEqual(first.Items, legacy[:4]) {
		t.Fatal("first page ordering")
	}
	// Insert a newer immutable release between page reads. Continuation
	// starts after the original anchor rather than offsetting into new data.
	insert(org, visible.ID, "rel_newer", time.Now().Add(time.Hour))
	all := append([]json.RawMessage{}, first.Items...)
	next := first.Next
	for next != nil {
		p := readPage(list + "?limit=4&after=" + *next)
		all = append(all, p.Items...)
		next = p.Next
	}
	if !reflect.DeepEqual(all, legacy) {
		t.Fatal("keyset pages skipped or duplicated releases")
	}
	if p := readPage(list + "?after=rel_newer"); len(p.Items) != 25 || p.Next == nil {
		t.Fatal("default limit not applied")
	}
	if p := readPage(list + "?limit=100"); len(p.Items) != 29 || p.Next != nil {
		t.Fatal("max page not terminal")
	}
	if p := readPage(list + "?after=rel_tie_26"); len(p.Items) != 0 || p.Next != nil {
		t.Fatal("last cursor not empty")
	}
	request(h, "/v1/services/"+string(empty.ID)+"/releases?limit=1", "synthetic-member", 200)
	type item struct {
		ID   string
		Name string
		Slug string
	}
	type metadata struct{ Teams, Projects []item }
	getMetadata := func(handler http.Handler, credential string) metadata {
		t.Helper()
		var m metadata
		w := request(handler, "/v1/catalog-metadata", credential, 200)
		if json.Unmarshal(w.Body.Bytes(), &m) != nil || m.Teams == nil || m.Projects == nil {
			t.Fatalf("invalid metadata: %s", w.Body.String())
		}
		return m
	}
	ids := func(items []item) []string {
		out := make([]string, 0, len(items))
		for _, i := range items {
			out = append(out, i.ID)
		}
		sort.Strings(out)
		return out
	}
	member := getMetadata(h, "synthetic-member")
	if !reflect.DeepEqual(ids(member.Teams), []string{string(f.team.ID)}) || !reflect.DeepEqual(ids(member.Projects), []string{string(project.ID)}) {
		t.Fatalf("member metadata %+v", member)
	}
	admin := getMetadata(h, "synthetic-admin")
	if len(admin.Teams) != 2 || len(admin.Projects) != 2 || strings.Contains(fmt.Sprint(admin), string(orphan.ID)) || strings.Contains(fmt.Sprint(admin), string(fp.ID)) {
		t.Fatalf("admin metadata %+v", admin)
	}
	foreignMetadata := getMetadata(fh, "synthetic-admin")
	if len(foreignMetadata.Teams) != 1 || foreignMetadata.Teams[0].ID != string(ft.ID) || len(foreignMetadata.Projects) != 1 || foreignMetadata.Projects[0].ID != string(fp.ID) {
		t.Fatal("foreign metadata scope")
	}
	request(h, "/v1/projects", "synthetic-member", 403)
	if err := s.SetTeamMembership(ctx, f.admin.ID, org, f.team.ID, f.requester.ID, domain.TeamViewer, domain.MembershipSuspended); err != nil {
		t.Fatal(err)
	}
	request(h, base, "synthetic-member", 404)
	request(h, list+"?limit=1", "synthetic-member", 403)
	request(h, list+"/"+string(typed.ID), "synthetic-member", 404)
	if m := getMetadata(h, "synthetic-member"); len(m.Teams) != 0 || len(m.Projects) != 0 {
		t.Fatal("environment grants or suspended team expanded catalog visibility")
	}
}

func TestReleaseHistoryIndexMigrationPreservesExistingRelease(t *testing.T) {
	ctx := t.Context()
	s := integrationStore(t)
	applyMigrationsThrough(t, s, 19)
	const org domain.OrganizationID = "org_catalog_upgrade"
	admin, err := s.BootstrapOrganization(ctx, org, "catalog-upgrade", "Catalog Upgrade", "issuer", "admin")
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, admin.ID, org, "team", "Team")
	if err != nil {
		t.Fatal(err)
	}
	service, err := s.CreateService(ctx, admin.ID, org, team.ID, nil, nil, "service", "Service")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRelease(ctx, admin.ID, org, service.ID, strings.Repeat("a", 40), nil, "sha256:"+strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.LoadRelease(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT to_regclass('releases_catalog_history_idx') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		t.Fatalf("index migration not applied: %v", err)
	}
	after, err := s.GetVisibleRelease(ctx, admin.ID, org, service.ID, r.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("release changed after index migration: %v", err)
	}
	page, err := s.ListVisibleReleasePage(ctx, admin.ID, org, service.ID, domain.ReleaseListQuery{Limit: 1})
	if err != nil || len(page.Items) != 1 || page.NextAfter != nil || !reflect.DeepEqual(page.Items[0], before) {
		t.Fatalf("page after migration: %v", err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
}
