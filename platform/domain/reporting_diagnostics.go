package domain

import (
	"errors"
	"time"
)

var ErrInvalidReportingDiagnostics = errors.New("invalid reporting diagnostics query")

const (
	DefaultDiagnosticCredentialLimit = 25
	MaxDiagnosticCredentialLimit     = 100
)

type ReportingDiagnosticsQuery struct {
	ServiceID     ServiceID
	EnvironmentID EnvironmentID
	Limit         int
	After         MachineCredentialID
}

func (q ReportingDiagnosticsQuery) Validate() error {
	if q.ServiceID == "" || q.EnvironmentID == "" || q.Limit < 1 || q.Limit > MaxDiagnosticCredentialLimit {
		return ErrInvalidReportingDiagnostics
	}
	return nil
}

type DiagnosticGrantStatus string

const (
	DiagnosticGrantActive  DiagnosticGrantStatus = "active"
	DiagnosticGrantRevoked DiagnosticGrantStatus = "revoked"
	DiagnosticGrantMissing DiagnosticGrantStatus = "missing"
)

type DiagnosticGrant struct {
	Capability    MachineCapability     `json:"capability"`
	Status        DiagnosticGrantStatus `json:"status"`
	ActiveGrantID *MachineGrantID       `json:"active_grant_id"`
	RevokedCount  int64                 `json:"revoked_count"`
}

func (g *DiagnosticGrant) SetStatus() {
	g.Status = DiagnosticGrantMissing
	if g.ActiveGrantID != nil {
		g.Status = DiagnosticGrantActive
	} else if g.RevokedCount > 0 {
		g.Status = DiagnosticGrantRevoked
	}
}

type DiagnosticCredentialStatus string

const (
	DiagnosticCredentialActive  DiagnosticCredentialStatus = "active"
	DiagnosticCredentialExpired DiagnosticCredentialStatus = "expired"
	DiagnosticCredentialRevoked DiagnosticCredentialStatus = "revoked"
)

// Credential lifecycle alone does not imply authorization; scope states
// refer to the immutable assigned grant IDs intersected with live grants.
type DiagnosticCredential struct {
	ID                     MachineCredentialID        `json:"id"`
	Status                 DiagnosticCredentialStatus `json:"status"`
	CreatedAt              time.Time                  `json:"created_at"`
	ExpiresAt              time.Time                  `json:"expires_at"`
	RevokedAt              *time.Time                 `json:"revoked_at"`
	LastAuthenticatedAt    *time.Time                 `json:"last_authenticated_at"`
	ReleaseScope           DiagnosticGrantStatus      `json:"release_scope"`
	ObservationScope       DiagnosticGrantStatus      `json:"observation_scope"`
	HasLiveGrants          bool                       `json:"has_live_grants"`
	AuthenticationEligible bool                       `json:"authentication_eligible"`
}

