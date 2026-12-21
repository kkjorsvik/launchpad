package domain

import (
	"errors"
	"time"
)

var ErrInvalidOperationalSummary = errors.New("invalid operational summary query")

type SummaryRange string

const (
	Range24Hours        SummaryRange = "24h"
	Range7Days          SummaryRange = "7d"
	Range30Days         SummaryRange = "30d"
	DefaultSummaryLimit              = 25
	MaxSummaryLimit                  = 100
	SummaryRecentLimit               = 10
	SummarySourceLimit               = 20
)

func (r SummaryRange) Duration() (time.Duration, error) {
	switch r {
	case Range24Hours:
		return 24 * time.Hour, nil
	case Range7Days:
		return 7 * 24 * time.Hour, nil
	case Range30Days:
		return 30 * 24 * time.Hour, nil
	default:
		return 0, ErrInvalidOperationalSummary
	}
}

type SummaryWindow struct {
	Range SummaryRange `json:"range"`
	Since time.Time    `json:"since"`
	AsOf  time.Time    `json:"as_of"`
}

func NewSummaryWindow(r SummaryRange, now time.Time) (SummaryWindow, error) {
	d, err := r.Duration()
	if err != nil {
		return SummaryWindow{}, err
	}
	return SummaryWindow{Range: r, Since: now.UTC().Add(-d), AsOf: now.UTC()}, nil
}

type SummaryCounts struct {
	Total      int64 `json:"total"`
	Succeeded  int64 `json:"succeeded"`
	Failed     int64 `json:"failed"`
	RolledBack int64 `json:"rolled_back"`
	Disputed   int64 `json:"disputed"`
	InProgress int64 `json:"in_progress"`
	Cancelled  int64 `json:"cancelled"`
	NoChange   int64 `json:"no_change"`
	Refused    int64 `json:"refused"`
	Stale      int64 `json:"stale"`
}

func (c *SummaryCounts) Add(state ObservationResult, stale bool, n int64) error {
	switch state {
	case ObservationSucceeded:
		c.Succeeded += n
	case ObservationFailed:
		c.Failed += n
	case ObservationRolledBack:
		c.RolledBack += n
	case ObservationDisputed:
		c.Disputed += n
	case ObservationInProgress:
		c.InProgress += n
	case ObservationCancelled:
		c.Cancelled += n
	case ObservationNoChange:
		c.NoChange += n
	case ObservationRefused:
		c.Refused += n
	default:
		return ErrInvalidObservation
	}
	c.Total += n
	if stale {
		c.Stale += n
	}
	return nil
}

type SummaryCorrelation struct {
	Matched       int64 `json:"matched"`
	NotMatched    int64 `json:"not_matched"`
	ArtifactsOnly int64 `json:"artifacts_only"`
	ReferenceOnly int64 `json:"reference_only"`
	Ambiguous     int64 `json:"ambiguous"`
	Unmatched     int64 `json:"unmatched"`
}

func (c *SummaryCorrelation) Add(match ObservationMatch, n int64) error {
	switch match {
	case ObservationMatched:
		c.Matched += n
		return nil
	case ObservationArtifactsOnly:
		c.ArtifactsOnly += n
	case ObservationReferenceOnly:
		c.ReferenceOnly += n
	case ObservationAmbiguous:
		c.Ambiguous += n
	case ObservationUnmatched:
		c.Unmatched += n
	default:
		return ErrInvalidObservation
	}
	c.NotMatched += n
	return nil
}

type SummaryBucket struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
}
type SummaryDay struct {
	Day   string `json:"day"`
	Count int64  `json:"count"`
}

