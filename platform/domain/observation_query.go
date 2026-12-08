package domain

import "time"

// ObservationTargetRef selects one existing organization-scoped catalog
// record. The reporting transaction resolves it before checking scope.
type ObservationTargetRef struct{ ID, Slug string }
type ObservationTarget struct{ Service, Environment ObservationTargetRef }

func (r ObservationTargetRef) Valid() bool { return (r.ID == "") != (r.Slug == "") }

type ObservationCursor struct {
	FirstReceivedAt time.Time
	ID              ObservationID
}

type ObservationListQuery struct {
	ServiceID       ServiceID
	EnvironmentID   EnvironmentID
	DestinationType DestinationType
	BindingID       DestinationBindingID
	State           ObservationResult
	Kind            ObservationKind
	SourceSystem    string
	ReleaseID       ReleaseID
	Stale           *bool
	Since           *time.Time
	Until           *time.Time
	ReleaseMatch    ObservationMatch
	Limit           int
	After           *ObservationCursor
}
type ObservationPage struct {
	Items []ObservationRun
	Next  *ObservationCursor
}

func (q ObservationListQuery) Validate() error {
	if q.Limit < 1 || q.Limit > 100 || (q.After != nil && (q.After.ID == "" || q.After.FirstReceivedAt.IsZero())) {
		return ErrInvalidObservation
	}
	switch q.State {
	case "", ObservationInProgress, ObservationSucceeded, ObservationFailed, ObservationRolledBack, ObservationCancelled, ObservationNoChange, ObservationRefused, ObservationDisputed:
	default:
		return ErrInvalidObservation
	}
	switch q.DestinationType {
	case "", DestinationECS, DestinationKubernetes, DestinationS3:
	default:
		return ErrInvalidObservation
	}
	switch q.ReleaseMatch {
	case "", ObservationMatched, ObservationArtifactsOnly, ObservationReferenceOnly, ObservationAmbiguous, ObservationUnmatched, ObservationMatch("not_matched"):
	default:
		return ErrInvalidObservation
	}
	if q.Since != nil && q.Until != nil && !q.Since.Before(*q.Until) {
		return ErrInvalidObservation
	}
	if q.Kind != "" && q.Kind != ObservationDeploy && q.Kind != ObservationRollback {
		return ErrInvalidObservation
	}
	return nil
}
