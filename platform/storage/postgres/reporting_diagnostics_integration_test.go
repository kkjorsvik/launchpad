//go:build integration

package postgres

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestReportingDiagnosticsHTTP(t *testing.T) {
	f, p, h := observationFixture(t)
	s, ctx, org, admin := f.store, f.ctx, f.organization, f.admin.ID
	handler, err := api.NewHandler(org, s, machineHTTPHumanAuth{admin: admin, member: f.requester.ID})
	if err != nil {
		t.Fatal(err)
	}
	base := "/v1/machine-identities/" + string(p.MachineIdentityID) + "/reporting-diagnostics"
	target := "?service_id=" + string(f.service.ID) + "&environment_id=" + string(f.required.ID)
	var secrets []string
	request := func(handler http.Handler, path, who string, expect int) domain.ReportingDiagnostics {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if who != "" {
			r.Header.Set("Authorization", "Bearer "+who)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != expect {
			t.Fatalf("GET %s status=%d want=%d: %s", path, w.Code, expect, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable diagnostic")
		}
		for _, key := range []string{"secret", "verifier", "credential_references", "locator", "source_commit", "external_run_id", "grant_ids"} {
			if strings.Contains(w.Body.String(), `"`+key+`"`) {
				t.Fatalf("sensitive field %s", key)
			}
		}
		for _, secret := range secrets {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatal("credential reflected")
			}
		}
		var d domain.ReportingDiagnostics
		if expect == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	get := func() domain.ReportingDiagnostics { return request(handler, base+target, "synthetic-admin", 200) }
	find := func(d domain.ReportingDiagnostics, id domain.MachineCredentialID) domain.DiagnosticCredential {
		t.Helper()
		for _, c := range d.Credentials.Items {
			if c.ID == id {
				return c
			}
		}
		t.Fatalf("credential missing from page")
		return domain.DiagnosticCredential{}
	}
	d := get()
	if d.ConfigurationComplete || !d.Associated || d.Destination != nil || d.ReleaseGrant.Status != domain.DiagnosticGrantMissing || d.ObservationGrant.Status != domain.DiagnosticGrantActive || d.Credentials.Counts.Active != 1 || d.Credentials.Counts.ActiveWithObservationScope != 1 || d.Machine.LastAuthenticatedAt == nil || d.Reporting.EverReported || d.Machine.LastAcceptedReportAt != nil {
		t.Fatalf("initial %+v", d)
	}
	reportGrant := *d.ObservationGrant.ActiveGrantID
	empty, err := s.CreateMachineIdentity(ctx, admin, org, "unconfigured reporter")
	if err != nil {
		t.Fatal(err)
	}
	emptyDiag := request(handler, "/v1/machine-identities/"+string(empty.ID)+"/reporting-diagnostics"+target, "synthetic-admin", 200)
	if emptyDiag.Machine.Source != nil || emptyDiag.Credentials.Counts.Total != 0 || emptyDiag.Credentials.Items == nil || emptyDiag.ConfigurationComplete || !slices.Contains(emptyDiag.Issues, "source_missing") || !slices.Contains(emptyDiag.Issues, "credentials_missing") {
		t.Fatalf("empty configuration %+v", emptyDiag)
	}

	request(handler, base+target, "synthetic-member", 403)
	request(handler, base+target, "", 401)
	request(handler, base+"?service_id=missing&environment_id="+string(f.required.ID), "synthetic-admin", 404)
	request(handler, base+target+"&after=missing", "synthetic-admin", 400)
	missingPair := request(handler, base+"?service_id="+string(f.service.ID)+"&environment_id="+string(f.unbound.ID), "synthetic-admin", 200)
	if missingPair.Associated || missingPair.ObservationGrant.Status != domain.DiagnosticGrantMissing || missingPair.Reporting.EverReported {
		t.Fatalf("unassociated pair %+v", missingPair)
	}
	binding, err := s.CreateDestinationBinding(ctx, admin, org, f.service.ID, f.required.ID, bindingSettings())
	if err != nil {
		t.Fatal(err)
	}
	h.Binding = &domain.ObservationBindingReference{ID: binding.ID, Revision: 1}
	matchedHeader := h
	h.Release = domain.ObservedRelease{Artifacts: []domain.ObservedArtifact{{Name: "image", Type: domain.ArtifactOCIImage, Digest: "sha256:" + strings.Repeat("f", 64)}}}
	at := time.Now().UTC().Add(-time.Minute)
	start := observedEvent("start", 1, domain.ObservationStarted, at, domain.ObservationEventData{})
	first, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{start})
	if err != nil {
		t.Fatal(err)
	}
	d = get()
	if !d.Reporting.EverReported || d.Reporting.Latest == nil || d.Reporting.Latest.ObservationID != first.Run.ID || d.Reporting.Latest.ReleaseMatch != domain.ObservationUnmatched || d.Machine.LastAcceptedReportAt == nil {
		t.Fatalf("report-only %+v", d)
	}
	differentPair := request(handler, base+"?service_id="+string(f.service.ID)+"&environment_id="+string(f.independent.ID), "synthetic-admin", 200)
	if !differentPair.Associated || differentPair.Machine.LastAcceptedReportAt == nil || differentPair.Reporting.EverReported || differentPair.Reporting.Latest != nil || differentPair.ObservationGrant.Status != domain.DiagnosticGrantMissing {
		t.Fatalf("pair evidence leak %+v", differentPair)
	}
	release, err := s.CreateMachineGrant(ctx, admin, org, p.MachineIdentityID, domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: f.service.ID})
	if err != nil {
		t.Fatal(err)
	}
	d = get()
	if d.ReleaseGrant.Status != domain.DiagnosticGrantActive || find(d, p.CredentialID).ReleaseScope != domain.DiagnosticGrantMissing || !slices.Contains(d.Issues, "release_scope_not_covered") {
		t.Fatalf("old credential incorrectly expanded %+v", d)
	}
	issue := func(identity domain.MachineIdentityID, ids ...domain.MachineGrantID) (domain.MachineCredential, string) {
		t.Helper()
		c, token, e := s.IssueMachineCredential(ctx, admin, org, identity, ids, time.Now().Add(time.Hour))
		if e != nil {
			t.Fatal(e)
		}
		secrets = append(secrets, token)
		return c, token
	}
	_, _ = issue(p.MachineIdentityID, release.ID)
	d = get()
	if d.Credentials.Counts.ActiveWithReleaseScope != 1 || d.Credentials.Counts.ActiveWithObservationScope != 1 || d.Credentials.Counts.ActiveWithBothScopes != 0 || !slices.Contains(d.Issues, "combined_credential_missing") {
		t.Fatalf("split %+v", d)
	}
	both, token := issue(p.MachineIdentityID, release.ID, reportGrant)
	request(handler, base+target, token, 401)
	principal, err := s.AuthenticateMachineCredential(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	d = get()
	if !d.ConfigurationComplete || d.Credentials.Counts.ActiveWithBothScopes != 1 || len(d.Issues) != 0 || !find(d, both.ID).AuthenticationEligible {
		t.Fatalf("complete %+v", d)
	}
	// Credential scope and readiness agree with actual authorization checks.
	for _, scope := range []domain.MachineScope{release.MachineScope, {Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID}} {
		if err := s.CheckMachinePrincipalAuthorization(ctx, principal, scope); err != nil {
			t.Fatal(err)
		}
	}
	matchedHeader.ExternalRunID = "matched"
	second, err := s.IngestDeploymentObservation(ctx, principal, matchedHeader, []domain.ObservationEventInput{observedEvent("done", 1, domain.ObservationFinished, at, domain.ObservationEventData{Result: domain.ObservationSucceeded, Effect: domain.EffectChanged})})
	if err != nil {
		t.Fatal(err)
	}
	d = get()
	if d.Reporting.Latest.ObservationID != second.Run.ID || d.Reporting.Latest.ReleaseMatch != domain.ObservationMatched || d.Reporting.Latest.ReleaseID == nil {
		t.Fatalf("matched %+v", d.Reporting)
	}
	// A delayed event on an older run is the latest accepted report.
	late, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{observedEvent("progress", 2, domain.ObservationProgress, at, domain.ObservationEventData{Stage: "rollout"})})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateMachineIdentity(ctx, admin, org, "other reporter")
	if err != nil {
		t.Fatal(err)
	}
	otherSource := domain.MachineSource{System: "woodpecker", Instance: "synthetic"}
	if _, err = s.RegisterMachineSource(ctx, admin, org, other.ID, otherSource); err != nil {
		t.Fatal(err)
	}
	otherRelease, err := s.CreateMachineGrant(ctx, admin, org, other.ID, release.MachineScope)
	if err != nil {
		t.Fatal(err)
	}
	otherCred, _ := issue(other.ID, otherRelease.ID)
	otherPath := "/v1/machine-identities/" + string(other.ID) + "/reporting-diagnostics"
	otherDiag := request(handler, otherPath+target, "synthetic-admin", 200)
	if otherDiag.ObservationGrant.Status != domain.DiagnosticGrantMissing || find(otherDiag, otherCred.ID).ObservationScope != domain.DiagnosticGrantMissing || otherDiag.Reporting.EverReported {
		t.Fatalf("release-only %+v", otherDiag)
	}
	otherReport, err := s.CreateMachineGrant(ctx, admin, org, other.ID, domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID})
	if err != nil {
		t.Fatal(err)
	}
	_, otherToken := issue(other.ID, otherReport.ID)
	otherPrincipal, err := s.AuthenticateMachineCredential(ctx, otherToken)
	if err != nil {
		t.Fatal(err)
	}
	oh := matchedHeader
	oh.Source = otherSource
	for i := 0; i < 30; i++ {
		oh.ExternalRunID = "other-" + time.Unix(int64(i), 0).UTC().Format("150405")
		if _, err = s.IngestDeploymentObservation(ctx, otherPrincipal, oh, []domain.ObservationEventInput{start}); err != nil {
			t.Fatal(err)
		}
	}
	d = get()
	if d.Reporting.Latest.ObservationID != first.Run.ID || d.Reporting.Latest.ReleaseMatch != domain.ObservationUnmatched || !d.Reporting.Latest.LastReceivedAt.Equal(late.Run.Derived.LastReceivedAt) {
		t.Fatalf("old report lost %+v", d.Reporting)
	}
	request(handler, base+target+"&after="+string(otherCred.ID), "synthetic-admin", 400)
	// Expired and revoked records remain visible; lifecycle does not erase scope.
	expired, _ := issue(p.MachineIdentityID, release.ID, reportGrant)
	if _, err = s.pool.Exec(ctx, `UPDATE machine_credentials SET created_at=clock_timestamp()-interval '2 hours',expires_at=clock_timestamp()-interval '1 hour' WHERE id=$1`, expired.ID); err != nil {
		t.Fatal(err)
	}
	revoked, _ := issue(p.MachineIdentityID, release.ID, reportGrant)
	if _, err = s.RevokeMachineCredential(ctx, admin, org, p.MachineIdentityID, revoked.ID); err != nil {
		t.Fatal(err)
	}
	d = get()
	if d.Credentials.Counts.Expired != 1 || d.Credentials.Counts.Revoked != 1 || find(d, expired.ID).Status != domain.DiagnosticCredentialExpired || find(d, revoked.ID).Status != domain.DiagnosticCredentialRevoked || find(d, expired.ID).AuthenticationEligible || find(d, revoked.ID).AuthenticationEligible {
		t.Fatalf("lifecycle %+v", d.Credentials)
	}
	firstPage := request(handler, base+target+"&limit=2", "synthetic-admin", 200)
	if firstPage.Credentials.NextAfter == nil || len(firstPage.Credentials.Items) != 2 || firstPage.Credentials.Counts != d.Credentials.Counts {
		t.Fatalf("page %+v", firstPage.Credentials)
	}
	nextPage := request(handler, base+target+"&limit=2&after="+string(*firstPage.Credentials.NextAfter), "synthetic-admin", 200)
	if len(nextPage.Credentials.Items) != 2 || nextPage.Credentials.Items[0].ID == firstPage.Credentials.Items[1].ID || nextPage.Credentials.Counts != d.Credentials.Counts {
		t.Fatalf("next page %+v", nextPage.Credentials)
	}
	if _, err = s.RevokeMachineGrant(ctx, admin, org, p.MachineIdentityID, release.ID); err != nil {
		t.Fatal(err)
	}
	d = get()
	if d.ReleaseGrant.Status != domain.DiagnosticGrantRevoked || find(d, both.ID).ReleaseScope != domain.DiagnosticGrantRevoked || d.ConfigurationComplete {
		t.Fatalf("revoked grant %+v", d)
	}
	replacement, err := s.CreateMachineGrant(ctx, admin, org, p.MachineIdentityID, release.MachineScope)
	if err != nil {
		t.Fatal(err)
	}
	d = get()
	if d.ReleaseGrant.Status != domain.DiagnosticGrantActive || *d.ReleaseGrant.ActiveGrantID != replacement.ID || find(d, both.ID).ReleaseScope != domain.DiagnosticGrantRevoked || d.Credentials.Counts.ActiveWithReleaseScope != 0 {
		t.Fatalf("regrant expanded old scopes %+v", d)
	}
	if _, err = s.DisableDestinationBinding(ctx, admin, org, binding.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DisableMachineIdentity(ctx, admin, org, p.MachineIdentityID); err != nil {
		t.Fatal(err)
	}
	d = get()
	if d.ConfigurationComplete || d.Destination == nil || d.Destination.Enabled || d.Destination.Revision != 2 || d.Machine.Status != domain.MachineIdentityDisabled || d.Credentials.Counts.AuthenticationEligible != 0 || d.Reporting.Latest.BindingRevision == nil || *d.Reporting.Latest.BindingRevision != 1 || d.Reporting.Latest.ObservationID != first.Run.ID {
		t.Fatalf("disabled historical %+v", d)
	}
	// Verify diagnostic reads did not mutate audit or last-use metadata.
	var before, after int
	if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1`, org).Scan(&before); err != nil {
		t.Fatal(err)
	}
	again := get()
	if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1`, org).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after || !again.Machine.LastAuthenticatedAt.Equal(*d.Machine.LastAuthenticatedAt) || !again.Machine.LastAcceptedReportAt.Equal(*d.Machine.LastAcceptedReportAt) {
		t.Fatal("diagnostic mutated persistent metadata")
	}
	// Independent storage guard and real second tenant.
	query := domain.ReportingDiagnosticsQuery{ServiceID: f.service.ID, EnvironmentID: f.required.ID, Limit: 25}
	if _, err = s.GetReportingDiagnostics(ctx, f.requester.ID, org, p.MachineIdentityID, query); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatalf("member storage %v", err)
	}
	foreign := domain.OrganizationID("org_diagnostics_foreign")
	if _, err = s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'foreign-diagnostics','Foreign','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err = s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('diagnostics_foreign_admin',$1,$2,'admin','active',now())`, foreign, admin); err != nil {
		t.Fatal(err)
	}
	foreignMachine, err := s.CreateMachineIdentity(ctx, admin, foreign, "foreign reporter")
	if err != nil {
		t.Fatal(err)
	}
	request(handler, "/v1/machine-identities/"+string(foreignMachine.ID)+"/reporting-diagnostics"+target, "synthetic-admin", 404)
	foreignHandler, err := api.NewHandler(foreign, s, machineHTTPHumanAuth{admin: admin, member: f.requester.ID})
	if err != nil {
		t.Fatal(err)
	}
	request(foreignHandler, base+target, "synthetic-admin", 404)
	request(foreignHandler, "/v1/machine-identities/"+string(foreignMachine.ID)+"/reporting-diagnostics"+target, "synthetic-admin", 404)
}
