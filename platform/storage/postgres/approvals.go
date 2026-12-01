package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func (store *Store) CreateApproval(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID,
	requestID domain.DeploymentRequestID, decision domain.ApprovalDecision) (domain.Approval, error) {
	if decision != domain.ApprovalApproved && decision != domain.ApprovalRejected {
		return domain.Approval{}, errors.New("approval decision must be approved or rejected")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.Approval{}, fmt.Errorf("begin deployment approval: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var lockedOrganization string
	if err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE id=$1 FOR UPDATE`, organizationID).Scan(&lockedOrganization); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Approval{}, domain.ErrNotFound
		}
		return domain.Approval{}, fmt.Errorf("lock approval organization: %w", err)
	}
	var userStatus, membershipStatus string
	if err := tx.QueryRow(ctx, `SELECT u.status, m.status FROM users u JOIN organization_memberships m ON m.user_id=u.id
		WHERE u.id=$1 AND m.organization_id=$2 FOR UPDATE OF m`, actorID, organizationID).Scan(&userStatus, &membershipStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Approval{}, domain.ErrAccessDenied
		}
		return domain.Approval{}, fmt.Errorf("load deployment approver membership: %w", err)
	}
	if userStatus != string(domain.UserActive) || membershipStatus != string(domain.MembershipActive) {
		return domain.Approval{}, domain.ErrAccessDenied
	}
	var request domain.DeploymentRequest
	var approvalPolicy string
	err = tx.QueryRow(ctx, `SELECT dr.id, dr.service_id, dr.environment_id, dr.release_id, dr.requested_by, dr.idempotency_key, dr.created_at,
		e.approval_policy FROM deployment_requests dr JOIN environments e ON e.id=dr.environment_id
		WHERE dr.organization_id=$1 AND dr.id=$2 FOR UPDATE OF dr`, organizationID, requestID).
		Scan(&request.ID, &request.ServiceID, &request.EnvironmentID, &request.ReleaseID, &request.RequestedBy,
			&request.IdempotencyKey, &request.CreatedAt, &approvalPolicy)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Approval{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Approval{}, fmt.Errorf("load approval request: %w", err)
	}
	policy := domain.DeploymentApprovalPolicy(approvalPolicy)
	if policy != domain.ApprovalRequired && policy != domain.ApprovalRequiredByDifferentUser {
		return domain.Approval{}, domain.ErrConflict
	}
	if policy == domain.ApprovalRequiredByDifferentUser && request.RequestedBy == actorID {
		return domain.Approval{}, domain.ErrAccessDenied
	}
	var bindingExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM service_environments WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3)`,
		organizationID, request.ServiceID, request.EnvironmentID).Scan(&bindingExists); err != nil {
		return domain.Approval{}, fmt.Errorf("check approval service environment binding: %w", err)
	}
	if !bindingExists {
		return domain.Approval{}, domain.ErrAccessDenied
	}
	if err := requireDeploymentGrant(ctx, tx, actorID, organizationID, request.EnvironmentID, domain.CapabilityApproveDeployment); err != nil {
		return domain.Approval{}, err
	}
	id, err := newID("appr")
	if err != nil {
		return domain.Approval{}, err
	}
	now := time.Now().UTC()
	approval := domain.Approval{ID: domain.ApprovalID(id), RequestID: requestID, Decision: decision, DecidedBy: actorID, DecidedAt: now}
	if _, err := tx.Exec(ctx, `INSERT INTO approvals(id, organization_id, request_id, decision, decided_by, decided_at)
		VALUES ($1,$2,$3,$4,$5,$6)`, approval.ID, organizationID, requestID, decision, actorID, now); err != nil {
		return domain.Approval{}, translateConstraintError(err)
	}
	if decision == domain.ApprovalApproved {
		if _, err := queueDeploymentJob(ctx, tx, actorID, organizationID, request, now); err != nil {
			return domain.Approval{}, err
		}
	}
	action := "deployment.approval.reject"
	if decision == domain.ApprovalApproved {
		action = "deployment.approval.approve"
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, action, "deployment_request", string(requestID), now); err != nil {
		return domain.Approval{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Approval{}, translateConstraintError(err)
	}
	return approval, nil
}

func requireDeploymentGrant(ctx context.Context, tx pgx.Tx, actorID domain.UserID, organizationID domain.OrganizationID,
	environmentID domain.EnvironmentID, capability domain.Capability) error {
	var hasGrant bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM environment_grants g
		WHERE g.organization_id=$1 AND g.environment_id=$2 AND g.capability=$4 AND g.revoked_at IS NULL
		AND (g.user_id=$3 OR (g.team_id IS NOT NULL AND EXISTS (
			SELECT 1 FROM team_memberships tm JOIN teams t ON t.id=tm.team_id
			WHERE tm.team_id=g.team_id AND tm.user_id=$3 AND tm.status='active'
			AND tm.role IN ('owner','developer') AND t.organization_id=$1
		)))
	)`, organizationID, environmentID, actorID, capability).Scan(&hasGrant); err != nil {
		return fmt.Errorf("check environment capability grant: %w", err)
	}
	if !hasGrant {
		return domain.ErrAccessDenied
	}
	return nil
}
