package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/providers"
)

// LoadProviderConnection is internal to runtime routing. It never resolves or
// returns secret values. The API authorizes service access before invoking it.
func (store *Store) LoadProviderConnection(ctx context.Context, org domain.OrganizationID, id domain.ProviderConnectionID) (domain.ProviderConnection, error) {
	return scanConnection(store.pool.QueryRow(ctx, `SELECT `+connectionColumns+` FROM provider_connections WHERE organization_id=$1 AND id=$2 AND EXISTS(SELECT 1 FROM organizations WHERE id=$1 AND status='active')`, org, id))
}

// SetServiceRepositoryConnection is admin-only, unlike ordinary repository link
// management. Empty ID is an explicit return to the legacy operator verifier.
func (store *Store) SetServiceRepositoryConnection(ctx context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, link domain.ServiceRepositoryID, id domain.ProviderConnectionID) error {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var value any
	if id != "" {
		c, err := scanConnection(tx.QueryRow(ctx, `SELECT `+connectionColumns+` FROM provider_connections WHERE organization_id=$1 AND id=$2 FOR SHARE`, org, id))
		if err != nil {
			return err
		}
		if !c.Enabled {
			return domain.ErrConflict
		}
		capable := false
		for _, cap := range providers.Capabilities(c.ProviderType) {
			capable = capable || cap == domain.ProviderCapabilitySourceVerification
		}
		if !capable {
			return domain.ErrInvalidProviderConnection
		}
		value = id
	}
	result, err := tx.Exec(ctx, `UPDATE service_repositories SET provider_connection_id=$4, routing_revision=routing_revision+1, verified_at=NULL WHERE organization_id=$1 AND service_id=$2 AND id=$3`, org, service, link, value)
	if err != nil {
		return connectionError(err)
	}
	if result.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	if err := insertAudit(ctx, tx, org, actor, "service.repository.connection.update", "service_repository", string(link), time.Now().UTC()); err != nil {
		return connectionError(err)
	}
	return connectionError(tx.Commit(ctx))
}

// Runs under the mutation's organization lock, shared with connection changes
// and route assignment. No network or credential work happens in this transaction.
func checkSourceVerification(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, service domain.ServiceID, link domain.ServiceRepositoryID, expected *domain.SourceVerificationState) error {
	var current domain.SourceVerificationState
	if err := tx.QueryRow(ctx, `SELECT COALESCE(provider_connection_id,''),routing_revision FROM service_repositories WHERE organization_id=$1 AND service_id=$2 AND id=$3 FOR UPDATE`, org, service, link).Scan(&current.ConnectionID, &current.RoutingRevision); err != nil {
		return connectionError(err)
	}
	enabled := true
	if current.ConnectionID != "" {
		if err := tx.QueryRow(ctx, `SELECT revision,enabled FROM provider_connections WHERE organization_id=$1 AND id=$2 FOR SHARE`, org, current.ConnectionID).Scan(&current.ConnectionRevision, &enabled); err != nil {
			return connectionError(err)
		}
	}
	return domain.CheckSourceVerification(expected, current, enabled)
}
