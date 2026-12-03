package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func observationVisibility(ctx context.Context, tx pgx.Tx, actor domain.UserID, org domain.OrganizationID) (domain.AuthorizationContext, error) {
	snapshot, err := loadAuthorizationContextInTx(ctx, tx, actor, org)
	if err != nil || snapshot.User.ID != actor || snapshot.User.Status != domain.UserActive || snapshot.Organization.ID != org || snapshot.Organization.Status != domain.OrganizationActive || len(snapshot.OrganizationMemberships) != 1 {
		return domain.AuthorizationContext{}, domain.ErrAccessDenied
	}
	m := snapshot.OrganizationMemberships[0]
	if m.OrganizationID != org || m.UserID != actor || m.Status != domain.MembershipActive || (m.Role != domain.OrganizationAdmin && m.Role != domain.OrganizationMember) {
		return domain.AuthorizationContext{}, domain.ErrAccessDenied
	}
	return snapshot, nil
}

// GetVisibleDeploymentObservation applies the existing service.view evaluator
// within the same repeatable-read snapshot as the immutable run and events.
func (store *Store) GetVisibleDeploymentObservation(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.ObservationID) (domain.ObservationRun, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return domain.ObservationRun{}, observationError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	snapshot, err := observationVisibility(ctx, tx, actor, org)
	if err != nil {
		return domain.ObservationRun{}, err
	}
	run, _, err := scanObservation(tx.QueryRow(ctx, `SELECT `+observationColumns+` FROM deployment_observations WHERE organization_id=$1 AND id=$2`, org, id))
	if err != nil {
		return domain.ObservationRun{}, err
	}
	if domain.Authorize(snapshot, domain.AuthorizationRequest{Capability: domain.CapabilityViewService, ServiceID: run.Reported.ServiceID}) != nil {
		return domain.ObservationRun{}, domain.ErrNotFound
	}
	stored, err := loadObservationEvents(ctx, tx, run)
	if err != nil {
		return domain.ObservationRun{}, err
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return domain.ObservationRun{}, observationError(err)
	}
	projectObservation(&run, stored, now, 0)
	if err := tx.Commit(ctx); err != nil {
		return domain.ObservationRun{}, observationError(err)
	}
	return run, nil
}

// ListVisibleDeploymentObservations applies visibility before filtering and
// paging. The SQL terminal-state filter is the same set rule as Project;
// full detail/flags always come from the shared Go projection.
func (store *Store) ListVisibleDeploymentObservations(ctx context.Context, actor domain.UserID, org domain.OrganizationID, q domain.ObservationListQuery) (domain.ObservationPage, error) {
	if err := q.Validate(); err != nil {
		return domain.ObservationPage{}, err
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return domain.ObservationPage{}, observationError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	snapshot, err := observationVisibility(ctx, tx, actor, org)
	if err != nil {
		return domain.ObservationPage{}, err
	}
	visible := make([]string, 0, len(snapshot.Services))
	for _, service := range snapshot.Services {
		if (q.ServiceID == "" || q.ServiceID == service.ID) && domain.Authorize(snapshot, domain.AuthorizationRequest{Capability: domain.CapabilityViewService, ServiceID: service.ID}) == nil {
			visible = append(visible, string(service.ID))
		}
	}
	page := domain.ObservationPage{Items: make([]domain.ObservationRun, 0)}
	if len(visible) == 0 {
		if q.ServiceID != "" {
			return domain.ObservationPage{}, domain.ErrAccessDenied
		}
		if err := tx.Commit(ctx); err != nil {
			return domain.ObservationPage{}, observationError(err)
		}
		return page, nil
	}
	var afterTime *time.Time
	var afterID domain.ObservationID
	if q.After != nil {
		afterTime = &q.After.FirstReceivedAt
		afterID = q.After.ID
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return domain.ObservationPage{}, observationError(err)
	}
	rows, err := tx.Query(ctx, `SELECT `+observationColumns+` FROM deployment_observations o
 CROSS JOIN LATERAL (SELECT CASE count(DISTINCT payload->'Data'->>'Result')
 WHEN 0 THEN 'in_progress' WHEN 1 THEN min(payload->'Data'->>'Result') ELSE 'disputed' END AS run_state
 FROM deployment_observation_events e WHERE e.organization_id=o.organization_id AND e.run_id=o.id AND e.kind='finished') projection
 WHERE o.organization_id=$1 AND o.service_id=ANY($2::text[])
 AND ($3='' OR o.environment_id=$3) AND ($4='' OR o.reported_header->'Destination'->>'Type'=$4)
 AND ($5='' OR o.binding_id=$5) AND ($6='' OR projection.run_state=$6)
 AND ($7='' OR o.reported_header->>'Kind'=$7) AND ($8='' OR o.source_system=$8)
 AND ($9='' OR o.release_id=$9) AND ($10::timestamptz IS NULL OR o.first_received_at>=$10)
 AND ($11::timestamptz IS NULL OR (o.first_received_at,o.id)<($11,$12))
 AND ($13::boolean IS NULL OR (projection.run_state='in_progress' AND o.first_received_at<=$14)=$13)
 ORDER BY o.first_received_at DESC,o.id DESC LIMIT $15`,
		org, visible, q.EnvironmentID, q.DestinationType, q.BindingID, q.State, q.Kind, q.SourceSystem, q.ReleaseID, q.Since, afterTime, afterID, q.Stale, now.Add(-domain.DefaultObservationStaleAfter), q.Limit+1)
	if err != nil {
		return domain.ObservationPage{}, observationError(err)
	}
	defer rows.Close()
	for rows.Next() {
		run, _, err := scanObservation(rows)
		if err != nil {
			return domain.ObservationPage{}, err
		}
		page.Items = append(page.Items, run)
	}
	if err := rows.Err(); err != nil {
		return domain.ObservationPage{}, observationError(err)
	}
	rows.Close()
	if len(page.Items) > q.Limit {
		page.Items = page.Items[:q.Limit]
		last := page.Items[len(page.Items)-1]
		page.Next = &domain.ObservationCursor{ID: last.ID, FirstReceivedAt: last.FirstReceivedAt}
	}
	for i := range page.Items {
		stored, err := loadObservationEvents(ctx, tx, page.Items[i])
		if err != nil {
			return domain.ObservationPage{}, err
		}
		projectObservation(&page.Items[i], stored, now, 0)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ObservationPage{}, observationError(err)
	}
	return page, nil
}
