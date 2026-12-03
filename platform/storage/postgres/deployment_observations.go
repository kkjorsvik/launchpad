package postgres

import (
	"bytes"
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/observations"
)

const observationColumns = `id,organization_id,reporter_identity_id,first_received_at,reported_header,header_hash,release_id,release_match,artifact_ids,source_mismatch,binding_id,binding_revision,binding_match,binding_disabled`

func observationError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	for _, safe := range []error{domain.ErrNotFound, domain.ErrAccessDenied, domain.ErrConflict, domain.ErrInvalidObservation, domain.ErrObservationIdentityConflict, domain.ErrObservationEventConflict, domain.ErrObservationSequenceConflict, domain.ErrObservationReleaseMismatch, domain.ErrObservationLimit} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	if errors.Is(translateConstraintError(err), domain.ErrConflict) {
		return domain.ErrConflict
	}
	return errors.New("deployment observation operation failed")
}

func scanObservation(row pgx.Row) (domain.ObservationRun, []byte, error) {
	var r domain.ObservationRun
	var hash []byte
	var bindingID *domain.DestinationBindingID
	var revision *int64
	c := &r.Correlation
	err := row.Scan(&r.ID, &r.OrganizationID, &r.ReporterID, &r.FirstReceivedAt, &r.Reported, &hash, &c.ReleaseID, &c.ReleaseMatch, &c.ArtifactIDs, &c.SourceMismatch, &bindingID, &revision, &c.BindingMatch, &c.BindingDisabled)
	if err != nil {
		return domain.ObservationRun{}, nil, observationError(err)
	}
	if bindingID != nil && revision != nil {
		c.Binding = &domain.ObservationBindingReference{ID: *bindingID, Revision: *revision}
	}
	r.Provenance = "externally_observed"
	r.AuthorizationAssessment = "not_evaluated"
	return r, hash, nil
}

type storedObservationEvent struct {
	event domain.ObservationEvent
	hash  []byte
}

func loadObservationEvents(ctx context.Context, tx pgx.Tx, r domain.ObservationRun) ([]storedObservationEvent, error) {
	rows, err := tx.Query(ctx, `SELECT payload,payload_hash,received_at,ingest_sequence,reporter_identity_id,credential_id,binding_changed FROM deployment_observation_events WHERE organization_id=$1 AND run_id=$2 ORDER BY ingest_sequence`, r.OrganizationID, r.ID)
	if err != nil {
		return nil, observationError(err)
	}
	defer rows.Close()
	result := make([]storedObservationEvent, 0)
	for rows.Next() {
		var item storedObservationEvent
		e := &item.event
		if err := rows.Scan(&e.ObservationEventInput, &item.hash, &e.ReceivedAt, &e.IngestSequence, &e.ReporterID, &e.CredentialID, &e.BindingChanged); err != nil {
			return nil, observationError(err)
		}
		result = append(result, item)
	}
	return result, observationError(rows.Err())
}

func projectObservation(run *domain.ObservationRun, stored []storedObservationEvent, now time.Time, staleAfter time.Duration) {
	run.Events = make([]domain.ObservationEvent, 0, len(stored))
	for _, s := range stored {
		run.Events = append(run.Events, s.event)
	}
	sort.Slice(run.Events, func(i, j int) bool {
		a, b := run.Events[i], run.Events[j]
		if !a.OccurredAt.Equal(b.OccurredAt) {
			return a.OccurredAt.Before(b.OccurredAt)
		}
		if a.Sequence != b.Sequence {
			return a.Sequence < b.Sequence
		}
		return a.IngestSequence < b.IngestSequence
	})
	run.Derived = observations.Project(run.Reported, run.Correlation, run.Events, run.FirstReceivedAt, now, staleAfter)
}

