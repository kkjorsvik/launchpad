package domain

import "testing"

func TestCatalogSummaryCursor(t *testing.T) {
	q := ServiceSummaryQuery{Range: Range7Days, Limit: 25, Search: "Catalog", Sort: SummarySortNameAsc, Reporting: "ever"}
	q.After = q.EncodeCursor("svc_anchor")
	if id, err := q.CursorAnchor(); err != nil || id != "svc_anchor" {
		t.Fatalf("anchor %q %v", id, err)
	}
	changed := q
	changed.Limit = 100
	changed.Search = "catalog"
	if err := changed.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*ServiceSummaryQuery){
		func(v *ServiceSummaryQuery) { v.Sort = SummarySortNameDesc }, func(v *ServiceSummaryQuery) { v.Range = Range30Days },
		func(v *ServiceSummaryQuery) { v.TeamID = "team_other" }, func(v *ServiceSummaryQuery) { v.Reporting = "never" },
		func(v *ServiceSummaryQuery) { v.ProjectID = SummaryProjectNone }, func(v *ServiceSummaryQuery) { v.EnvironmentID = "env_other" },
	} {
		v := q
		change(&v)
		if v.Validate() == nil {
			t.Fatalf("cursor accepted changed query %+v", v)
		}
	}
	q.After = "svc_anchor"
	if q.Validate() == nil {
		t.Fatal("bare cursor accepted with filters")
	}
	legacy := ServiceSummaryQuery{Range: Range7Days, Limit: 25}
	if legacy.EncodeCursor("svc_anchor") != "svc_anchor" {
		t.Fatal("legacy cursor changed")
	}
}

func TestServiceCapabilityProjection(t *testing.T) {
	s := authorizationTestSnapshot()
	setTeamRole(TeamViewer)(&s)
	if got := ProjectServiceCapabilities(s, "service-a"); got != (ServiceCapabilities{}) {
		t.Fatalf("viewer %+v", got)
	}
	for _, role := range []TeamRole{TeamDeveloper, TeamOwner} {
		setTeamRole(role)(&s)
		got := ProjectServiceCapabilities(s, "service-a")
		if !got.Rename || !got.ManageRepositoryAssociations || !got.RegisterRelease || got.AssociateEnvironment || got.ManageTrustedDestinations || got.ManageRepositoryProviderConnection {
			t.Fatalf("%s %+v", role, got)
		}
	}
	setOrganizationRole(OrganizationAdmin)(&s)
	got := ProjectServiceCapabilities(s, "service-a")
	if got != (ServiceCapabilities{Rename: true, AssociateEnvironment: true, ManageRepositoryAssociations: true, ManageRepositoryProviderConnection: true, RegisterRelease: true, ManageTrustedDestinations: true}) {
		t.Fatalf("admin %+v", got)
	}
	if got := ProjectServiceCapabilities(s, "missing"); got != (ServiceCapabilities{}) {
		t.Fatalf("hidden %+v", got)
	}
}