type DiagnosticCredentialCounts struct {
	Total                      int64 `json:"total"`
	Active                     int64 `json:"active"`
	Expired                    int64 `json:"expired"`
	Revoked                    int64 `json:"revoked"`
	AuthenticationEligible     int64 `json:"authentication_eligible"`
	ActiveWithReleaseScope     int64 `json:"active_with_release_scope"`
	ActiveWithObservationScope int64 `json:"active_with_observation_scope"`
	ActiveWithBothScopes       int64 `json:"active_with_both_scopes"`
}
type DiagnosticCredentials struct {
	Counts    DiagnosticCredentialCounts `json:"counts"`
	Items     []DiagnosticCredential     `json:"items"`
	NextAfter *MachineCredentialID       `json:"next_after"`
}
type DiagnosticSource struct {
	System   string `json:"system"`
	Instance string `json:"instance"`
}
type DiagnosticIdentity struct {
	ID                   MachineIdentityID     `json:"id"`
	Status               MachineIdentityStatus `json:"status"`
	Source               *DiagnosticSource     `json:"source"`
	LastAuthenticatedAt  *time.Time            `json:"last_authenticated_at"`
	LastAcceptedReportAt *time.Time            `json:"last_accepted_report_at"`
}
type DiagnosticDestination struct {
	ID       DestinationBindingID `json:"id"`
	Revision int64                `json:"revision"`
	Type     DestinationType      `json:"type"`
	Enabled  bool                 `json:"enabled"`
}
type DiagnosticAcceptedReport struct {
	ObservationID   ObservationID         `json:"observation_id"`
	FirstReceivedAt time.Time             `json:"first_received_at"`
	LastReceivedAt  time.Time             `json:"last_received_at"`
	ReleaseID       *ReleaseID            `json:"release_id"`
	ReleaseMatch    ObservationMatch      `json:"release_match"`
	BindingID       *DestinationBindingID `json:"binding_id"`
	BindingRevision *int64                `json:"binding_revision"`
	BindingMatch    ObservationMatch      `json:"binding_match"`
}
type DiagnosticReportingEvidence struct {
	EverReported bool                      `json:"ever_reported"`
	Latest       *DiagnosticAcceptedReport `json:"latest"`
}
type ReportingDiagnostics struct {
	AsOf                  time.Time                   `json:"as_of"`
	ServiceID             ServiceID                   `json:"service_id"`
	EnvironmentID         EnvironmentID               `json:"environment_id"`
	Associated            bool                        `json:"associated"`
	Destination           *DiagnosticDestination      `json:"destination"`
	Machine               DiagnosticIdentity          `json:"machine"`
	ReleaseGrant          DiagnosticGrant             `json:"release_grant"`
	ObservationGrant      DiagnosticGrant             `json:"observation_grant"`
	Credentials           DiagnosticCredentials       `json:"credentials"`
	Reporting             DiagnosticReportingEvidence `json:"reporting"`
	ConfigurationComplete bool                        `json:"configuration_complete"`
	Issues                []string                    `json:"issues"`
}

// AssessConfiguration is a guide to persisted configuration for a reporter
// using one credential for both operations. It is not a credential check,
// authorization decision, or proof of reachability/runtime health.
func (d *ReportingDiagnostics) AssessConfiguration() {
	d.Issues = []string{}
	if !d.Associated {
		d.Issues = append(d.Issues, "service_environment_not_associated")
	}
	if d.Destination == nil {
		d.Issues = append(d.Issues, "destination_missing")
	} else if !d.Destination.Enabled {
		d.Issues = append(d.Issues, "destination_disabled")
	}
	if d.Machine.Status != MachineIdentityActive {
		d.Issues = append(d.Issues, "identity_disabled")
	}
	if d.Machine.Source == nil {
		d.Issues = append(d.Issues, "source_missing")
	}
	d.ReleaseGrant.SetStatus()
	d.ObservationGrant.SetStatus()
	if d.ReleaseGrant.Status != DiagnosticGrantActive {
		d.Issues = append(d.Issues, "release_grant_"+string(d.ReleaseGrant.Status))
	}
	if d.ObservationGrant.Status != DiagnosticGrantActive {
		d.Issues = append(d.Issues, "observation_grant_"+string(d.ObservationGrant.Status))
	}
	c := d.Credentials.Counts
	if c.Total == 0 {
		d.Issues = append(d.Issues, "credentials_missing")
	} else if c.Active == 0 {
		d.Issues = append(d.Issues, "no_active_credentials")
	}
	if d.ReleaseGrant.Status == DiagnosticGrantActive && c.ActiveWithReleaseScope == 0 {
		d.Issues = append(d.Issues, "release_scope_not_covered")
	}
	if d.ObservationGrant.Status == DiagnosticGrantActive && c.ActiveWithObservationScope == 0 {
		d.Issues = append(d.Issues, "observation_scope_not_covered")
	}
	if c.ActiveWithReleaseScope > 0 && c.ActiveWithObservationScope > 0 && c.ActiveWithBothScopes == 0 {
		d.Issues = append(d.Issues, "combined_credential_missing")
	}
	d.ConfigurationComplete = len(d.Issues) == 0 && c.ActiveWithBothScopes > 0
	d.Reporting.EverReported = d.Reporting.Latest != nil
}