// IngestDeploymentObservation accepts a trusted, already authenticated machine
// principal. Recheck its live credential and exact grant under the organization
// lock in a fresh read-committed transaction; never authorize a deployment.
func (store *Store) IngestDeploymentObservation(ctx context.Context, p domain.MachinePrincipal, header domain.ObservationHeader, events []domain.ObservationEventInput) (domain.ObservationIngestResult, error) {
	return store.ingestDeploymentObservation(ctx, p, header, events, nil)
}

// ReportDeploymentObservation resolves ID/slug selectors inside the same
// organization-locked ingest transaction before checking the exact grant.
func (store *Store) ReportDeploymentObservation(ctx context.Context, p domain.MachinePrincipal, target domain.ObservationTarget, header domain.ObservationHeader, events []domain.ObservationEventInput) (domain.ObservationIngestResult, error) {
	if !target.Service.Valid() || !target.Environment.Valid() {
		return domain.ObservationIngestResult{}, domain.ErrInvalidObservation
	}
	return store.ingestDeploymentObservation(ctx, p, header, events, &target)
}
func (store *Store) ingestDeploymentObservation(ctx context.Context, p domain.MachinePrincipal, header domain.ObservationHeader, events []domain.ObservationEventInput, target *domain.ObservationTarget) (domain.ObservationIngestResult, error) {

	var result domain.ObservationIngestResult
	if p.OrganizationID == "" || (target == nil && (header.ServiceID == "" || header.EnvironmentID == "")) {
		return result, domain.ErrAccessDenied
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return result, observationError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var orgStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM organizations WHERE id=$1 FOR UPDATE`, p.OrganizationID).Scan(&orgStatus); err != nil || orgStatus != string(domain.OrganizationActive) {
		return result, domain.ErrAccessDenied
	}
	if target != nil {
		err := tx.QueryRow(ctx, `SELECT s.id,e.id FROM service_environments se JOIN services s ON s.organization_id=se.organization_id AND s.id=se.service_id JOIN environments e ON e.organization_id=se.organization_id AND e.id=se.environment_id
  WHERE se.organization_id=$1 AND (($2<>'' AND s.id=$2) OR ($3<>'' AND s.slug=$3)) AND (($4<>'' AND e.id=$4) OR ($5<>'' AND e.slug=$5))`, p.OrganizationID, target.Service.ID, target.Service.Slug, target.Environment.ID, target.Environment.Slug).Scan(&header.ServiceID, &header.EnvironmentID)
		if err != nil {
			return result, domain.ErrAccessDenied
		}
	}
	scope := domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: header.ServiceID, EnvironmentID: &header.EnvironmentID}
	if err := checkMachinePrincipalAuthorization(ctx, tx, p, scope); err != nil {
		return result, domain.ErrAccessDenied
	}
	if header.Source != p.Source {
		return result, domain.ErrAccessDenied
	}
	if len(events) == 0 || len(events) > domain.MaxObservationBatch {
		return result, domain.ErrObservationLimit
	}
	header, err = observations.CanonicalHeader(header)
	if err != nil {
		return result, err
	}
	headerHash, err := observations.Hash(header)
	if err != nil {
		return result, err
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return result, observationError(err)
	}
	normalized := make([]domain.ObservationEventInput, 0, len(events))
	for _, input := range events {
		e, err := observations.CanonicalEvent(input)
		if err != nil {
			return result, err
		}
		if err := observations.ValidateTime(e, now); err != nil {
			return result, err
		}
		normalized = append(normalized, e)
	}
	r, storedHash, err := scanObservation(tx.QueryRow(ctx, `SELECT `+observationColumns+` FROM deployment_observations WHERE organization_id=$1 AND source_system=$2 AND source_instance=$3 AND external_run_id=$4 AND external_attempt=$5 AND external_job=$6 AND service_id=$7 AND environment_id=$8`, p.OrganizationID, p.Source.System, p.Source.Instance, header.ExternalRunID, header.Attempt, header.Job, header.ServiceID, header.EnvironmentID))
	created := errors.Is(err, domain.ErrNotFound)
	if created {
		id, err := newID("obs")
		if err != nil {
			return result, observationError(err)
		}
		correlation, err := correlateObservationRelease(ctx, tx, p.OrganizationID, header)
		if err != nil {
			return result, err
		}
		if err := correlateObservationBinding(ctx, tx, p.OrganizationID, header, &correlation); err != nil {
			return result, err
		}
		r = domain.ObservationRun{ID: domain.ObservationID(id), OrganizationID: p.OrganizationID, ReporterID: p.MachineIdentityID, Reported: header, Correlation: correlation, FirstReceivedAt: now, Provenance: "externally_observed", AuthorizationAssessment: "not_evaluated"}
		var bindingID *domain.DestinationBindingID
		var revision *int64
		if correlation.Binding != nil {
			bindingID = &correlation.Binding.ID
			revision = &correlation.Binding.Revision
		}
		if _, err := tx.Exec(ctx, `INSERT INTO deployment_observations(id,organization_id,source_system,source_instance,external_run_id,external_attempt,external_job,service_id,environment_id,reporter_identity_id,first_received_at,reported_header,header_hash,release_id,release_match,artifact_ids,source_mismatch,binding_id,binding_revision,binding_match,binding_disabled)
  VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`, r.ID, r.OrganizationID, p.Source.System, p.Source.Instance, header.ExternalRunID, header.Attempt, header.Job, header.ServiceID, header.EnvironmentID, p.MachineIdentityID, now, header, headerHash[:], correlation.ReleaseID, correlation.ReleaseMatch, correlation.ArtifactIDs, correlation.SourceMismatch, bindingID, revision, correlation.BindingMatch, correlation.BindingDisabled); err != nil {
			return result, observationError(err)
		}
	} else if err != nil {
		return result, err
	} else {
		if r.ReporterID != p.MachineIdentityID {
			return result, domain.ErrAccessDenied
		}
		if !bytes.Equal(storedHash, headerHash[:]) {
			return result, domain.ErrObservationIdentityConflict
		}
	}
	stored, err := loadObservationEvents(ctx, tx, r)
	if err != nil {
		return result, err
	}
	projectObservation(&r, stored, now, 0)
	before := r.Derived.State
	byID := map[string]storedObservationEvent{}
	bySequence := map[int32]bool{}
	for _, s := range stored {
		byID[s.event.EventID] = s
		bySequence[s.event.Sequence] = true
	}
	accepted, replayed := []string{}, []string{}
	for _, input := range normalized {
		hash, err := observations.Hash(input)
		if err != nil {
			return result, err
		}
		if existing, ok := byID[input.EventID]; ok {
			if !bytes.Equal(existing.hash, hash[:]) {
				return result, domain.ErrObservationEventConflict
			}
			replayed = append(replayed, input.EventID)
			continue
		}
		if bySequence[input.Sequence] {
			return result, domain.ErrObservationSequenceConflict
		}
		if len(stored) >= domain.MaxObservationEvents {
			return result, domain.ErrObservationLimit
		}
		changed := false
		if input.Kind == domain.ObservationFinished {
			changed, err = observationBindingChanged(ctx, tx, r)
			if err != nil {
				return result, err
			}
		}
		e := domain.ObservationEvent{ObservationEventInput: input, ReceivedAt: now, IngestSequence: int64(len(stored) + 1), ReporterID: p.MachineIdentityID, CredentialID: p.CredentialID, BindingChanged: changed}
		if _, err := tx.Exec(ctx, `INSERT INTO deployment_observation_events(organization_id,run_id,event_id,sequence,kind,occurred_at,received_at,ingest_sequence,payload,payload_hash,reporter_identity_id,credential_id,binding_changed) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, r.OrganizationID, r.ID, e.EventID, e.Sequence, e.Kind, e.OccurredAt, e.ReceivedAt, e.IngestSequence, input, hash[:], e.ReporterID, e.CredentialID, e.BindingChanged); err != nil {
			return result, observationError(err)
		}
		item := storedObservationEvent{event: e, hash: hash[:]}
		stored = append(stored, item)
		byID[e.EventID] = item
		bySequence[e.Sequence] = true
		accepted = append(accepted, e.EventID)
	}
	projectObservation(&r, stored, now, 0)
	audit := func(action string) error {
		return insertMachineAudit(ctx, tx, p, action, "deployment_observation", string(r.ID), "succeeded", now)
	}
	if created {
		if err := audit("deployment_observation.run.created"); err != nil {
			return result, observationError(err)
		}
	}
	if before == domain.ObservationInProgress && r.Derived.State != domain.ObservationInProgress {
		if err := audit("deployment_observation.run.finished"); err != nil {
			return result, observationError(err)
		}
	}
	if before != domain.ObservationDisputed && r.Derived.State == domain.ObservationDisputed {
		if err := audit("deployment_observation.disputed"); err != nil {
			return result, observationError(err)
		}
	}
	if len(accepted) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE machine_identities SET last_reported_at=GREATEST(last_reported_at,$3) WHERE organization_id=$1 AND id=$2`, p.OrganizationID, p.MachineIdentityID, now); err != nil {
			return result, observationError(err)
		}
	}
	// Expiry is checked again before accepting writes, including a pure replay.
	if err := checkMachinePrincipalAuthorization(ctx, tx, p, scope); err != nil {
		return result, domain.ErrAccessDenied
	}
	if err := tx.Commit(ctx); err != nil {
		return result, observationError(err)
	}
	return domain.ObservationIngestResult{Run: r, AcceptedEventIDs: accepted, ReplayedEventIDs: replayed}, nil
}

// GetDeploymentObservation is an internal organization-admin diagnostic. A
// future service-view read API needs its own authorization and pagination.
func (store *Store) GetDeploymentObservation(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.ObservationID, staleAfter time.Duration) (domain.ObservationRun, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return domain.ObservationRun{}, observationError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	r, _, err := scanObservation(tx.QueryRow(ctx, `SELECT `+observationColumns+` FROM deployment_observations WHERE organization_id=$1 AND id=$2`, org, id))
	if err != nil {
		return domain.ObservationRun{}, err
	}
	stored, err := loadObservationEvents(ctx, tx, r)
	if err != nil {
		return domain.ObservationRun{}, err
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return domain.ObservationRun{}, observationError(err)
	}
	projectObservation(&r, stored, now, staleAfter)
	if err := tx.Commit(ctx); err != nil {
		return domain.ObservationRun{}, observationError(err)
	}
	return r, nil
}

// ListDeploymentObservations returns a bounded newest-first diagnostic for a
// single organization-owned service/environment pair. Public cursor paging
// and service-view authorization are deferred to the read API increment.
func (store *Store) ListDeploymentObservations(ctx context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, environment domain.EnvironmentID, limit int, staleAfter time.Duration) ([]domain.ObservationRun, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return nil, observationError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if limit < 1 || limit > 100 {
		return nil, domain.ErrObservationLimit
	}
	var pair string
	if err := tx.QueryRow(ctx, `SELECT id FROM service_environments WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3`, org, service, environment).Scan(&pair); err != nil {
		return nil, observationError(err)
	}
	rows, err := tx.Query(ctx, `SELECT `+observationColumns+` FROM deployment_observations WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 ORDER BY first_received_at DESC,id DESC LIMIT $4`, org, service, environment, limit)
	if err != nil {
		return nil, observationError(err)
	}
	defer rows.Close()
	result := make([]domain.ObservationRun, 0)
	for rows.Next() {
		r, _, err := scanObservation(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	if err := rows.Err(); err != nil {
		return nil, observationError(err)
	}
	rows.Close()
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return nil, observationError(err)
	}
	for i := range result {
		stored, err := loadObservationEvents(ctx, tx, result[i])
		if err != nil {
			return nil, err
		}
		projectObservation(&result[i], stored, now, staleAfter)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, observationError(err)
	}
	return result, nil
}
