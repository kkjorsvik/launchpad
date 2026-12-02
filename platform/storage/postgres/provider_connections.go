package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/providers"
)

const connectionColumns = `id, organization_id, name, provider_type, enabled, configuration, credential_references, created_by, updated_by, created_at, updated_at, revision`

// Do not propagate database messages: constraints and triggers can include
// submitted values. The API, logs, and callers receive only classified errors.
func connectionError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	for _, safe := range []error{domain.ErrNotFound, domain.ErrAccessDenied, domain.ErrInvalidProviderConnection, domain.ErrUnsupportedProviderType} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	if errors.Is(translateConstraintError(err), domain.ErrConflict) {
		return domain.ErrConflict
	}
	return errors.New("provider connection operation failed")
}

func scanConnection(row pgx.Row) (domain.ProviderConnection, error) {
	var c domain.ProviderConnection
	err := row.Scan(&c.ID, &c.OrganizationID, &c.Name, &c.ProviderType, &c.Enabled, &c.Configuration, &c.CredentialReferences, &c.CreatedBy, &c.UpdatedBy, &c.CreatedAt, &c.UpdatedAt, &c.Revision)
	if err == nil {
		err = providers.Validate(c.ProviderConnectionSettings)
	}
	if err != nil {
		return domain.ProviderConnection{}, connectionError(err)
	}
	return c, nil
}

func (store *Store) connectionTransaction(ctx context.Context, actor domain.UserID, org domain.OrganizationID, write bool) (pgx.Tx, error) {
	options := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	if write {
		options = pgx.TxOptions{IsoLevel: pgx.Serializable}
	}
	tx, err := store.pool.BeginTx(ctx, options)
	if err != nil {
		return nil, connectionError(err)
	}
	if err = requireOrganizationAdmin(ctx, tx, actor, org, write); err == nil {
		// Match the domain evaluator's active-organization requirement as well.
		var status string
		err = tx.QueryRow(ctx, `SELECT status FROM organizations WHERE id=$1`, org).Scan(&status)
		if err == nil && status != string(domain.OrganizationActive) {
			err = domain.ErrAccessDenied
		}
	}
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, connectionError(err)
	}
	return tx, nil
}

func (store *Store) CreateProviderConnection(ctx context.Context, actor domain.UserID, org domain.OrganizationID, settings domain.ProviderConnectionSettings) (domain.ProviderConnection, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return domain.ProviderConnection{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := providers.Validate(settings); err != nil {
		return domain.ProviderConnection{}, err
	}
	id, err := newID("pc")
	if err != nil {
		return domain.ProviderConnection{}, connectionError(err)
	}
	now := time.Now().UTC()
	c, err := scanConnection(tx.QueryRow(ctx, `INSERT INTO provider_connections (`+connectionColumns+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$8,$9,$9,1) RETURNING `+connectionColumns,
		id, org, settings.Name, settings.ProviderType, settings.Enabled, settings.Configuration, settings.CredentialReferences, actor, now))
	if err != nil {
		return domain.ProviderConnection{}, err
	}
	if err = insertAudit(ctx, tx, org, actor, "provider_connection.create", "provider_connection", id, now); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return domain.ProviderConnection{}, connectionError(err)
	}
	return c, nil
}

func (store *Store) ListProviderConnections(ctx context.Context, actor domain.UserID, org domain.OrganizationID) ([]domain.ProviderConnection, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT `+connectionColumns+` FROM provider_connections WHERE organization_id=$1 ORDER BY created_at, id`, org)
	if err != nil {
		return nil, connectionError(err)
	}
	defer rows.Close()
	result := make([]domain.ProviderConnection, 0)
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	if err := rows.Err(); err != nil {
		return nil, connectionError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, connectionError(err)
	}
	return result, nil
}

func (store *Store) GetProviderConnection(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.ProviderConnectionID) (domain.ProviderConnection, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return domain.ProviderConnection{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	c, err := scanConnection(tx.QueryRow(ctx, `SELECT `+connectionColumns+` FROM provider_connections WHERE organization_id=$1 AND id=$2`, org, id))
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return domain.ProviderConnection{}, connectionError(err)
	}
	return c, nil
}

func (store *Store) UpdateProviderConnection(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.ProviderConnectionID, settings domain.ProviderConnectionSettings) (domain.ProviderConnection, error) {
	return store.changeProviderConnection(ctx, actor, org, id, &settings)
}

func (store *Store) DisableProviderConnection(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.ProviderConnectionID) (domain.ProviderConnection, error) {
	return store.changeProviderConnection(ctx, actor, org, id, nil)
}

func (store *Store) changeProviderConnection(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.ProviderConnectionID, replacement *domain.ProviderConnectionSettings) (domain.ProviderConnection, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return domain.ProviderConnection{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	current, err := scanConnection(tx.QueryRow(ctx, `SELECT `+connectionColumns+` FROM provider_connections WHERE organization_id=$1 AND id=$2 FOR UPDATE`, org, id))
	if err != nil {
		return domain.ProviderConnection{}, err
	}
	settings := current.ProviderConnectionSettings
	action := "provider_connection.disable"
	if replacement != nil {
		settings = *replacement
		if err := providers.Validate(settings); err != nil {
			return domain.ProviderConnection{}, err
		}
		if settings.ProviderType != current.ProviderType {
			return domain.ProviderConnection{}, domain.ErrInvalidProviderConnection
		}
		action = "provider_connection.update"
	} else {
		settings.Enabled = false
	}
	now := time.Now().UTC()
	c, err := scanConnection(tx.QueryRow(ctx, `UPDATE provider_connections SET name=$3, enabled=$4, configuration=$5, credential_references=$6, updated_by=$7, updated_at=$8, revision=revision+1 WHERE organization_id=$1 AND id=$2 RETURNING `+connectionColumns,
		org, id, settings.Name, settings.Enabled, settings.Configuration, settings.CredentialReferences, actor, now))
	if err != nil {
		return domain.ProviderConnection{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE service_repositories SET verified_at=NULL WHERE organization_id=$1 AND provider_connection_id=$2`, org, id); err != nil {
		return domain.ProviderConnection{}, connectionError(err)
	}
	if err = insertAudit(ctx, tx, org, actor, action, "provider_connection", string(id), now); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return domain.ProviderConnection{}, connectionError(err)
	}
	return c, nil
}
