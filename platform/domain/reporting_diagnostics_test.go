package domain

import (
	"slices"
	"testing"
)

func TestReportingDiagnosticAssessment(t *testing.T) {
	var d ReportingDiagnostics
	d.Machine.Status = MachineIdentityActive
	d.AssessConfiguration()
	for _, issue := range []string{"service_environment_not_associated", "destination_missing", "source_missing", "release_grant_missing", "observation_grant_missing", "credentials_missing"} {
		if !slices.Contains(d.Issues, issue) {
			t.Fatalf("missing %s: %v", issue, d.Issues)
		}
	}
	if d.ConfigurationComplete {
		t.Fatal("missing config marked complete")
	}
	d.Associated = true
	d.Destination = &DiagnosticDestination{Enabled: true}
	d.Machine.Source = &DiagnosticSource{System: "ci", Instance: "fixture"}
	release, report := MachineGrantID("grant_release"), MachineGrantID("grant_report")
	d.ReleaseGrant.ActiveGrantID = &release
	d.ObservationGrant.ActiveGrantID = &report
	d.Credentials.Counts = DiagnosticCredentialCounts{Total: 2, Active: 2, ActiveWithReleaseScope: 1, ActiveWithObservationScope: 1}
	d.AssessConfiguration()
	if d.ConfigurationComplete || !slices.Contains(d.Issues, "combined_credential_missing") {
		t.Fatalf("split %+v", d)
	}
	d.Credentials.Counts.ActiveWithBothScopes = 1
	d.AssessConfiguration()
	if !d.ConfigurationComplete || len(d.Issues) != 0 || d.Reporting.EverReported {
		t.Fatalf("complete %+v", d)
	}
	d.Machine.Status = MachineIdentityDisabled
	d.Destination.Enabled = false
	d.ReleaseGrant.ActiveGrantID = nil
	d.ReleaseGrant.RevokedCount = 1
	d.AssessConfiguration()
	if d.ConfigurationComplete || d.ReleaseGrant.Status != DiagnosticGrantRevoked || !slices.Contains(d.Issues, "identity_disabled") || !slices.Contains(d.Issues, "destination_disabled") {
		t.Fatalf("disabled %+v", d)
	}
}
