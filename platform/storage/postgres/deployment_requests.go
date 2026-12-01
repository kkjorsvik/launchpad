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

func (store *Store) ListDeploymentRequests(ctx context.Context, organizationID domain.OrganizationID, serviceID domain.ServiceID) ([]domain.DeploymentRequestSummary, error) {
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
	rows, err := tx.Query(ctx, `SELECT dr.id, dr.service_id, dr.environment_id, dr.release_id, dr.requested_by, dr.idempotency_key, dr.created_at,
		e.id, e.organization_id, e.slug, e.name, e.approval_policy, e.created_at,
		a.id, a.decision, a.decided_by, a.decided_at,
		j.id, j.status, j.attempt_count, j.idempotency_key, j.created_at, j.updated_at
		FROM deployment_requests dr JOIN environments e ON e.id=dr.environment_id
		LEFT JOIN approvals a ON a.request_id=dr.id
		LEFT JOIN jobs j ON j.organization_id=dr.organization_id AND j.request_id=dr.id
		WHERE dr.organization_id=$1 AND dr.service_id=$2 ORDER BY dr.created_at DESC, dr.id`, organizationID, serviceID)
	if err != nil {
		return nil, fmt.Errorf("list deployment requests: %w", err)
	}
	defer rows.Close()
	requests := make([]domain.DeploymentRequestSummary, 0)
	for rows.Next() {
		var summary domain.DeploymentRequestSummary
		var approvalID, approvalDecision, approvalDecidedBy *string
		var approvalDecidedAt *time.Time
		var jobID, jobStatus, jobIdempotencyKey *string
		var jobAttemptCount *int32
		var jobCreatedAt, jobUpdatedAt *time.Time
		if err := rows.Scan(&summary.Request.ID, &summary.Request.ServiceID, &summary.Request.EnvironmentID, &summary.Request.ReleaseID,
			&summary.Request.RequestedBy, &summary.Request.IdempotencyKey, &summary.Request.CreatedAt,
			&summary.Environment.ID, &summary.Environment.OrganizationID, &summary.Environment.Slug, &summary.Environment.Name,
			&summary.Environment.ApprovalPolicy, &summary.Environment.CreatedAt,
			&approvalID, &approvalDecision, &approvalDecidedBy, &approvalDecidedAt,
			&jobID, &jobStatus, &jobAttemptCount, &jobIdempotencyKey, &jobCreatedAt, &jobUpdatedAt); err != nil {
			return nil, fmt.Errorf("scan deployment request: %w", err)
		}
		if approvalID != nil && approvalDecision != nil && approvalDecidedBy != nil && approvalDecidedAt != nil {
			summary.Approval = &domain.Approval{ID: domain.ApprovalID(*approvalID), RequestID: summary.Request.ID,
				Decision: domain.ApprovalDecision(*approvalDecision), DecidedBy: domain.UserID(*approvalDecidedBy), DecidedAt: *approvalDecidedAt}
		}
		if jobID != nil && jobStatus != nil && jobAttemptCount != nil && jobIdempotencyKey != nil && jobCreatedAt != nil && jobUpdatedAt != nil {
			summary.Job = &domain.Job{ID: domain.JobID(*jobID), RequestID: summary.Request.ID, Status: domain.JobStatus(*jobStatus),
				AttemptCount: uint32(*jobAttemptCount), IdempotencyKey: *jobIdempotencyKey, CreatedAt: *jobCreatedAt, UpdatedAt: *jobUpdatedAt}
		}
		requests = append(requests, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read deployment requests: %w", err)
	}
	rows.Close()
	requestIDs := make([]string, 0, len(requests))
	requestIndexes := make(map[domain.DeploymentRequestID]int, len(requests))
	for index, request := range requests {
		requestIDs = append(requestIDs, string(request.Request.ID))
		requestIndexes[request.Request.ID] = index
	}
	attemptRows, err := tx.Query(ctx, `SELECT id, request_id, job_id, attempt, status, started_at, finished_at, outcome_code
		FROM deployments WHERE organization_id=$1 AND request_id = ANY($2::text[]) ORDER BY started_at, attempt`, organizationID, requestIDs)
	if err != nil {
		return nil, fmt.Errorf("list deployment attempts: %w", err)
	}
	for attemptRows.Next() {
		var attempt domain.Deployment
		var attemptNumber int32
		if err := attemptRows.Scan(&attempt.ID, &attempt.RequestID, &attempt.JobID, &attemptNumber, &attempt.Status,
			&attempt.StartedAt, &attempt.FinishedAt, &attempt.OutcomeCode); err != nil {
			attemptRows.Close()
			return nil, fmt.Errorf("scan deployment attempt: %w", err)
		}
		attempt.Attempt = uint32(attemptNumber)
		if index, ok := requestIndexes[attempt.RequestID]; ok {
			requests[index].Attempts = append(requests[index].Attempts, attempt)
		}
	}
	if err := attemptRows.Err(); err != nil {
		attemptRows.Close()
		return nil, fmt.Errorf("read deployment attempts: %w", err)
	}
	attemptRows.Close()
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
	var approvalPolicy domain.DeploymentApprovalPolicy
	if err := tx.QueryRow(ctx, `SELECT approval_policy FROM environments WHERE id=$1 AND organization_id=$2`, environmentID, organizationID).Scan(&approvalPolicy); err != nil {
		return domain.DeploymentRequest{}, false, fmt.Errorf("load deployment request approval policy: %w", err)
	}
	if approvalPolicy == domain.ApprovalNotRequired {
		if _, err := queueDeploymentJob(ctx, tx, actorID, organizationID, request, now); err != nil {
			return domain.DeploymentRequest{}, false, err
		}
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
	if err := requireDeploymentGrant(ctx, tx, actorID, organizationID, environmentID, domain.CapabilityRequestDeployment); err != nil {
		return err
	}
	return nil
}
