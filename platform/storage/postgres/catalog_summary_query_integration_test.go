//go:build integration

package postgres

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestCatalogSummaryQueriesAndCapabilities(t *testing.T) {
	f, p, h := observationFixture(t)
	s, ctx, org, admin := f.store, f.ctx, f.organization, f.admin.ID
	if err := s.SetTeamMembership(ctx, admin, org, f.team.ID, f.requester.ID, domain.TeamViewer, domain.MembershipActive); err != nil {
		t.Fatal(err)
	}
	project, err := s.CreateProject(ctx, admin, org, "query-project", "Query Project")
	if err != nil {
		t.Fatal(err)
	}
	create := func(team domain.TeamID, project *domain.ProjectID, env domain.EnvironmentID, slug, name string) domain.Service {
		t.Helper()
		svc, err := s.CreateService(ctx, admin, org, team, project, []domain.EnvironmentID{env}, slug, name)
		if err != nil {
			t.Fatal(err)
		}
		return svc
	}
	a := create(f.team.ID, &project.ID, f.required.ID, "catalog-a", "Equal name")
	b := create(f.team.ID, &project.ID, f.required.ID, "catalog-b", "EQUAL NAME")
	never := create(f.team.ID, &project.ID, f.required.ID, "catalog-never", "Equal name")
	otherEnv := create(f.team.ID, &project.ID, f.independent.ID, "catalog-other", "Other")
	hiddenTeam, err := s.CreateTeam(ctx, admin, org, "hidden-query", "Hidden Query")
	if err != nil {
		t.Fatal(err)
	}
	hidden := create(hiddenTeam.ID, &project.ID, f.required.ID, "catalog-hidden", "Equal name")
	// Synthetic evidence uses the established fixture; identical receipts and
	// names exercise deterministic ties across page boundaries.
	at := time.Now().UTC().Add(-time.Minute)
	seed, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{observedEvent("fail", 1, domain.ObservationFinished, at, domain.ObservationEventData{Result: domain.ObservationFailed, Effect: domain.EffectUnknown, FailureCode: "health"})})
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond)
	cloneSummaryRun(t, f, seed.Run.ID, "query_report_a", a.ID, fixed)
	cloneSummaryRun(t, f, seed.Run.ID, "query_report_b", b.ID, fixed)
	cloneSummaryRun(t, f, seed.Run.ID, "query_report_hidden", hidden.ID, fixed)
	handler, err := api.NewHandler(org, s, machineHTTPHumanAuth{admin: admin, member: f.requester.ID})
	if err != nil {
		t.Fatal(err)
	}
	req := func(q url.Values, token string, want int) domain.ServiceSummaryPage {
		t.Helper()
		r := httptest.NewRequest("GET", "/v1/service-summaries?"+q.Encode(), nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("query %s status=%d want=%d: %s", q.Encode(), w.Code, want, w.Body.String())
		}
		var page domain.ServiceSummaryPage
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
		}
		return page
	}
	member, administrator := "synthetic-member", "synthetic-admin"
	query := url.Values{"search": {"CATALOG"}, "team_id": {string(f.team.ID)}, "project_id": {string(project.ID)}, "environment_id": {string(f.required.ID)}, "reporting": {"ever"}, "sort": {"name_asc"}, "limit": {"1"}}
	page := req(query, member, 200)
	expected := []domain.ServiceID{a.ID, b.ID}
	slices.Sort(expected)
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].Service.ID != expected[0] || page.NextAfter == nil {
		t.Fatalf("filtered first %+v", page)
	}
	cursor := *page.NextAfter
	query.Set("after", string(cursor))
	page = req(query, member, 200)
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].Service.ID != expected[1] || page.NextAfter != nil {
		t.Fatalf("filtered second %+v", page)
	}
	query.Set("sort", "name_desc")
	req(query, member, 400)
	query.Set("sort", "name_asc")
	query.Set("reporting", "never")
	req(query, member, 400)
	query.Del("after")
	page = req(query, member, 200)
	if page.Total != 1 || page.Items[0].Service.ID != never.ID || !page.Items[0].NeverReported {
		t.Fatalf("never %+v", page)
	}
	query.Del("reporting")
	query.Del("team_id")
	query.Set("limit", "100")
	page = req(query, member, 200)
	if page.Total != 3 || len(page.Items) != 3 {
		t.Fatalf("member scope %+v", page)
	}
	page = req(query, administrator, 200)
	if page.Total != 4 {
		t.Fatalf("admin scope %+v", page)
	}
	noProject := req(url.Values{"project_id": {"none"}}, member, 200)
	if noProject.Total != 1 || noProject.Items[0].Service.ID != f.service.ID {
		t.Fatalf("no project %+v", noProject)
	}
	byEnv := req(url.Values{"project_id": {string(project.ID)}, "environment_id": {string(f.independent.ID)}}, member, 200)
	if byEnv.Total != 1 || byEnv.Items[0].Service.ID != otherEnv.ID {
		t.Fatalf("environment %+v", byEnv)
	}
	// Every supported order must give the same deterministic sequence when
	// paged one row at a time as when requested in one page.
	for _, order := range []string{"id", "name_asc", "name_desc", "owner_asc", "owner_desc", "last_received_asc", "last_received_desc", "failed_asc", "failed_desc"} {
		q := url.Values{"sort": {order}, "project_id": {string(project.ID)}, "limit": {"100"}}
		full := req(q, member, 200)
		want := make([]domain.ServiceID, 0, len(full.Items))
		for _, v := range full.Items {
			want = append(want, v.Service.ID)
		}
		q.Set("limit", "1")
		got := []domain.ServiceID{}
		for i := 0; i < len(want); i++ {
			current := req(q, member, 200)
			if current.Total != int64(len(want)) || len(current.Items) != 1 {
				t.Fatalf("%s page %+v", order, current)
			}
			got = append(got, current.Items[0].Service.ID)
			if current.NextAfter == nil {
				break
			}
			q.Set("after", string(*current.NextAfter))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s %v != %v", order, got, want)
		}
		if strings.HasPrefix(order, "last_received") && (full.Items[0].NeverReported || !full.Items[len(full.Items)-1].NeverReported || want[0] != expected[0] || want[1] != expected[1]) {
			t.Fatalf("last receipt null/tie order %+v", want)
		}
	}
	// A foreign or hidden anchor can't be used to probe sort values.
	q := domain.ServiceSummaryQuery{Range: domain.Range7Days, Limit: 25, Sort: domain.SummarySortNameAsc}
	req(url.Values{"sort": {"name_asc"}, "after": {string(q.EncodeCursor(hidden.ID))}}, member, 400)
	req(url.Values{"sort": {"name_asc"}, "after": {string(q.EncodeCursor("svc_missing"))}}, member, 400)
	req(url.Values{"service_id": {string(hidden.ID)}}, member, 404)
	capability := func(who string) domain.ServiceCapabilities {
		return req(url.Values{"service_id": {string(f.service.ID)}}, who, 200).Items[0].Capabilities
	}
	if got := capability(member); got != (domain.ServiceCapabilities{}) {
		t.Fatalf("viewer %+v", got)
	}
	if got := capability(administrator); !got.Rename || !got.AssociateEnvironment || !got.ManageRepositoryAssociations || !got.ManageRepositoryProviderConnection || !got.RegisterRelease || !got.ManageTrustedDestinations {
		t.Fatalf("admin %+v", got)
	}
	for _, role := range []domain.TeamRole{domain.TeamDeveloper, domain.TeamOwner} {
		if err := s.SetTeamMembership(ctx, admin, org, f.team.ID, f.requester.ID, role, domain.MembershipActive); err != nil {
			t.Fatal(err)
		}
		got := capability(member)
		if !got.Rename || !got.ManageRepositoryAssociations || !got.RegisterRelease || got.AssociateEnvironment || got.ManageTrustedDestinations || got.ManageRepositoryProviderConnection {
			t.Fatalf("%s %+v", role, got)
		}
	}
	// A real second tenant's resources remain absent from the configured API.
	foreign := domain.OrganizationID("org_catalog_queries_foreign")
	if _, err = s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'foreign-query','Foreign','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('query_foreign_admin',$1,$2,'admin','active',now())`, foreign, admin); err != nil {
		t.Fatal(err)
	}
	ft, err := s.CreateTeam(ctx, admin, foreign, "foreign-team", "Foreign Team")
	if err != nil {
		t.Fatal(err)
	}
	fe, err := s.CreateEnvironment(ctx, admin, foreign, "foreign-env", "Foreign Env", domain.ApprovalNotRequired)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := s.CreateService(ctx, admin, foreign, ft.ID, nil, []domain.EnvironmentID{fe.ID}, "foreign-catalog", "Equal name")
	if err != nil {
		t.Fatal(err)
	}
	req(url.Values{"service_id": {string(fs.ID)}}, administrator, 404)
	if page := req(url.Values{"team_id": {string(ft.ID)}}, administrator, 200); page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("foreign filter %+v", page)
	}
}

