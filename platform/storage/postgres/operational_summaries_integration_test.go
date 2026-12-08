//go:build integration

package postgres

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestOperationalSummariesHTTP(t *testing.T) {
	f, p, h := observationFixture(t)
	s, ctx, org := f.store, f.ctx, f.organization
	if err := s.SetTeamMembership(ctx, f.admin.ID, org, f.team.ID, f.requester.ID, domain.TeamViewer, domain.MembershipActive); err != nil {
		t.Fatal(err)
	}
	handler, err := api.NewHandler(org, s, machineHTTPHumanAuth{admin: f.admin.ID, member: f.requester.ID})
	if err != nil {
		t.Fatal(err)
	}
	req := func(path, who string, want int, dst any) {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if who != "" {
			r.Header.Set("Authorization", "Bearer "+who)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d != %d: %s", who, path, w.Code, want, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable response")
		}
		if dst != nil {
			if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
				t.Fatal(err)
			}
		}
		for _, forbidden := range []string{"credential_id", "reporter_identity_id", "source_instance", "execution_connection_id", "locator", "external_run_id"} {
			if strings.Contains(w.Body.String(), `"`+forbidden+`"`) {
				t.Fatalf("sensitive field %s", forbidden)
			}
		}
	}
	admin, member := "synthetic-admin", "synthetic-member"
	dash, services := "/v1/dashboard/summary", "/v1/service-summaries"
	var d domain.DashboardSummary
	req(dash, admin, 200, &d)
	if d.VisibleServices != 1 || d.AssociatedEnvironments != 3 || d.NeverReportedServices != 1 || d.Observations.Total != 0 || len(d.ByDay) < 7 || d.RecentActivity == nil {
		t.Fatalf("empty %+v", d)
	}
	req(dash, "", 401, nil)
	req(services, "", 401, nil)
	req(dash+"?range=90d", admin, 400, nil)
	req(services+"?after=missing", admin, 400, nil)
	var page domain.ServiceSummaryPage
	req(services, admin, 200, &page)
	if len(page.Items) != 1 || !page.Items[0].NeverReported || page.Items[0].LastReceivedAt != nil || page.Items[0].LatestRegisteredRelease == nil {
		t.Fatalf("empty service %+v", page)
	}
	binding, err := s.CreateDestinationBinding(ctx, f.admin.ID, org, f.service.ID, f.required.ID, bindingSettings())
	if err != nil {
		t.Fatal(err)
	}
	h.Binding = &domain.ObservationBindingReference{ID: binding.ID, Revision: 1}
	at := time.Now().UTC().Add(-time.Minute)
	ingest := func(id string, events ...domain.ObservationEventInput) domain.ObservationRun {
		t.Helper()
		copy := h
		copy.ExternalRunID = id
		r, err := s.IngestDeploymentObservation(ctx, p, copy, events)
		if err != nil {
			t.Fatalf("ingest %s: %v", id, err)
		}
		return r.Run
	}
	okEvent := observedEvent("end", 1, domain.ObservationFinished, at, domain.ObservationEventData{Result: domain.ObservationSucceeded, Effect: domain.EffectChanged})
	failed := observedEvent("fail", 2, domain.ObservationFinished, at, domain.ObservationEventData{Result: domain.ObservationFailed, Effect: domain.EffectUnknown, FailureCode: "health"})
	rollback := observedEvent("rollback", 1, domain.ObservationFinished, at, domain.ObservationEventData{Result: domain.ObservationRolledBack, Effect: domain.EffectRestored, FailureCode: "health", Rollback: &domain.ObservationRollbackClaim{Attempted: true, Verified: true}})
	ingest("success", okEvent)
	ingest("failed", failed)
	ingest("rollback", rollback)
	ingest("disputed", okEvent, failed)
	active := ingest("active", observedEvent("start", 1, domain.ObservationStarted, at, domain.ObservationEventData{}))
	h.Release = domain.ObservedRelease{Artifacts: []domain.ObservedArtifact{{Name: "image", Type: domain.ArtifactOCIImage, Digest: "sha256:" + strings.Repeat("f", 64)}}}
	last := ingest("unmatched", okEvent)
	// Create historical fixtures directly; the append-only production rules are
	// preserved, and timestamps are server-receipt values, not source claims.
	now := time.Now().UTC().Truncate(time.Microsecond)
	clone := func(id string, offset time.Duration) {
		t.Helper()
		cloneSummaryRun(t, f, active.ID, id, f.service.ID, now.Add(offset))
	}
	clone("summary_stale", -48*time.Hour)
	clone("summary_old", -8*24*time.Hour)
	clone("summary_too_old", -31*24*time.Hour)
	clone("summary_future", time.Hour)
	// Hidden service has its own pair and report history.
	team, err := s.CreateTeam(ctx, f.admin.ID, org, "hidden-summary", "Hidden Summary")
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := s.CreateService(ctx, f.admin.ID, org, team.ID, nil, []domain.EnvironmentID{f.required.ID}, "hidden-summary", "Hidden Summary")
	if err != nil {
		t.Fatal(err)
	}
	cloneSummaryRun(t, f, active.ID, "summary_hidden", hidden.ID, now.Add(-time.Minute))
	// Second destination is hidden from the member and no change to original binding history.
	if _, err = s.CreateDestinationBinding(ctx, f.admin.ID, org, hidden.ID, f.required.ID, bindingSettings()); err != nil {
		t.Fatal(err)
	}
	settings := bindingSettings()
	settings.Locator["service"] = "new-service"
	if _, err = s.ReviseDestinationBinding(ctx, f.admin.ID, org, binding.ID, 1, settings); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DisableDestinationBinding(ctx, f.admin.ID, org, binding.ID, 2); err != nil {
		t.Fatal(err)
	}
	req(dash+"?range=7d", member, 200, &d)
	if d.VisibleServices != 1 || d.AssociatedEnvironments != 3 || d.RegisteredDestinations != 1 || d.NeverReportedServices != 0 || d.Observations.Total != 7 || d.Observations.Succeeded != 2 || d.Observations.Failed != 1 || d.Observations.RolledBack != 1 || d.Observations.Disputed != 1 || d.Observations.InProgress != 2 || d.Observations.Stale != 1 || d.ReleaseCorrelation.Matched != 5 || d.ReleaseCorrelation.NotMatched != 2 {
		t.Fatalf("member dashboard %+v", d)
	}
	var days int64
	for _, v := range d.ByDay {
		days += v.Count
	}
	if days != 7 || len(d.RecentActivity) != 7 || d.RecentActivity[0].ID != last.ID {
		t.Fatalf("days/recent %+v", d)
	}
	req(dash+"?range=24h", member, 200, &d)
	if d.Observations.Total != 6 || d.Observations.Stale != 0 {
		t.Fatalf("24h %+v", d)
	}
	req(dash+"?range=30d", member, 200, &d)
	if d.Observations.Total != 8 || d.Observations.Stale != 2 {
		t.Fatalf("30d %+v", d)
	}
	req(dash, admin, 200, &d)
	if d.VisibleServices != 2 || d.Observations.Total != 8 || d.RegisteredDestinations != 2 {
		t.Fatalf("admin %+v", d)
	}
	req(services+"?service_id="+string(hidden.ID), member, 404, nil)
	req(services+"?after="+string(hidden.ID), member, 400, nil)
	req(services+"?limit=1", admin, 200, &page)
	if len(page.Items) != 1 || page.NextAfter == nil {
		t.Fatalf("first page %+v", page)
	}
	first := page.Items[0].Service.ID
	next := *page.NextAfter
	req(services+"?limit=1&after="+string(next), admin, 200, &page)
	if len(page.Items) != 1 || page.Items[0].Service.ID <= first || page.NextAfter != nil {
		t.Fatalf("second page %+v", page)
	}
	newRelease, err := s.CreateRelease(ctx, f.admin.ID, org, f.service.ID, "",
		[]domain.ReleaseSourceRegistration{{ServiceRepositoryID: f.link.ID, Commit: strings.Repeat("c", 40)}}, "sha256:"+strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	// A later receipt on an older run updates service last-received but must
	// not change which run is latest by first receipt.
	oldHeader := h
	oldHeader.ExternalRunID = "active"
	oldHeader.Release = active.Reported.Release
	late, err := s.IngestDeploymentObservation(ctx, p, oldHeader, []domain.ObservationEventInput{observedEvent("late", 2, domain.ObservationProgress, at, domain.ObservationEventData{Stage: "rollout"})})
	if err != nil {
		t.Fatal(err)
	}
	req(services+"?service_id="+string(f.service.ID), member, 200, &page)
	item := page.Items[0]
	if item.NeverReported || item.LastReceivedAt == nil || item.LatestRegisteredRelease == nil || item.LatestRegisteredRelease.ID != newRelease.ID || !item.LastReceivedAt.Equal(late.Run.Derived.LastReceivedAt) || item.Observations.Total != 7 {
		t.Fatalf("service summary %+v", item)
	}
	for _, env := range item.Environments {
		if env.ID == f.required.ID {
			if env.Destination == nil || env.Destination.Revision != 3 || env.Destination.Enabled || env.LatestReportedDeployment == nil || env.LatestReportedDeployment.ID != last.ID || env.LatestReportedDeployment.BindingRevision == nil || *env.LatestReportedDeployment.BindingRevision != 1 || env.LatestReportedDeployment.ReleaseMatch == domain.ObservationMatched {
				t.Fatalf("historical destination %+v", env)
			}
		} else if env.LatestReportedDeployment != nil {
			t.Fatal("invented report")
		}
	}
	canonical, err := s.GetVisibleDeploymentObservation(ctx, f.requester.ID, org, last.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, env := range item.Environments {
		if env.ID == f.required.ID {
			card := env.LatestReportedDeployment
			if card.State != canonical.Derived.State || card.Stale != canonical.Derived.Stale || !card.LastReceivedAt.Equal(canonical.Derived.LastReceivedAt) || card.ReleaseMatch != canonical.Correlation.ReleaseMatch {
				t.Fatalf("summary disagrees with canonical observation %+v", card)
			}
		}
	}
	// Direct repository boundary: same human in a different configured tenant
	// cannot access even aggregate counts.
	if _, err = s.DashboardSummary(ctx, f.admin.ID, "org_foreign", domain.Range7Days); err != domain.ErrAccessDenied {
		t.Fatalf("foreign dashboard %v", err)
	}
	// A valid second organization with a distinct service must not affect
	// the primary aggregate, even for an administrator of both.
	foreign := domain.OrganizationID("org_summary_foreign")
	if _, err := s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'foreign-summary','Foreign','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('summary_foreign_admin',$1,$2,'admin','active',now())`, foreign, f.admin.ID); err != nil {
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
	req(services+"?service_id="+string(fs.ID), admin, 404, nil)
	req(dash, admin, 200, &d)
	if d.VisibleServices != 2 || d.Observations.Total != 8 {
		t.Fatalf("tenant leak %+v", d)
	}
	fd, err := s.DashboardSummary(ctx, f.admin.ID, foreign, domain.Range7Days)
	if err != nil || fd.VisibleServices != 1 || fd.Observations.Total != 0 || fd.AssociatedEnvironments != 1 {
		t.Fatalf("foreign dashboard %+v %v", fd, err)
	}
	empty, err := s.DashboardSummary(ctx, f.noGrantUser.ID, org, domain.Range7Days)
	if err != nil || empty.VisibleServices != 0 || empty.AssociatedEnvironments != 0 || empty.Observations.Total != 0 || empty.RecentActivity == nil || len(empty.ByDay) == 0 {
		t.Fatalf("empty visible scope %+v %v", empty, err)
	}
	clone("summary_since_boundary", -7*24*time.Hour)
	clone("summary_asof_boundary", 0)
	// Exact half-open boundaries using the same SQL window predicate at a fixed clock.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	w, _ := domain.NewSummaryWindow(domain.Range7Days, now)
	var count int64
	if err = tx.QueryRow(ctx, summaryWindowCTE+`SELECT count(*) FROM projected`, summaryArgs(org, []string{string(f.service.ID)}, w)...).Scan(&count); err != nil || count != 8 {
		t.Fatalf("fixed window %d %v", count, err)
	}
}

func cloneSummaryRun(t *testing.T, f *lifecycleFixture, template domain.ObservationID, id string, service domain.ServiceID, at time.Time) {
	t.Helper()
	s, ctx := f.store, f.ctx
	_, err := s.pool.Exec(ctx, `INSERT INTO deployment_observations(id,organization_id,source_system,source_instance,external_run_id,external_attempt,external_job,service_id,environment_id,reporter_identity_id,first_received_at,reported_header,header_hash,release_id,release_match,artifact_ids,source_mismatch,binding_id,binding_revision,binding_match,binding_disabled)
 SELECT $2,organization_id,source_system,source_instance,$2,external_attempt,external_job,$3,environment_id,reporter_identity_id,$4,
 jsonb_set(reported_header,'{ServiceID}',to_jsonb($3::text)),header_hash,NULL,'unmatched','[]'::jsonb,false,NULL,NULL,'no_binding',false
 FROM deployment_observations WHERE id=$1`, template, id, service, at)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO deployment_observation_events(organization_id,run_id,event_id,sequence,kind,occurred_at,received_at,ingest_sequence,payload,payload_hash,reporter_identity_id,credential_id,binding_changed)
 SELECT organization_id,$2,event_id,sequence,kind,occurred_at,$3,ingest_sequence,payload,payload_hash,reporter_identity_id,credential_id,binding_changed
 FROM deployment_observation_events WHERE run_id=$1`, template, id, at)
	if err != nil {
		t.Fatal(err)
	}
}

// Synthetic read benchmark is part of the disposable integration harness.
// Data is bulk-seeded to measure reads rather than ingestion throughput.
func TestOperationalSummaryPerformance(t *testing.T) {
	f, p, h := observationFixture(t)
	s, ctx := f.store, f.ctx
	seed, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{observedEvent("end", 1, domain.ObservationFinished, time.Now().UTC(), domain.ObservationEventData{Result: domain.ObservationSucceeded, Effect: domain.EffectChanged})})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO services(id,organization_id,owning_team_id,slug,name,created_at)
 SELECT 'perf_svc_'||lpad(i::text,3,'0'),$1,$2,'perf-'||i,'Synthetic service '||i,now() FROM generate_series(1,100) i`, f.organization, f.team.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO service_environments(id,organization_id,service_id,environment_id,created_at)
 SELECT 'perf_assoc_'||id,organization_id,id,$2,now() FROM services WHERE organization_id=$1 AND id LIKE 'perf_svc_%'`, f.organization, f.required.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO deployment_observations(id,organization_id,source_system,source_instance,external_run_id,external_attempt,external_job,service_id,environment_id,reporter_identity_id,first_received_at,reported_header,header_hash,release_id,release_match,artifact_ids,source_mismatch,binding_id,binding_revision,binding_match,binding_disabled)
 SELECT 'perf_run_'||i,organization_id,'ci-'||(i%25),source_instance,'perf_run_'||i,external_attempt,external_job,
 'perf_svc_'||lpad((1+i%100)::text,3,'0'),environment_id,reporter_identity_id,now()-((i%30)||' days')::interval,
 jsonb_set(jsonb_set(reported_header,'{ServiceID}',to_jsonb('perf_svc_'||lpad((1+i%100)::text,3,'0'))),'{Source,System}',to_jsonb('ci-'||(i%25))),header_hash,NULL,'unmatched','[]'::jsonb,false,NULL,NULL,'no_binding',false
 FROM deployment_observations CROSS JOIN generate_series(1,5000) i WHERE id=$1`, seed.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO deployment_observation_events(organization_id,run_id,event_id,sequence,kind,occurred_at,received_at,ingest_sequence,payload,payload_hash,reporter_identity_id,credential_id,binding_changed)
 SELECT e.organization_id,o.id,e.event_id,e.sequence,e.kind,e.occurred_at,o.first_received_at,e.ingest_sequence,e.payload,e.payload_hash,e.reporter_identity_id,e.credential_id,e.binding_changed
 FROM deployment_observation_events e JOIN deployment_observations o ON o.organization_id=e.organization_id AND o.id LIKE 'perf_run_%' WHERE e.run_id=$1`, seed.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	d, err := s.DashboardSummary(ctx, f.admin.ID, f.organization, domain.Range30Days)
	dashboardTime := time.Since(start)
	if err != nil || d.Observations.Total != 5001 || len(d.BySourceSystem) != 20 || d.OtherSourceSystemCount <= 0 || len(d.RecentActivity) != 10 {
		t.Fatalf("dashboard %+v %v", d, err)
	}
	start = time.Now()
	page, err := s.ServiceOperationalSummaries(ctx, f.admin.ID, f.organization, domain.ServiceSummaryQuery{Range: domain.Range30Days, Limit: 100})
	pageTime := time.Since(start)
	if err != nil || len(page.Items) != 100 || page.NextAfter == nil {
		t.Fatalf("page count %d %v", len(page.Items), err)
	}
	t.Logf("synthetic baseline: 101 services/5001 runs/5001 events; dashboard=%s, 100-service page=%s", dashboardTime, pageTime)
	// Compare the old fetch-all strategy against new server-side filtering
	// and the cost of the history-dependent ordering keys on this same fixture.
	start = time.Now()
	legacy := domain.ServiceSummaryQuery{Range: domain.Range30Days, Limit: 25}
	var fetched int
	for {
		page, err := s.ServiceOperationalSummaries(ctx, f.admin.ID, f.organization, legacy)
		if err != nil {
			t.Fatal(err)
		}
		fetched += len(page.Items)
		if page.NextAfter == nil {
			break
		}
		legacy.After = *page.NextAfter
	}
	if fetched != 101 {
		t.Fatalf("legacy scan %d", fetched)
	}
	legacyTime := time.Since(start)
	for _, q := range []domain.ServiceSummaryQuery{
		{Range: domain.Range30Days, Limit: 25, Search: "Synthetic service 1", Sort: domain.SummarySortNameAsc},
		{Range: domain.Range30Days, Limit: 25, Sort: domain.SummarySortLastReceivedDesc},
		{Range: domain.Range30Days, Limit: 25, Sort: domain.SummarySortFailedDesc},
	} {
		start = time.Now()
		page, err := s.ServiceOperationalSummaries(ctx, f.admin.ID, f.organization, q)
		elapsed := time.Since(start)
		if err != nil || len(page.Items) == 0 || len(page.Items) > 25 {
			t.Fatalf("sort %s returned %d %v", q.Sort, len(page.Items), err)
		}
		t.Logf("catalog baseline: legacy fetch-all=%s; sort=%s search=%q total=%d page=%d elapsed=%s", legacyTime, q.Sort, q.Search, page.Total, len(page.Items), elapsed)
	}

}
