package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/destinations"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// Service reads use the same authenticated snapshot and service.view rule as
// catalog reads, in the transaction that fetches the exact binding revisions.
func (store *Store) serviceDestinationTransaction(ctx context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID) (pgx.Tx, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, bindingError(err)
	}
	s, err := catalogSnapshot(ctx, tx, actor, org)
	if err == nil && domain.Authorize(s, domain.AuthorizationRequest{Capability: domain.CapabilityViewService, ServiceID: service}) != nil {
		err = domain.ErrNotFound
	}
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, bindingError(err)
	}
	return tx, nil
}

func (store *Store) ListVisibleServiceDestinations(ctx context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID) ([]domain.ServiceDestination, error) {
	tx, err := store.serviceDestinationTransaction(ctx, actor, org, service)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT `+bindingColumns+bindingJoin+`WHERE b.organization_id=$1 AND b.service_id=$2 ORDER BY b.environment_id,b.id`, org, service)
	if err != nil {
		return nil, bindingError(err)
	}
	defer rows.Close()
	out := make([]domain.ServiceDestination, 0)
	for rows.Next() {
		b, err := scanBinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, domain.ProjectServiceDestination(b))
	}
	if err := rows.Err(); err != nil {
		return nil, bindingError(err)
	}
	rows.Close()
	return out, bindingError(tx.Commit(ctx))
}

func (store *Store) GetVisibleServiceDestinationRevision(ctx context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, id domain.DestinationBindingID, revision int64) (domain.ServiceDestination, error) {
	tx, err := store.serviceDestinationTransaction(ctx, actor, org, service)
	if err != nil {
		return domain.ServiceDestination{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Reuse the validated row shape, but explicitly join the requested
	// revision rather than the binding's current pointer.
	b, err := scanBinding(tx.QueryRow(ctx, `SELECT `+bindingColumns+` FROM destination_bindings b
	 JOIN destination_binding_revisions r ON r.organization_id=b.organization_id AND r.binding_id=b.id AND r.revision=$4
	 WHERE b.organization_id=$1 AND b.service_id=$2 AND b.id=$3`, org, service, id, revision))
	if err != nil {
		return domain.ServiceDestination{}, err
	}
	return domain.ProjectServiceDestination(b), bindingError(tx.Commit(ctx))
}

// ListDestinationBindingPage uses the existing admin rule and exact legacy
// ordering. The immutable organization/service/environment pair is the
// ordering key and already has a unique index.
func (store *Store) ListDestinationBindingPage(ctx context.Context, actor domain.UserID, org domain.OrganizationID, q domain.DestinationBindingListQuery) (domain.DestinationBindingPage, error) {
	if err := q.Validate(); err != nil {
		return domain.DestinationBindingPage{}, err
	}
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return domain.DestinationBindingPage{}, bindingError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	query := `SELECT ` + bindingColumns + bindingJoin + `WHERE b.organization_id=$1 AND ($2='' OR b.service_id=$2)
	 AND ($3='' OR b.environment_id=$3) AND ($4::boolean IS NULL OR r.enabled=$4)`
	args := []any{org, q.ServiceID, q.EnvironmentID, q.Enabled, q.Limit + 1}
	if q.After != "" {
		var service domain.ServiceID
		var env domain.EnvironmentID
		err := tx.QueryRow(ctx, `SELECT service_id,environment_id FROM destination_bindings WHERE organization_id=$1 AND id=$2`, org, q.After).Scan(&service, &env)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && ((q.ServiceID != "" && q.ServiceID != service) || (q.EnvironmentID != "" && q.EnvironmentID != env)) {
			return domain.DestinationBindingPage{}, domain.ErrInvalidDestinationPagination
		}
		if err != nil {
			return domain.DestinationBindingPage{}, bindingError(err)
		}
		query += ` AND (b.service_id,b.environment_id)>($6,$7)`
		args = append(args, service, env)
	}
	rows, err := tx.Query(ctx, query+` ORDER BY b.service_id,b.environment_id,b.id LIMIT $5`, args...)
	if err != nil {
		return domain.DestinationBindingPage{}, bindingError(err)
	}
	defer rows.Close()
	out := domain.DestinationBindingPage{Items: make([]domain.DestinationBinding, 0, q.Limit)}
	for rows.Next() {
		item, err := scanBinding(rows)
		if err != nil {
			return domain.DestinationBindingPage{}, err
		}
		out.Items = append(out.Items, item)
	}
	if err := rows.Err(); err != nil {
		return domain.DestinationBindingPage{}, bindingError(err)
	}
	rows.Close()
	if len(out.Items) > q.Limit {
		out.Items = out.Items[:q.Limit]
		id := out.Items[len(out.Items)-1].ID
		out.NextAfter = &id
	}
	return out, bindingError(tx.Commit(ctx))
}

// ListDestinationBindingRevisionPage fetches a bounded contiguous range in
// one admin-authorized transaction, avoiding a transaction per revision.
func (store *Store) ListDestinationBindingRevisionPage(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID, after int64, limit int) (domain.DestinationRevisionPage, error) {
	if after < 0 || limit < 1 || limit > domain.MaxDestinationRevisionPageLimit {
		return domain.DestinationRevisionPage{}, domain.ErrInvalidDestinationPagination
	}
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return domain.DestinationRevisionPage{}, bindingError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var last int64
	if err := tx.QueryRow(ctx, `SELECT current_revision FROM destination_bindings WHERE organization_id=$1 AND id=$2`, org, id).Scan(&last); err != nil {
		return domain.DestinationRevisionPage{}, bindingError(err)
	}
	out := domain.DestinationRevisionPage{Revisions: make([]domain.DestinationBindingRevision, 0, limit)}
	if after >= last {
		return out, bindingError(tx.Commit(ctx))
	}
	rows, err := tx.Query(ctx, `SELECT `+revisionColumns+` FROM destination_binding_revisions
	 WHERE organization_id=$1 AND binding_id=$2 AND revision>$3 AND revision<=$4 ORDER BY revision LIMIT $5`, org, id, after, last, limit)
	if err != nil {
		return domain.DestinationRevisionPage{}, bindingError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var r domain.DestinationBindingRevision
		if err := rows.Scan(&r.BindingID, &r.OrganizationID, &r.Revision, &r.DestinationType, &r.Locator, &r.ExecutionConnectionID, &r.Enabled, &r.CreatedBy, &r.CreatedAt); err != nil {
			return domain.DestinationRevisionPage{}, bindingError(err)
		}
		if err := destinations.Validate(r.DestinationBindingSettings); err != nil {
			return domain.DestinationRevisionPage{}, bindingError(err)
		}
		if r.Revision != after+int64(len(out.Revisions))+1 {
			return domain.DestinationRevisionPage{}, errors.New("destination revision gap")
		}
		out.Revisions = append(out.Revisions, r)
	}
	if err := rows.Err(); err != nil {
		return domain.DestinationRevisionPage{}, bindingError(err)
	}
	rows.Close()
	want := min(last-after, int64(limit))
	if int64(len(out.Revisions)) != want {
		return domain.DestinationRevisionPage{}, errors.New("destination revision gap")
	}
	if end := out.Revisions[len(out.Revisions)-1].Revision; end < last {
		out.NextAfterRevision = &end
	}
	return out, bindingError(tx.Commit(ctx))
}
