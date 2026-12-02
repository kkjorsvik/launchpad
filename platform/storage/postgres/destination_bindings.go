package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/destinations"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/providers"
)

const bindingColumns = `b.id,b.organization_id,b.service_id,b.environment_id,b.created_by,b.created_at,r.revision,r.destination_type,r.locator,r.execution_connection_id,r.enabled,r.created_by,r.created_at`
const bindingJoin = ` FROM destination_bindings b JOIN destination_binding_revisions r ON r.organization_id=b.organization_id AND r.binding_id=b.id AND r.revision=b.current_revision `
const revisionColumns = `binding_id,organization_id,revision,destination_type,locator,execution_connection_id,enabled,created_by,created_at`

func bindingError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	for _, safe := range []error{domain.ErrNotFound, domain.ErrAccessDenied, domain.ErrInvalidDestinationBinding, domain.ErrUnsupportedExecutionConnection} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	if errors.Is(translateConstraintError(err), domain.ErrConflict) {
		return domain.ErrConflict
	}
	return errors.New("destination binding operation failed")
}

func scanBinding(row pgx.Row) (domain.DestinationBinding, error) {
	var b domain.DestinationBinding
	r := &b.Current
	err := row.Scan(&b.ID, &b.OrganizationID, &b.ServiceID, &b.EnvironmentID, &b.CreatedBy, &b.CreatedAt, &r.Revision, &r.DestinationType, &r.Locator, &r.ExecutionConnectionID, &r.Enabled, &r.CreatedBy, &r.CreatedAt)
	r.BindingID = b.ID
	r.OrganizationID = b.OrganizationID
	if err == nil {
		err = destinations.Validate(r.DestinationBindingSettings)
	}
	if err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	return b, nil
}

func validateBindingSettings(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, s domain.DestinationBindingSettings) error {
	if err := destinations.Validate(s); err != nil {
		return err
	}
	if s.ExecutionConnectionID == nil {
		return nil
	}
	c, err := scanConnection(tx.QueryRow(ctx, `SELECT `+connectionColumns+` FROM provider_connections WHERE organization_id=$1 AND id=$2 FOR SHARE`, org, *s.ExecutionConnectionID))
	if err != nil {
		return bindingError(err)
	}
	if !c.Enabled {
		return domain.ErrConflict
	}
	// No registered provider supports this capability today. Do not advertise one
	// merely because a connection is configured for source verification.
	for _, capability := range providers.Capabilities(c.ProviderType) {
		if capability == domain.ProviderCapability("deployment-execution") {
			return nil
		}
	}
	return domain.ErrUnsupportedExecutionConnection
}

func insertBindingRevision(ctx context.Context, tx pgx.Tx, r domain.DestinationBindingRevision) error {
	_, err := tx.Exec(ctx, `INSERT INTO destination_binding_revisions (`+revisionColumns+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, r.BindingID, r.OrganizationID, r.Revision, r.DestinationType, r.Locator, r.ExecutionConnectionID, r.Enabled, r.CreatedBy, r.CreatedAt)
	return bindingError(err)
}

