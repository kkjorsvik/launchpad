package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func (store *Store) ListDeploymentRequests(ctx context.Context, organizationID domain.OrganizationID, serviceID domain.ServiceID) ([]domain.DeploymentRequest, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin deployment request listing: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var found string
	if err := tx.QueryRow(ctx, `SELECT id FROM services WHERE id=$1 AND organization_id=$2`, serviceID, organizationID).Scan(&found); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("check deployment request service scope: %w", err)
	}
	rows, err := tx.Query(ctx, `SELECT id, service_id, environment_id, release_id, requested_by, idempotency_key, created_at
		FROM deployment_requests WHERE organization_id=$1 AND service_id=$2 ORDER BY created_at DESC, id`, organizationID, serviceID)
	if err != nil {
		return nil, fmt.Errorf("list deployment requests: %w", err)
	}
	defer rows.Close()
	requests := make([]domain.DeploymentRequest, 0)
	for rows.Next() {
		var request domain.DeploymentRequest
		if err := rows.Scan(&request.ID, &request.ServiceID, &request.EnvironmentID, &request.ReleaseID,
			&request.RequestedBy, &request.IdempotencyKey, &request.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan deployment request: %w", err)
		}
		requests = append(requests, request)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read deployment requests: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish deployment request listing: %w", err)
	}
	return requests, nil
}

func (store *Store) CreateDeploymentRequest(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID,
	serviceID domain.ServiceID, environmentID domain.EnvironmentID, releaseID domain.ReleaseID, idempotencyKey string) (domain.DeploymentRequest, bool, error) {
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if len(idempotencyKey) == 0 || len(idempotencyKey) > 128 {
		return domain.DeploymentRequest{}, false, errors.New("deployment request idempotency key must contain 1 to 128 characters")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.DeploymentRequest{}, false, fmt.Errorf("begin deployment request creation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireDeploymentRequester(ctx, tx, actorID, organizationID, serviceID, environmentID, releaseID); err != nil {
		return domain.DeploymentRequest{}, false, err
	}
	var existing domain.DeploymentRequest
	err = tx.QueryRow(ctx, `SELECT id, service_id, environment_id, release_id, requested_by, idempotency_key, created_at
		FROM deployment_requests WHERE organization_id=$1 AND requested_by=$2 AND idempotency_key=$3 FOR UPDATE`,
		organizationID, actorID, idempotencyKey).Scan(&existing.ID, &existing.ServiceID, &existing.EnvironmentID,
		&existing.ReleaseID, &existing.RequestedBy, &existing.IdempotencyKey, &existing.CreatedAt)
	if err == nil {
		if existing.ServiceID != serviceID || existing.EnvironmentID != environmentID || existing.ReleaseID != releaseID {
			return domain.DeploymentRequest{}, false, domain.ErrConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return domain.DeploymentRequest{}, false, fmt.Errorf("finish idempotent deployment request lookup: %w", err)
		}
		return existing, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.DeploymentRequest{}, false, fmt.Errorf("check deployment request idempotency: %w", err)
	}
	id, err := newID("req")
	if err != nil {
		return domain.DeploymentRequest{}, false, err
	}
	now := time.Now().UTC()
	request := domain.DeploymentRequest{ID: domain.DeploymentRequestID(id), ServiceID: serviceID,
		EnvironmentID: environmentID, ReleaseID: releaseID, RequestedBy: actorID,
		IdempotencyKey: idempotencyKey, CreatedAt: now}
	if _, err := tx.Exec(ctx, `INSERT INTO deployment_requests(id, organization_id, service_id, environment_id, release_id,
		requested_by, idempotency_key, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, request.ID, organizationID,
		serviceID, environmentID, releaseID, actorID, idempotencyKey, now); err != nil {
		return domain.DeploymentRequest{}, false, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "deployment.request.create", "deployment_request", string(request.ID), now); err != nil {
		return domain.DeploymentRequest{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.DeploymentRequest{}, false, translateConstraintError(err)
	}
	return request, true, nil
}

func requireDeploymentRequester(ctx context.Context, tx pgx.Tx, actorID domain.UserID, organizationID domain.OrganizationID,
	serviceID domain.ServiceID, environmentID domain.EnvironmentID, releaseID domain.ReleaseID) error {
	var lockedOrganization string
	if err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE id=$1 FOR UPDATE`, organizationID).Scan(&lockedOrganization); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("lock deployment request organization: %w", err)
	}
	var actorStatus, membershipStatus string
	if err := tx.QueryRow(ctx, `SELECT u.status, m.status FROM users u JOIN organization_memberships m ON m.user_id=u.id
		WHERE u.id=$1 AND m.organization_id=$2 FOR UPDATE OF m`, actorID, organizationID).Scan(&actorStatus, &membershipStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrAccessDenied
		}
		return fmt.Errorf("load deployment requester membership: %w", err)
	}
	if actorStatus != string(domain.UserActive) || membershipStatus != string(domain.MembershipActive) {
		return domain.ErrAccessDenied
	}
	var serviceFound string
	if err := tx.QueryRow(ctx, `SELECT id FROM services WHERE id=$1 AND organization_id=$2`, serviceID, organizationID).Scan(&serviceFound); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("check deployment requester service: %w", err)
	}
	var environmentFound string
	if err := tx.QueryRow(ctx, `SELECT id FROM environments WHERE id=$1 AND organization_id=$2`, environmentID, organizationID).Scan(&environmentFound); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("check deployment requester environment: %w", err)
	}
	var bindingExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM service_environments WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3)`,
		organizationID, serviceID, environmentID).Scan(&bindingExists); err != nil {
		return fmt.Errorf("check deployment target binding: %w", err)
	}
	if !bindingExists {
		return domain.ErrAccessDenied
	}
	var releaseFound string
	if err := tx.QueryRow(ctx, `SELECT id FROM releases WHERE id=$1 AND organization_id=$2 AND service_id=$3`, releaseID, organizationID, serviceID).Scan(&releaseFound); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("check deployment release service scope: %w", err)
	}
	var hasGrant bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM environment_grants g
		WHERE g.organization_id=$1 AND g.environment_id=$2 AND g.capability='deployment.request'
		AND g.revoked_at IS NULL AND (
			g.user_id=$3 OR (g.team_id IS NOT NULL AND EXISTS (
				SELECT 1 FROM team_memberships tm JOIN teams t ON t.id=tm.team_id
				WHERE tm.team_id=g.team_id AND tm.user_id=$3 AND tm.status='active'
				AND tm.role IN ('owner','developer') AND t.organization_id=$1
			))
		)
	)`, organizationID, environmentID, actorID).Scan(&hasGrant); err != nil {
		return fmt.Errorf("check deployment request grant: %w", err)
	}
	if !hasGrant {
		return domain.ErrAccessDenied
	}
	return nil
}