// SummaryObservation deliberately excludes source instance, external run IDs,
// machine/credential IDs, locators, event payloads and verification claims.
type SummaryObservation struct {
	ID              ObservationID         `json:"id"`
	ServiceID       ServiceID             `json:"service_id"`
	EnvironmentID   EnvironmentID         `json:"environment_id"`
	FirstReceivedAt time.Time             `json:"first_received_at"`
	LastReceivedAt  time.Time             `json:"last_received_at"`
	State           ObservationResult     `json:"state"`
	Stale           bool                  `json:"stale"`
	SourceSystem    string                `json:"source_system"`
	DestinationType DestinationType       `json:"destination_type"`
	ReleaseID       *ReleaseID            `json:"release_id"`
	ReleaseMatch    ObservationMatch      `json:"release_match"`
	BindingID       *DestinationBindingID `json:"binding_id"`
	BindingRevision *int64                `json:"binding_revision"`
	BindingMatch    ObservationMatch      `json:"binding_match"`
}
type DashboardSummary struct {
	Window                 SummaryWindow        `json:"window"`
	VisibleServices        int64                `json:"visible_services"`
	AssociatedEnvironments int64                `json:"associated_environments"`
	RegisteredDestinations int64                `json:"registered_destinations"`
	NeverReportedServices  int64                `json:"never_reported_services"`
	Observations           SummaryCounts        `json:"observations"`
	ReleaseCorrelation     SummaryCorrelation   `json:"release_correlation"`
	RecentActivity         []SummaryObservation `json:"recent_activity"`
	ByDay                  []SummaryDay         `json:"by_day"`
	BySourceSystem         []SummaryBucket      `json:"by_source_system"`
	OtherSourceSystemCount int64                `json:"other_source_system_count"`
	ByDestinationType      []SummaryBucket      `json:"by_destination_type"`
}
type ServiceSummaryQuery struct {
	Range         SummaryRange
	Limit         int
	After         ServiceID
	ServiceID     ServiceID
	Search        string
	TeamID        TeamID
	ProjectID     ProjectID
	EnvironmentID EnvironmentID
	Reporting     string
	Sort          ServiceSummarySort
}

func (q ServiceSummaryQuery) Validate() error {
	if _, err := q.Range.Duration(); err != nil || q.Limit < 1 || q.Limit > MaxSummaryLimit || (q.After != "" && q.ServiceID != "") {
		return ErrInvalidOperationalSummary
	}
	return q.validateCatalogOptions()
}

type SummaryService struct {
	ID           ServiceID  `json:"id"`
	Name         string     `json:"name"`
	Slug         string     `json:"slug"`
	OwningTeamID TeamID     `json:"owning_team_id"`
	ProjectID    *ProjectID `json:"project_id"`
	Revision     int64      `json:"revision"`
}
type SummaryDestination struct {
	ID       DestinationBindingID `json:"id"`
	Revision int64                `json:"revision"`
	Type     DestinationType      `json:"type"`
	Enabled  bool                 `json:"enabled"`
}
type SummaryEnvironment struct {
	Baseline                 *VerificationBaseline `json:"baseline,omitempty"`
	ID                       EnvironmentID         `json:"id"`
	Name                     string                `json:"name"`
	Slug                     string                `json:"slug"`
	Destination              *SummaryDestination   `json:"destination"`
	LatestReportedDeployment *SummaryObservation   `json:"latest_reported_deployment"`
}
type SummaryRelease struct {
	ID           ReleaseID `json:"id"`
	CreatedAt    time.Time `json:"created_at"`
	SourceCommit string    `json:"source_commit"`
}
type ServiceOperationalSummary struct {
	Service                 SummaryService       `json:"service"`
	Capabilities            ServiceCapabilities  `json:"capabilities"`
	Environments            []SummaryEnvironment `json:"environments"`
	LatestRegisteredRelease *SummaryRelease      `json:"latest_registered_release"`
	Observations            SummaryCounts        `json:"observations"`
	ReleaseCorrelation      SummaryCorrelation   `json:"release_correlation"`
	LastReceivedAt          *time.Time           `json:"last_received_at"`
	NeverReported           bool                 `json:"never_reported"`
}
type ServiceSummaryPage struct {
	Window    SummaryWindow               `json:"window"`
	Total     int64                       `json:"total"`
	Items     []ServiceOperationalSummary `json:"items"`
	NextAfter *ServiceID                  `json:"next_after"`
}