func (store *Store) CreateDestinationBinding(ctx context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, environment domain.EnvironmentID, s domain.DestinationBindingSettings) (domain.DestinationBinding, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var association string
	if err := tx.QueryRow(ctx, `SELECT id FROM service_environments WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 FOR SHARE`, org, service, environment).Scan(&association); err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	if err := validateBindingSettings(ctx, tx, org, s); err != nil {
		return domain.DestinationBinding{}, err
	}
	id, err := newID("binding")
	if err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	now := time.Now().UTC()
	b := domain.DestinationBinding{ID: domain.DestinationBindingID(id), OrganizationID: org, ServiceID: service, EnvironmentID: environment, CreatedBy: actor, CreatedAt: now}
	b.Current = domain.DestinationBindingRevision{BindingID: b.ID, OrganizationID: org, Revision: 1, DestinationBindingSettings: s, CreatedBy: actor, CreatedAt: now}
	if _, err := tx.Exec(ctx, `INSERT INTO destination_bindings(id,organization_id,service_id,environment_id,current_revision,created_by,created_at) VALUES ($1,$2,$3,$4,1,$5,$6)`, b.ID, org, service, environment, actor, now); err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	if err := insertBindingRevision(ctx, tx, b.Current); err != nil {
		return domain.DestinationBinding{}, err
	}
	if err := insertAudit(ctx, tx, org, actor, "destination_binding.create", "destination_binding", id, now); err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	result, err := scanBinding(tx.QueryRow(ctx, `SELECT `+bindingColumns+bindingJoin+`WHERE b.organization_id=$1 AND b.id=$2`, org, b.ID))
	if err != nil {
		return domain.DestinationBinding{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	return result, nil
}

func (store *Store) ListDestinationBindings(ctx context.Context, actor domain.UserID, org domain.OrganizationID) ([]domain.DestinationBinding, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return nil, bindingError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT `+bindingColumns+bindingJoin+`WHERE b.organization_id=$1 ORDER BY b.service_id,b.environment_id,b.id`, org)
	if err != nil {
		return nil, bindingError(err)
	}
	defer rows.Close()
	result := make([]domain.DestinationBinding, 0)
	for rows.Next() {
		b, err := scanBinding(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	if err := rows.Err(); err != nil {
		return nil, bindingError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, bindingError(err)
	}
	return result, nil
}

func (store *Store) GetDestinationBinding(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID) (domain.DestinationBinding, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	b, err := scanBinding(tx.QueryRow(ctx, `SELECT `+bindingColumns+bindingJoin+`WHERE b.organization_id=$1 AND b.id=$2`, org, id))
	if err != nil {
		return domain.DestinationBinding{}, err
	}
	return b, bindingError(tx.Commit(ctx))
}

func (store *Store) GetDestinationBindingRevision(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID, revision int64) (domain.DestinationBindingRevision, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return domain.DestinationBindingRevision{}, bindingError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var r domain.DestinationBindingRevision
	err = tx.QueryRow(ctx, `SELECT `+revisionColumns+` FROM destination_binding_revisions WHERE organization_id=$1 AND binding_id=$2 AND revision=$3`, org, id, revision).Scan(&r.BindingID, &r.OrganizationID, &r.Revision, &r.DestinationType, &r.Locator, &r.ExecutionConnectionID, &r.Enabled, &r.CreatedBy, &r.CreatedAt)
	if err == nil {
		err = destinations.Validate(r.DestinationBindingSettings)
	}
	if err != nil {
		return domain.DestinationBindingRevision{}, bindingError(err)
	}
	return r, bindingError(tx.Commit(ctx))
}

func (store *Store) ReviseDestinationBinding(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID, expected int64, s domain.DestinationBindingSettings) (domain.DestinationBinding, error) {
	return store.changeDestinationBinding(ctx, actor, org, id, expected, &s)
}

func (store *Store) DisableDestinationBinding(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID, expected int64) (domain.DestinationBinding, error) {
	return store.changeDestinationBinding(ctx, actor, org, id, expected, nil)
}

func (store *Store) changeDestinationBinding(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID, expected int64, replacement *domain.DestinationBindingSettings) (domain.DestinationBinding, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	b, err := scanBinding(tx.QueryRow(ctx, `SELECT `+bindingColumns+bindingJoin+`WHERE b.organization_id=$1 AND b.id=$2 FOR UPDATE OF b`, org, id))
	if err != nil {
		return domain.DestinationBinding{}, err
	}
	if expected != b.Current.Revision {
		return domain.DestinationBinding{}, domain.ErrConflict
	}
	s := b.Current.DestinationBindingSettings
	action := "destination_binding.disable"
	if replacement != nil {
		s = *replacement
		if err := validateBindingSettings(ctx, tx, org, s); err != nil {
			return domain.DestinationBinding{}, err
		}
		action = "destination_binding.revise"
	} else {
		s.Enabled = false
	}
	now := time.Now().UTC()
	r := domain.DestinationBindingRevision{BindingID: id, OrganizationID: org, Revision: expected + 1, DestinationBindingSettings: s, CreatedBy: actor, CreatedAt: now}
	if err := insertBindingRevision(ctx, tx, r); err != nil {
		return domain.DestinationBinding{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE destination_bindings SET current_revision=$3 WHERE organization_id=$1 AND id=$2`, org, id, r.Revision); err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	if err := insertAudit(ctx, tx, org, actor, action, "destination_binding", string(id), now); err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	result, err := scanBinding(tx.QueryRow(ctx, `SELECT `+bindingColumns+bindingJoin+`WHERE b.organization_id=$1 AND b.id=$2`, org, id))
	if err != nil {
		return domain.DestinationBinding{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.DestinationBinding{}, bindingError(err)
	}
	return result, nil
}
