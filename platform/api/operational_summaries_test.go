package api

import (
	"github.com/kkjorsvik/launchpad/platform/domain"
	"testing"
)

func TestOperationalSummaryQuery(t *testing.T) {
	for _, raw := range []string{"", "range=24h", "range=7d", "range=30d"} {
		if _, err := parseOperationalQuery(raw, false); err != nil {
			t.Errorf("%q: %v", raw, err)
		}
	}
	for _, raw := range []string{"range=", "range=1d", "range=7d&range=30d", "limit=1", "service_id=svc_a", "unknown=1", "range=%ZZ"} {
		if _, err := parseOperationalQuery(raw, false); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	q, err := parseOperationalQuery("range=30d&limit=100&after=svc_a", true)
	if err != nil || q.Limit != 100 || q.Range != domain.Range30Days || q.After != "svc_a" {
		t.Fatalf("%+v %v", q, err)
	}
	for _, raw := range []string{"limit=0", "limit=101", "limit=1&limit=2", "after=", "after=foo%2Fbar", "service_id=svc_a&after=svc_b", "service_id=", "organization_id=org_x"} {
		if _, err := parseOperationalQuery(raw, true); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestSummaryRoutesRequireHumanAuthentication(t *testing.T) {
	for _, path := range []string{"/v1/dashboard/summary", "/v1/service-summaries"} {
		for _, token := range []string{"", "lpm1.synthetic", workerToken} {
			f := newFixture(t)
			w := f.do(req{method: "GET", path: path, header: map[string]string{"Authorization": "Bearer " + token}})
			if w.Code != 401 || f.repo.loadCount() != 0 {
				t.Fatalf("%s: %d", path, w.Code)
			}
		}
		f := newFixture(t)
		if w := f.do(req{method: "GET", path: path, user: userAdmin}); w.Code != 503 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
}

func TestCatalogQueryFiltersAndCursor(t *testing.T) {
	q, err := parseOperationalQuery("search=Web+Site&team_id=team_a&project_id=none&environment_id=env_a&reporting=ever&sort=last_received_desc&range=30d", true)
	if err != nil || q.Search != "Web Site" || q.TeamID != "team_a" || q.ProjectID != domain.SummaryProjectNone || q.EnvironmentID != "env_a" || q.Reporting != "ever" || q.Sort != domain.SummarySortLastReceivedDesc {
		t.Fatalf("%+v %v", q, err)
	}
	cursor := q.EncodeCursor("svc_a")
	if _, err := parseOperationalQuery("search=Web+Site&team_id=team_a&project_id=none&environment_id=env_a&reporting=ever&sort=last_received_desc&range=30d&after="+string(cursor), true); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"search=+++", "search=%00", "team_id=a%2Fb", "reporting=unknown", "sort=bogus", "sort=name_asc&after=svc_a", "sort=name_desc&after=" + string(cursor), "team_id=a&team_id=b"} {
		if _, err := parseOperationalQuery(raw, true); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if _, err := parseOperationalQuery("search=a", false); err == nil {
		t.Fatal("dashboard accepted catalog filter")
	}
}
