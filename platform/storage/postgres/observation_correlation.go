package postgres

import (
	"context"
	"errors"
	"reflect"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/destinations"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/observations"
)

func correlateObservationRelease(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, h domain.ObservationHeader) (domain.ObservationCorrelation, error) {
	var releases []domain.Release
	var rows pgx.Rows
	var err error
	if h.Release.ID != "" {
		rows, err = tx.Query(ctx, `SELECT id,source_commit FROM releases WHERE organization_id=$1 AND service_id=$2 AND id=$3`, org, h.ServiceID, h.Release.ID)
	} else {
		digests := make([]string, 0, len(h.Release.Artifacts))
		for _, a := range h.Release.Artifacts {
			digests = append(digests, a.Digest)
		}
		rows, err = tx.Query(ctx, `SELECT r.id,r.source_commit FROM releases r WHERE r.organization_id=$1 AND r.service_id=$2 AND EXISTS (
  SELECT 1 FROM release_artifacts a WHERE a.organization_id=r.organization_id AND a.service_id=r.service_id AND a.release_id=r.id AND a.digest=ANY($3::text[])) ORDER BY r.id`, org, h.ServiceID, digests)
	}
	if err != nil {
		return domain.ObservationCorrelation{}, observationError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var r domain.Release
		if err := rows.Scan(&r.ID, &r.SourceCommit); err != nil {
			return domain.ObservationCorrelation{}, observationError(err)
		}
		releases = append(releases, r)
	}
	if err := rows.Err(); err != nil {
		return domain.ObservationCorrelation{}, observationError(err)
	}
	rows.Close()
	for i := range releases {
		r := &releases[i]
		r.Artifacts, err = loadReleaseArtifacts(ctx, tx, org, h.ServiceID, r.ID)
		if err != nil {
			return domain.ObservationCorrelation{}, observationError(err)
		}
		r.Sources, err = loadReleaseSources(ctx, tx, org, h.ServiceID, r.ID)
		if err != nil {
			return domain.ObservationCorrelation{}, observationError(err)
		}
	}
	return observations.Correlate(h.Release, releases)
}

func correlateObservationBinding(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, h domain.ObservationHeader, c *domain.ObservationCorrelation) error {
	var ref domain.ObservationBindingReference
	var settings domain.DestinationBindingSettings
	query := `SELECT b.id,r.revision,r.destination_type,r.locator,r.enabled FROM destination_bindings b JOIN destination_binding_revisions r
 ON r.organization_id=b.organization_id AND r.binding_id=b.id
 WHERE b.organization_id=$1 AND b.service_id=$2 AND b.environment_id=$3 AND `
	var row pgx.Row
	if h.Binding != nil {
		row = tx.QueryRow(ctx, query+`b.id=$4 AND r.revision=$5`, org, h.ServiceID, h.EnvironmentID, h.Binding.ID, h.Binding.Revision)
	} else {
		row = tx.QueryRow(ctx, query+`r.revision=b.current_revision`, org, h.ServiceID, h.EnvironmentID)
	}
	err := row.Scan(&ref.ID, &ref.Revision, &settings.DestinationType, &settings.Locator, &settings.Enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		if h.Binding != nil {
			return domain.ErrInvalidObservation
		}
		c.BindingMatch = domain.ObservationNoBinding
		return nil
	}
	if err != nil {
		return observationError(err)
	}
	if destinations.Validate(settings) != nil {
		return domain.ErrInvalidObservation
	}
	c.Binding = &ref
	c.BindingDisabled = !settings.Enabled
	c.BindingMatch = domain.ObservationMismatch
	if h.Destination.Type == settings.DestinationType && reflect.DeepEqual(h.Destination.Locator, settings.Locator) {
		c.BindingMatch = domain.ObservationMatched
	}
	return nil
}

func observationBindingChanged(ctx context.Context, tx pgx.Tx, r domain.ObservationRun) (bool, error) {
	var id domain.DestinationBindingID
	var revision int64
	err := tx.QueryRow(ctx, `SELECT id,current_revision FROM destination_bindings WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3`, r.OrganizationID, r.Reported.ServiceID, r.Reported.EnvironmentID).Scan(&id, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return r.Correlation.Binding != nil, nil
	}
	if err != nil {
		return false, observationError(err)
	}
	return r.Correlation.Binding == nil || r.Correlation.Binding.ID != id || r.Correlation.Binding.Revision != revision, nil
}
