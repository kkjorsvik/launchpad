package api

import (
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type observationTargetRefDTO struct {
	ID   string `json:"id,omitempty"`
	Slug string `json:"slug,omitempty"`
}
type observationTargetDTO struct {
	Service     observationTargetRefDTO `json:"service"`
	Environment observationTargetRefDTO `json:"environment"`
}
type observationExternalRunDTO struct {
	PipelineTriggerCommit string                            `json:"pipeline_trigger_commit,omitempty"`
	ExpectedGitOpsCommit  string                            `json:"expected_gitops_commit,omitempty"`
	ID                    string                            `json:"id"`
	Attempt               *int32                            `json:"attempt,omitempty"`
	Job                   string                            `json:"job,omitempty"`
	Reference             *domain.ExternalPipelineReference `json:"reference,omitempty"`
}
type observationArtifactDTO struct {
	Name   string              `json:"name"`
	Type   domain.ArtifactType `json:"type"`
	Digest string              `json:"digest"`
}
type observationSourceDTO struct {
	RepositoryURL string `json:"repository_url,omitempty"`
	Commit        string `json:"commit"`
}
type observationReleaseDTO struct {
	ID        domain.ReleaseID         `json:"id,omitempty"`
	Sources   []observationSourceDTO   `json:"sources,omitempty"`
	Artifacts []observationArtifactDTO `json:"artifacts,omitempty"`
}
type observationDestinationDTO struct {
	Type    domain.DestinationType `json:"type"`
	Locator map[string]string      `json:"locator"`
}
type observationBindingDTO struct {
	ID       domain.DestinationBindingID `json:"id"`
	Revision int64                       `json:"revision"`
}
type observationVerificationDTO struct {
	Performed *bool  `json:"performed"`
	Method    string `json:"method"`
	Passed    *bool  `json:"passed"`
}
type observationRollbackDTO struct {
	Attempted *bool `json:"attempted"`
	Verified  *bool `json:"verified,omitempty"`
}
type observationFailureDTO struct {
	Code string `json:"code"`
}
type observationDataDTO struct {
	Stage            string                      `json:"stage,omitempty"`
	Result           domain.ObservationResult    `json:"result,omitempty"`
	Effect           domain.DestinationEffect    `json:"destination_effect,omitempty"`
	Failure          *observationFailureDTO      `json:"failure,omitempty"`
	ResultingRelease *observationReleaseDTO      `json:"resulting_release,omitempty"`
	Verification     *observationVerificationDTO `json:"verification,omitempty"`
	Rollback         *observationRollbackDTO     `json:"rollback,omitempty"`
}
type observationEventInputDTO struct {
	EventID    string                      `json:"event_id"`
	Sequence   int32                       `json:"sequence"`
	Kind       domain.ObservationEventKind `json:"kind"`
	OccurredAt time.Time                   `json:"occurred_at"`
	Data       *observationDataDTO         `json:"data"`
}
type observationReportDTO struct {
	Schema          int                        `json:"schema"`
	Source          machineSourceResponse      `json:"source"`
	Run             observationExternalRunDTO  `json:"run"`
	Kind            domain.ObservationKind     `json:"kind"`
	Target          observationTargetDTO       `json:"target"`
	Release         observationReleaseDTO      `json:"release"`
	PreviousRelease *observationReleaseDTO     `json:"previous_release,omitempty"`
	Destination     observationDestinationDTO  `json:"destination"`
	Binding         *observationBindingDTO     `json:"binding,omitempty"`
	Events          []observationEventInputDTO `json:"events"`
}

func (r observationReleaseDTO) domainRelease() domain.ObservedRelease {
	out := domain.ObservedRelease{ID: r.ID}
	for _, s := range r.Sources {
		out.Sources = append(out.Sources, domain.ObservedSource{RepositoryURL: s.RepositoryURL, Commit: s.Commit})
	}
	for _, a := range r.Artifacts {
		out.Artifacts = append(out.Artifacts, domain.ObservedArtifact{Name: a.Name, Type: a.Type, Digest: a.Digest})
	}
	return out
}
func formatObservationRelease(r domain.ObservedRelease) observationReleaseDTO {
	out := observationReleaseDTO{ID: r.ID}
	for _, s := range r.Sources {
		out.Sources = append(out.Sources, observationSourceDTO{RepositoryURL: s.RepositoryURL, Commit: s.Commit})
	}
	for _, a := range r.Artifacts {
		out.Artifacts = append(out.Artifacts, observationArtifactDTO{Name: a.Name, Type: a.Type, Digest: a.Digest})
	}
	return out
}
func formatObservationBinding(r *domain.ObservationBindingReference) *observationBindingDTO {
	if r == nil {
		return nil
	}
	return &observationBindingDTO{ID: r.ID, Revision: r.Revision}
}
func formatObservationData(d domain.ObservationEventData) observationDataDTO {
	out := observationDataDTO{Stage: d.Stage, Result: d.Result, Effect: d.Effect}
	if d.FailureCode != "" {
		out.Failure = &observationFailureDTO{Code: d.FailureCode}
	}
	if d.ResultingRelease != nil {
		v := formatObservationRelease(*d.ResultingRelease)
		out.ResultingRelease = &v
	}
	if d.Verification != nil {
		out.Verification = &observationVerificationDTO{Performed: &d.Verification.Performed, Method: d.Verification.Method, Passed: d.Verification.Passed}
	}
	if d.Rollback != nil {
		out.Rollback = &observationRollbackDTO{Attempted: &d.Rollback.Attempted, Verified: &d.Rollback.Verified}
	}
	return out
}

func (d observationReportDTO) toDomain() (domain.ObservationTarget, domain.ObservationHeader, []domain.ObservationEventInput, error) {
	target := domain.ObservationTarget{Service: domain.ObservationTargetRef{ID: d.Target.Service.ID, Slug: d.Target.Service.Slug}, Environment: domain.ObservationTargetRef{ID: d.Target.Environment.ID, Slug: d.Target.Environment.Slug}}
	h := domain.ObservationHeader{Source: domain.MachineSource{System: d.Source.System, Instance: d.Source.Instance}, ExternalRunID: d.Run.ID, Job: d.Run.Job, Pipeline: d.Run.Reference, PipelineTriggerCommit: d.Run.PipelineTriggerCommit, ExpectedGitOpsCommit: d.Run.ExpectedGitOpsCommit, Kind: d.Kind, Release: d.Release.domainRelease(), Destination: domain.ObservedDestination{Type: d.Destination.Type, Locator: d.Destination.Locator}}
	if d.Schema != 1 || !target.Service.Valid() || !target.Environment.Valid() {
		return target, h, nil, domain.ErrInvalidObservation
	}
	for _, ref := range []domain.ObservationTargetRef{target.Service, target.Environment} {
		v := ref.ID
		if v == "" {
			v = ref.Slug
		}
		if !identifierPattern.MatchString(v) {
			return target, h, nil, domain.ErrInvalidObservation
		}
	}
	if d.Run.Attempt != nil {
		if *d.Run.Attempt < 1 {
			return target, h, nil, domain.ErrInvalidObservation
		}
		h.Attempt = *d.Run.Attempt
	}
	if d.PreviousRelease != nil {
		r := d.PreviousRelease.domainRelease()
		h.PreviousRelease = &r
	}
	if d.Binding != nil {
		h.Binding = &domain.ObservationBindingReference{ID: d.Binding.ID, Revision: d.Binding.Revision}
	}
	if len(d.Events) == 0 || len(d.Events) > domain.MaxObservationBatch {
		return target, h, nil, domain.ErrObservationLimit
	}
	events := make([]domain.ObservationEventInput, 0, len(d.Events))
	for _, input := range d.Events {
		if input.Data == nil {
			return target, h, nil, domain.ErrInvalidObservation
		}
		data := input.Data
		out := domain.ObservationEventData{Stage: data.Stage, Result: data.Result, Effect: data.Effect}
		if data.Failure != nil {
			if data.Failure.Code == "" {
				return target, h, nil, domain.ErrInvalidObservation
			}
			out.FailureCode = data.Failure.Code
		}
		if data.ResultingRelease != nil {
			r := data.ResultingRelease.domainRelease()
			out.ResultingRelease = &r
		}
		if data.Verification != nil {
			if data.Verification.Performed == nil {
				return target, h, nil, domain.ErrInvalidObservation
			}
			out.Verification = &domain.ObservationVerificationClaim{Performed: *data.Verification.Performed, Method: data.Verification.Method, Passed: data.Verification.Passed}
		}
		if data.Rollback != nil {
			if data.Rollback.Attempted == nil || (*data.Rollback.Attempted && data.Rollback.Verified == nil) {
				return target, h, nil, domain.ErrInvalidObservation
			}
			out.Rollback = &domain.ObservationRollbackClaim{Attempted: *data.Rollback.Attempted}
			if data.Rollback.Verified != nil {
				out.Rollback.Verified = *data.Rollback.Verified
			}
		}
		events = append(events, domain.ObservationEventInput{EventID: input.EventID, Sequence: input.Sequence, Kind: input.Kind, OccurredAt: input.OccurredAt, Data: out})
	}
	return target, h, events, nil
}

type observationIdentityResponse struct {
	ReporterID domain.MachineIdentityID `json:"reporter_id"`
	Source     machineSourceResponse    `json:"source"`
}
type observationReportedResponse struct {
	Run             observationExternalRunDTO `json:"run"`
	Kind            domain.ObservationKind    `json:"kind"`
	Release         observationReleaseDTO     `json:"release"`
	PreviousRelease *observationReleaseDTO    `json:"previous_release,omitempty"`
	Destination     observationDestinationDTO `json:"destination"`
	Binding         *observationBindingDTO    `json:"binding,omitempty"`
	StartedAt       *time.Time                `json:"started_at"`
	FinishedAt      *time.Time                `json:"finished_at"`
	Terminal        *observationDataDTO       `json:"terminal,omitempty"`
}
type observationReleaseMatchResponse struct {
	ID             *domain.ReleaseID          `json:"id"`
	Match          domain.ObservationMatch    `json:"match"`
	ArtifactIDs    []domain.ReleaseArtifactID `json:"artifact_ids"`
	SourceMismatch bool                       `json:"source_mismatch"`
}
type observationBindingMatchResponse struct {
	Reference *observationBindingDTO  `json:"reference"`
	Match     domain.ObservationMatch `json:"match"`
	Disabled  bool                    `json:"disabled"`
}
type observationDerivedResponse struct {
	ServiceID       domain.ServiceID                `json:"service_id"`
	EnvironmentID   domain.EnvironmentID            `json:"environment_id"`
	State           domain.ObservationResult        `json:"state"`
	Stale           bool                            `json:"stale"`
	Release         observationReleaseMatchResponse `json:"release"`
	Binding         observationBindingMatchResponse `json:"binding"`
	FirstReceivedAt time.Time                       `json:"first_received_at"`
	LastReceivedAt  time.Time                       `json:"last_received_at"`
	EventCount      int                             `json:"event_count"`
	Flags           []string                        `json:"flags"`
	TerminalEventID string                          `json:"terminal_event_id,omitempty"`
}
type observationResponse struct {
	Baseline                *domain.VerificationBaseline `json:"baseline,omitempty"`
	RuntimeChecks           []domain.RuntimeCheck        `json:"runtime_checks,omitempty"`
	ArgoChecks              []domain.ArgoCheck           `json:"argo_checks,omitempty"`
	WoodpeckerChecks        []domain.WoodpeckerCheck     `json:"woodpecker_checks,omitempty"`
	ID                      domain.ObservationID         `json:"id"`
	Provenance              string                       `json:"provenance"`
	AuthorizationAssessment string                       `json:"authorization_assessment"`
	Identity                observationIdentityResponse  `json:"identity"`
	Reported                observationReportedResponse  `json:"reported"`
	Derived                 observationDerivedResponse   `json:"derived"`
	Verified                []struct{}                   `json:"verified"`
}

func formatObservation(run domain.ObservationRun) observationResponse {
	h := run.Reported
	p := run.Derived
	c := run.Correlation
	out := observationResponse{WoodpeckerChecks: run.WoodpeckerChecks, Baseline: run.Baseline, RuntimeChecks: run.RuntimeChecks, ArgoChecks: run.ArgoChecks, ID: run.ID, Provenance: "externally_observed", AuthorizationAssessment: "not_evaluated", Identity: observationIdentityResponse{ReporterID: run.ReporterID, Source: machineSourceResponse{System: h.Source.System, Instance: h.Source.Instance}},
		Reported: observationReportedResponse{Run: observationExternalRunDTO{ID: h.ExternalRunID, Attempt: &h.Attempt, Job: h.Job, Reference: h.Pipeline, PipelineTriggerCommit: h.PipelineTriggerCommit, ExpectedGitOpsCommit: h.ExpectedGitOpsCommit}, Kind: h.Kind, Release: formatObservationRelease(h.Release), Destination: observationDestinationDTO{Type: h.Destination.Type, Locator: h.Destination.Locator}, Binding: formatObservationBinding(h.Binding), StartedAt: p.StartedAt, FinishedAt: p.FinishedAt},
		Derived:  observationDerivedResponse{ServiceID: h.ServiceID, EnvironmentID: h.EnvironmentID, State: p.State, Stale: p.Stale, Release: observationReleaseMatchResponse{ID: c.ReleaseID, Match: c.ReleaseMatch, ArtifactIDs: append([]domain.ReleaseArtifactID{}, c.ArtifactIDs...), SourceMismatch: c.SourceMismatch}, Binding: observationBindingMatchResponse{Reference: formatObservationBinding(c.Binding), Match: c.BindingMatch, Disabled: c.BindingDisabled}, FirstReceivedAt: run.FirstReceivedAt, LastReceivedAt: p.LastReceivedAt, EventCount: p.EventCount, Flags: append([]string{}, p.Flags...)}, Verified: []struct{}{}}
	if h.PreviousRelease != nil {
		v := formatObservationRelease(*h.PreviousRelease)
		out.Reported.PreviousRelease = &v
	}
	if p.Terminal != nil {
		v := formatObservationData(p.Terminal.Data)
		out.Reported.Terminal = &v
		out.Derived.TerminalEventID = p.Terminal.EventID
	}
	return out
}

type observationEventReported struct {
	OccurredAt time.Time          `json:"occurred_at"`
	Data       observationDataDTO `json:"data"`
}
type observationEventDerived struct {
	ReceivedAt     time.Time `json:"received_at"`
	IngestSequence int64     `json:"ingest_seq"`
	Flags          []string  `json:"flags"`
}
type observationEventIdentity struct {
	ReporterID   domain.MachineIdentityID   `json:"reporter_id"`
	CredentialID domain.MachineCredentialID `json:"credential_id"`
}
type observationEventResponse struct {
	EventID  string                      `json:"event_id"`
	Sequence int32                       `json:"sequence"`
	Kind     domain.ObservationEventKind `json:"kind"`
	Reported observationEventReported    `json:"reported"`
	Derived  observationEventDerived     `json:"derived"`
	Identity observationEventIdentity    `json:"identity"`
}

func observationEventFlags(e domain.ObservationEvent) []string {
	flags := []string{}
	if e.BindingChanged {
		flags = append(flags, "binding_changed_during_run")
	}
	if e.ReceivedAt.Sub(e.OccurredAt) > 15*time.Minute {
		flags = append(flags, "late_report")
	}
	if e.Data.Rollback != nil && e.Data.Rollback.Attempted && !e.Data.Rollback.Verified {
		flags = append(flags, "rollback_failed")
	}
	if e.OccurredAt.After(e.ReceivedAt.Add(5 * time.Minute)) {
		flags = append(flags, "source_time_in_future")
	}
	return flags
}
func formatObservationEvent(e domain.ObservationEvent) observationEventResponse {
	return observationEventResponse{EventID: e.EventID, Sequence: e.Sequence, Kind: e.Kind, Reported: observationEventReported{OccurredAt: e.OccurredAt, Data: formatObservationData(e.Data)}, Derived: observationEventDerived{ReceivedAt: e.ReceivedAt, IngestSequence: e.IngestSequence, Flags: observationEventFlags(e)}, Identity: observationEventIdentity{ReporterID: e.ReporterID, CredentialID: e.CredentialID}}
}