func TestObservationDrilldownFilters(t *testing.T) {
	f, p, h := observationFixture(t)
	s, ctx, org := f.store, f.ctx, f.organization
	binding, err := s.CreateDestinationBinding(ctx, f.admin.ID, org, f.service.ID, f.required.ID, bindingSettings())
	if err != nil {
		t.Fatal(err)
	}
	h.Binding = &domain.ObservationBindingReference{ID: binding.ID, Revision: 1}
	event := observedEvent("finish", 1, domain.ObservationFinished, time.Now().UTC().Add(-time.Minute), domain.ObservationEventData{Result: domain.ObservationSucceeded, Effect: domain.EffectChanged})
	first, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{event})
	if err != nil {
		t.Fatal(err)
	}
	h.ExternalRunID = "drilldown-kube"
	h.Binding = nil
	h.Destination = domain.ObservedDestination{Type: domain.DestinationKubernetes, Locator: map[string]string{"cluster_id": "synthetic", "namespace": "apps", "workload_kind": "deployment", "workload_name": "site"}}
	h.Release = domain.ObservedRelease{Artifacts: []domain.ObservedArtifact{{Name: "image", Type: domain.ArtifactOCIImage, Digest: "sha256:" + strings.Repeat("f", 64)}}}
	second, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{event})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DisableDestinationBinding(ctx, f.admin.ID, org, binding.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err = s.SetTeamMembership(ctx, f.admin.ID, org, f.team.ID, f.requester.ID, domain.TeamViewer, domain.MembershipActive); err != nil {
		t.Fatal(err)
	}
	handler, err := api.NewHandler(org, s, machineHTTPHumanAuth{admin: f.admin.ID, member: f.requester.ID})
	if err != nil {
		t.Fatal(err)
	}
	req := func(q url.Values, want int) []domain.ObservationID {
		t.Helper()
		r := httptest.NewRequest("GET", "/v1/deployment-observations?"+q.Encode(), nil)
		r.Header.Set("Authorization", "Bearer synthetic-member")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s status %d != %d: %s", q.Encode(), w.Code, want, w.Body.String())
		}
		var data struct {
			Items []struct{ ID domain.ObservationID }
		}
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
		}
		ids := []domain.ObservationID{}
		for _, v := range data.Items {
			ids = append(ids, v.ID)
		}
		return ids
	}
	check := func(q url.Values, want ...domain.ObservationID) {
		t.Helper()
		if got := req(q, 200); !slices.Equal(got, want) {
			t.Fatalf("%s %v != %v", q.Encode(), got, want)
		}
	}
	check(url.Values{"release_match": {"matched"}, "destination_type": {"aws-ecs"}}, first.Run.ID)
	check(url.Values{"release_match": {"not_matched"}, "destination_type": {"kubernetes"}}, second.Run.ID)
	check(url.Values{"release_match": {"unmatched"}}, second.Run.ID)
	check(url.Values{"release_match": {"matched"}, "destination_type": {"kubernetes"}})
	since, until := first.Run.FirstReceivedAt.Format(time.RFC3339Nano), second.Run.FirstReceivedAt.Format(time.RFC3339Nano)
	check(url.Values{"since": {since}, "until": {until}}, first.Run.ID)
	check(url.Values{"since": {until}}, second.Run.ID)
	check(url.Values{"until": {since}})
	req(url.Values{"since": {since}, "until": {since}}, 400)
}
