package domain

import (
	"errors"
	"time"
)

type ObservationID string
type ObservationKind string
type ObservationEventKind string
type ObservationResult string
type DestinationEffect string
type ObservationMatch string

const (
	ObservationDeploy        ObservationKind      = "deploy"
	ObservationRollback      ObservationKind      = "rollback"
	ObservationStarted       ObservationEventKind = "started"
	ObservationProgress      ObservationEventKind = "progress"
	ObservationFinished      ObservationEventKind = "finished"
	ObservationSucceeded     ObservationResult    = "succeeded"
	ObservationFailed        ObservationResult    = "failed"
	ObservationRolledBack    ObservationResult    = "rolled_back"
	ObservationCancelled     ObservationResult    = "cancelled"
	ObservationNoChange      ObservationResult    = "no_change"
	ObservationRefused       ObservationResult    = "refused"
	ObservationInProgress    ObservationResult    = "in_progress"
	ObservationDisputed      ObservationResult    = "disputed"
	EffectChanged            DestinationEffect    = "changed"
	EffectUnchanged          DestinationEffect    = "unchanged"
	EffectUnknown            DestinationEffect    = "unknown"
	EffectRestored           DestinationEffect    = "restored"
	ObservationMatched       ObservationMatch     = "matched"
	ObservationArtifactsOnly ObservationMatch     = "artifacts_only"
	ObservationReferenceOnly ObservationMatch     = "reference_only"
	ObservationAmbiguous     ObservationMatch     = "ambiguous"
	ObservationUnmatched     ObservationMatch     = "unmatched"
	ObservationMismatch      ObservationMatch     = "mismatch"
	ObservationNoBinding     ObservationMatch     = "no_binding"
)

var (
	ErrInvalidObservation          = errors.New("invalid deployment observation")
	ErrObservationIdentityConflict = errors.New("observation header conflict")
	ErrObservationEventConflict    = errors.New("observation event conflict")
	ErrObservationSequenceConflict = errors.New("observation sequence conflict")
	ErrObservationReleaseMismatch  = errors.New("observation release mismatch")
	ErrObservationLimit            = errors.New("observation event limit exceeded")
)

const DefaultObservationStaleAfter = 24 * time.Hour
const MaxObservationEvents = 200
const MaxObservationBatch = 20

// Reported references are claims, not verified release or destination identity.
type ObservedArtifact struct {
	Name   string
	Type   ArtifactType
	Digest string
}
type ObservedSource struct {
	RepositoryURL string
	Commit        string
}
type ObservedRelease struct {
	ID        ReleaseID
	Sources   []ObservedSource
	Artifacts []ObservedArtifact
}
type ObservedDestination struct {
	Type    DestinationType
	Locator map[string]string
}
type ObservationBindingReference struct {
	ID       DestinationBindingID
	Revision int64
}

// ExternalPipelineReference is reporter-supplied display metadata, not independently
// verified pipeline identity. Source, ExternalRunID, Attempt and Job remain the
// immutable correlation identity.
type ExternalPipelineReference struct {
	Repository string `json:"repository"`
	Workflow   string `json:"workflow,omitempty"`
	Number     string `json:"number"`
	Label      string `json:"label,omitempty"`
	URL        string `json:"url,omitempty"`
}

type ObservationHeader struct {
	Source                MachineSource
	ExternalRunID         string
	Attempt               int32
	Job                   string
	ServiceID             ServiceID
	EnvironmentID         EnvironmentID
	Kind                  ObservationKind
	Release               ObservedRelease
	PreviousRelease       *ObservedRelease
	Destination           ObservedDestination
	Binding               *ObservationBindingReference
	PipelineTriggerCommit string                     `json:",omitempty"`
	ExpectedGitOpsCommit  string                     `json:",omitempty"`
	Pipeline              *ExternalPipelineReference `json:",omitempty"`
}

type ObservationVerificationClaim struct {
	Performed bool
	Method    string
	Passed    *bool
}
type ObservationRollbackClaim struct {
	Attempted bool
	Verified  bool
}
type ObservationEventData struct {
	Stage            string
	Result           ObservationResult
	Effect           DestinationEffect
	FailureCode      string
	ResultingRelease *ObservedRelease
	Verification     *ObservationVerificationClaim
	Rollback         *ObservationRollbackClaim
}

type ObservationEventInput struct {
	EventID    string
	Sequence   int32
	Kind       ObservationEventKind
	OccurredAt time.Time
	Data       ObservationEventData
}

// Receipt metadata is set by persistence, never by a report.
type ObservationEvent struct {
	ObservationEventInput
	ReceivedAt     time.Time
	IngestSequence int64
	ReporterID     MachineIdentityID
	CredentialID   MachineCredentialID
	BindingChanged bool
}

type ObservationCorrelation struct {
	ReleaseID       *ReleaseID
	ReleaseMatch    ObservationMatch
	ArtifactIDs     []ReleaseArtifactID
	SourceMismatch  bool
	Binding         *ObservationBindingReference
	BindingMatch    ObservationMatch
	BindingDisabled bool
}

type ObservationProjection struct {
	State          ObservationResult
	Terminal       *ObservationEvent
	StartedAt      *time.Time
	FinishedAt     *time.Time
	LastReceivedAt time.Time
	EventCount     int
	Flags          []string
	Stale          bool
}

// ObservationRun projects pipeline events. Detail reads attach independent
// Argo checks without changing the projection or authorization assessment.
type ObservationRun struct {
	ID                      ObservationID
	OrganizationID          OrganizationID
	ReporterID              MachineIdentityID
	Reported                ObservationHeader
	Correlation             ObservationCorrelation
	FirstReceivedAt         time.Time
	Events                  []ObservationEvent
	Derived                 ObservationProjection
	Provenance              string
	AuthorizationAssessment string
	Baseline                *VerificationBaseline
	RuntimeChecks           []RuntimeCheck
	ArgoChecks              []ArgoCheck
	WoodpeckerChecks        []WoodpeckerCheck
	Verified                ObservationVerifiedEvidence
}
type ObservationVerifiedEvidence struct{ Performed bool }

type ObservationIngestResult struct {
	Run              ObservationRun
	AcceptedEventIDs []string
	ReplayedEventIDs []string
}
