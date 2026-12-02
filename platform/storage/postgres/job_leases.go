package postgres

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

const (
	deploymentJobLeaseDuration = time.Minute
	maximumDeploymentAttempts  = uint32(5)
)

func (store *Store) ClaimDeploymentJob(ctx context.Context, organizationID domain.OrganizationID, workerID string) (domain.JobLease, error) {
	workerID = strings.TrimSpace(workerID)
	if !validWorkerID(workerID) {
		return domain.JobLease{}, domain.ErrInvalidWorkerID
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return domain.JobLease{}, fmt.Errorf("begin deployment job claim: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return domain.JobLease{}, fmt.Errorf("read deployment queue clock: %w", err)
	}
	now = now.UTC()
	if err := failExhaustedLeases(ctx, tx, organizationID, now); err != nil {
		return domain.JobLease{}, err
	}
	var lease domain.JobLease
	var attemptCount int32
	err = tx.QueryRow(ctx, `SELECT j.id, j.request_id, j.status, j.attempt_count, j.idempotency_key, j.created_at, j.updated_at,
		dr.service_id, dr.environment_id, dr.release_id, dr.requested_by, dr.idempotency_key, dr.created_at,
		r.source_commit, r.image_digest, r.created_by, r.created_at
		FROM jobs j
		JOIN deployment_requests dr ON dr.organization_id=j.organization_id AND dr.id=j.request_id
		JOIN environments e ON e.organization_id=dr.organization_id AND e.id=dr.environment_id
		LEFT JOIN approvals a ON a.organization_id=dr.organization_id AND a.request_id=dr.id
		JOIN releases r ON r.organization_id=dr.organization_id AND r.service_id=dr.service_id AND r.id=dr.release_id
		WHERE j.organization_id=$1 AND j.attempt_count < $2 AND (
			(j.status IN ('queued','retry_wait') AND j.available_at <= $3) OR
			(j.status='running' AND j.lease_expires_at <= $3)
		)
		AND EXISTS (SELECT 1 FROM organization_memberships om JOIN users u ON u.id=om.user_id
			WHERE om.organization_id=$1 AND om.user_id=dr.requested_by AND om.status='active' AND u.status='active')
		AND EXISTS (SELECT 1 FROM organizations o WHERE o.id=$1 AND o.status='active')
		AND EXISTS (SELECT 1 FROM service_environments se WHERE se.organization_id=$1
			AND se.service_id=dr.service_id AND se.environment_id=dr.environment_id)
		AND EXISTS (SELECT 1 FROM environment_grants g WHERE g.organization_id=$1 AND g.environment_id=dr.environment_id
			AND g.capability='deployment.request' AND g.revoked_at IS NULL AND (g.user_id=dr.requested_by OR EXISTS (
				SELECT 1 FROM team_memberships tm JOIN teams t ON t.id=tm.team_id
				WHERE tm.team_id=g.team_id AND tm.user_id=dr.requested_by AND tm.status='active'
				AND tm.role IN ('owner','developer') AND t.organization_id=$1)))
		AND ((e.approval_policy='not_required' AND a.id IS NULL) OR
			(e.approval_policy IN ('required','required_by_different_user') AND a.decision='approved'
			AND (e.approval_policy <> 'required_by_different_user' OR a.decided_by <> dr.requested_by)
			AND EXISTS (SELECT 1 FROM organization_memberships om JOIN users u ON u.id=om.user_id
				WHERE om.organization_id=$1 AND om.user_id=a.decided_by AND om.status='active' AND u.status='active')
			AND EXISTS (SELECT 1 FROM environment_grants g WHERE g.organization_id=$1 AND g.environment_id=dr.environment_id
				AND g.capability='deployment.approve' AND g.revoked_at IS NULL AND (g.user_id=a.decided_by OR EXISTS (
					SELECT 1 FROM team_memberships tm JOIN teams t ON t.id=tm.team_id
					WHERE tm.team_id=g.team_id AND tm.user_id=a.decided_by AND tm.status='active'
					AND tm.role IN ('owner','developer') AND t.organization_id=$1)))))
		ORDER BY CASE WHEN j.status='running' THEN j.lease_expires_at ELSE j.available_at END, j.created_at
		LIMIT 1 FOR UPDATE OF j SKIP LOCKED`, organizationID, maximumDeploymentAttempts, now).Scan(
		&lease.Job.ID, &lease.Job.RequestID, &lease.Job.Status, &attemptCount, &lease.Job.IdempotencyKey, &lease.Job.CreatedAt, &lease.Job.UpdatedAt,
		&lease.Request.ServiceID, &lease.Request.EnvironmentID, &lease.Request.ReleaseID, &lease.Request.RequestedBy,
		&lease.Request.IdempotencyKey, &lease.Request.CreatedAt,
		&lease.Release.SourceCommit, &lease.Release.ImageDigest, &lease.Release.CreatedBy, &lease.Release.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return domain.JobLease{}, fmt.Errorf("finish empty deployment job claim: %w", err)
		}
		return domain.JobLease{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.JobLease{}, fmt.Errorf("select claimable deployment job: %w", err)
	}
	lease.Job.AttemptCount = uint32(attemptCount)
	lease.Request.ID = lease.Job.RequestID
	lease.Release.ID = lease.Request.ReleaseID
	lease.Release.ServiceID = lease.Request.ServiceID
	lease.Release.Sources, err = loadReleaseSources(ctx, tx, organizationID, lease.Request.ServiceID, lease.Request.ReleaseID)
	if err != nil {
		return domain.JobLease{}, fmt.Errorf("load claimed release sources: %w", err)
	}
	lease.Release.Artifacts, err = loadReleaseArtifacts(ctx, tx, organizationID, lease.Request.ServiceID, lease.Request.ReleaseID)
	if err != nil {
		return domain.JobLease{}, err
	}
	if lease.Job.Status == domain.JobRunning {
		if _, err := tx.Exec(ctx, `UPDATE deployments SET status='failed', finished_at=$3, outcome_code='worker_lease_expired'
			WHERE organization_id=$1 AND job_id=$2 AND attempt=$4 AND finished_at IS NULL`,
			organizationID, lease.Job.ID, now, attemptCount); err != nil {
			return domain.JobLease{}, fmt.Errorf("close expired deployment attempt: %w", err)
		}
		if err := domain.TransitionJob(&lease.Job, domain.JobRetryWait, now); err != nil {
			return domain.JobLease{}, err
		}
	}
	if err := domain.TransitionJob(&lease.Job, domain.JobRunning, now); err != nil {
		return domain.JobLease{}, err
	}
	lease.LeaseToken, err = newLeaseToken()
	if err != nil {
		return domain.JobLease{}, err
	}
	lease.LeaseExpiresAt = now.Add(deploymentJobLeaseDuration)
	tokenHash := hashLeaseToken(lease.LeaseToken)
	if _, err := tx.Exec(ctx, `UPDATE jobs SET status=$3, attempt_count=$4, lease_owner=$5, lease_token_hash=$6,
		lease_expires_at=$7, updated_at=$8 WHERE organization_id=$1 AND id=$2`, organizationID, lease.Job.ID,
		lease.Job.Status, lease.Job.AttemptCount, workerID, tokenHash, lease.LeaseExpiresAt, now); err != nil {
		return domain.JobLease{}, fmt.Errorf("lease deployment job: %w", err)
	}
	deploymentID, err := newID("dpl")
	if err != nil {
		return domain.JobLease{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO deployments(id, organization_id, request_id, job_id, attempt, service_id,
		environment_id, release_id, status, started_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'running',$9)`,
		deploymentID, organizationID, lease.Request.ID, lease.Job.ID, lease.Job.AttemptCount, lease.Request.ServiceID,
		lease.Request.EnvironmentID, lease.Request.ReleaseID, now); err != nil {
		return domain.JobLease{}, translateConstraintError(err)
	}
	if err := insertWorkerAudit(ctx, tx, organizationID, "deployment.job.claim", string(lease.Job.ID), now); err != nil {
		return domain.JobLease{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.JobLease{}, fmt.Errorf("commit deployment job claim: %w", err)
	}
	return lease, nil
}

func (store *Store) HeartbeatDeploymentJob(ctx context.Context, organizationID domain.OrganizationID, jobID domain.JobID,
	workerID, leaseToken string) (time.Time, error) {
	workerID = strings.TrimSpace(workerID)
	if !validWorkerID(workerID) || !validLeaseToken(leaseToken) {
		return time.Time{}, domain.ErrJobLeaseLost
	}
	var expiresAt time.Time
	err := store.pool.QueryRow(ctx, `UPDATE jobs SET lease_expires_at=clock_timestamp() + interval '60 seconds',
		updated_at=clock_timestamp() WHERE organization_id=$1 AND id=$2 AND status='running'
		AND lease_owner=$3 AND lease_token_hash=$4 AND lease_expires_at>clock_timestamp()
		RETURNING lease_expires_at`, organizationID, jobID, workerID, hashLeaseToken(leaseToken)).Scan(&expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, domain.ErrJobLeaseLost
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("extend deployment job lease: %w", err)
	}
	return expiresAt, nil
}

func (store *Store) CompleteDeploymentJob(ctx context.Context, organizationID domain.OrganizationID, jobID domain.JobID,
	workerID, leaseToken string, outcome domain.JobOutcome, outcomeCode string) (domain.Job, error) {
	workerID = strings.TrimSpace(workerID)
	if !validWorkerID(workerID) || !validLeaseToken(leaseToken) {
		return domain.Job{}, domain.ErrJobLeaseLost
	}
	if outcome != domain.JobOutcomeSucceeded && outcome != domain.JobOutcomeRetry && outcome != domain.JobOutcomeFailed {
		return domain.Job{}, domain.ErrInvalidJobOutcome
	}
	if !validOutcomeCode(outcomeCode) {
		return domain.Job{}, domain.ErrInvalidJobOutcome
	}
	if outcomeCode == "" {
		switch outcome {
		case domain.JobOutcomeRetry:
			outcomeCode = "retryable_failure"
		case domain.JobOutcomeFailed:
			outcomeCode = "worker_failure"
		}
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return domain.Job{}, fmt.Errorf("begin deployment job completion: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var job domain.Job
	var attemptCount int32
	var leaseOwner, leaseHash *string
	var leaseExpiresAt *time.Time
	err = tx.QueryRow(ctx, `SELECT id, request_id, status, attempt_count, idempotency_key, created_at, updated_at,
		lease_owner, lease_token_hash, lease_expires_at FROM jobs WHERE organization_id=$1 AND id=$2 FOR UPDATE`,
		organizationID, jobID).Scan(&job.ID, &job.RequestID, &job.Status, &attemptCount, &job.IdempotencyKey,
		&job.CreatedAt, &job.UpdatedAt, &leaseOwner, &leaseHash, &leaseExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Job{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Job{}, fmt.Errorf("load deployment job for completion: %w", err)
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return domain.Job{}, fmt.Errorf("read deployment completion clock: %w", err)
	}
	now = now.UTC()
	if job.Status != domain.JobRunning || leaseOwner == nil || leaseHash == nil || leaseExpiresAt == nil ||
		*leaseOwner != workerID || *leaseHash != hashLeaseToken(leaseToken) || !leaseExpiresAt.After(now) {
		return domain.Job{}, domain.ErrJobLeaseLost
	}
	job.AttemptCount = uint32(attemptCount)
	deploymentOutcome := domain.JobFailed
	switch outcome {
	case domain.JobOutcomeSucceeded:
		if err := domain.TransitionJob(&job, domain.JobSucceeded, now); err != nil {
			return domain.Job{}, err
		}
		deploymentOutcome = domain.JobSucceeded
	case domain.JobOutcomeFailed:
		if err := domain.TransitionJob(&job, domain.JobFailed, now); err != nil {
			return domain.Job{}, err
		}
	case domain.JobOutcomeRetry:
		if job.AttemptCount >= maximumDeploymentAttempts {
			if err := domain.TransitionJob(&job, domain.JobFailed, now); err != nil {
				return domain.Job{}, err
			}
			outcomeCode = "attempt_limit_exceeded"
		} else {
			if err := domain.TransitionJob(&job, domain.JobRetryWait, now); err != nil {
				return domain.Job{}, err
			}
		}
	}
	availableAt := now
	if job.Status == domain.JobRetryWait {
		availableAt = now.Add(retryBackoff(job.AttemptCount))
		if outcomeCode == "" {
			outcomeCode = "retryable_failure"
		}
	}
	deploymentTag, err := tx.Exec(ctx, `UPDATE deployments SET status=$4, finished_at=$5, outcome_code=$6
		WHERE organization_id=$1 AND job_id=$2 AND attempt=$3 AND finished_at IS NULL`,
		organizationID, jobID, job.AttemptCount, deploymentOutcome, now, outcomeCode)
	if err != nil {
		return domain.Job{}, fmt.Errorf("finish deployment attempt: %w", err)
	}
	if deploymentTag.RowsAffected() != 1 {
		return domain.Job{}, domain.ErrConflict
	}
	if _, err := tx.Exec(ctx, `UPDATE jobs SET status=$3, available_at=$4, lease_owner=NULL,
		lease_token_hash=NULL, lease_expires_at=NULL, updated_at=$5 WHERE organization_id=$1 AND id=$2`,
		organizationID, jobID, job.Status, availableAt, now); err != nil {
		return domain.Job{}, fmt.Errorf("persist deployment job outcome: %w", err)
	}
	if err := insertWorkerAudit(ctx, tx, organizationID, "deployment.job."+string(job.Status), string(job.ID), now); err != nil {
		return domain.Job{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Job{}, fmt.Errorf("commit deployment job completion: %w", err)
	}
	return job, nil
}

func failExhaustedLeases(ctx context.Context, tx pgx.Tx, organizationID domain.OrganizationID, now time.Time) error {
	rows, err := tx.Query(ctx, `UPDATE jobs SET status='failed', lease_owner=NULL, lease_token_hash=NULL,
		lease_expires_at=NULL, updated_at=$2 WHERE organization_id=$1 AND status='running'
		AND lease_expires_at <= $2 AND attempt_count >= $3 RETURNING id, attempt_count`,
		organizationID, now, maximumDeploymentAttempts)
	if err != nil {
		return fmt.Errorf("expire exhausted deployment jobs: %w", err)
	}
	type expiredJob struct {
		id      string
		attempt int32
	}
	var expired []expiredJob
	for rows.Next() {
		var job expiredJob
		if err := rows.Scan(&job.id, &job.attempt); err != nil {
			rows.Close()
			return fmt.Errorf("read expired deployment jobs: %w", err)
		}
		expired = append(expired, job)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("read expired deployment jobs: %w", err)
	}
	rows.Close()
	for _, job := range expired {
		if _, err := tx.Exec(ctx, `UPDATE deployments SET status='failed', finished_at=$3, outcome_code='worker_lease_expired'
			WHERE organization_id=$1 AND job_id=$2 AND attempt=$4 AND finished_at IS NULL`, organizationID, job.id, now, job.attempt); err != nil {
			return fmt.Errorf("finish exhausted deployment attempt: %w", err)
		}
		if err := insertWorkerAudit(ctx, tx, organizationID, "deployment.job.failed", job.id, now); err != nil {
			return err
		}
	}
	return nil
}

func insertWorkerAudit(ctx context.Context, tx pgx.Tx, organizationID domain.OrganizationID, action, targetID string, now time.Time) error {
	id, err := newID("aud")
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(id, organization_id, actor_id, action, target_kind, target_id, outcome, occurred_at)
		VALUES ($1,$2,NULL,$3,'job',$4,'success',$5)`, id, organizationID, action, targetID, now); err != nil {
		return fmt.Errorf("write worker audit event: %w", err)
	}
	return nil
}

func newLeaseToken() (string, error) {
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", fmt.Errorf("generate job lease token: %w", err)
	}
	return hex.EncodeToString(token[:]), nil
}

func hashLeaseToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func validLeaseToken(token string) bool {
	decoded, err := hex.DecodeString(token)
	return err == nil && len(decoded) == 32
}

func validWorkerID(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z') && !(char >= 'A' && char <= 'Z') && !(char >= '0' && char <= '9') && char != '.' && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func validOutcomeCode(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 64 {
		return false
	}
	for index, char := range value {
		if !(char >= 'a' && char <= 'z') && !(char >= '0' && char <= '9') && !(index > 0 && (char == '_' || char == '-')) {
			return false
		}
	}
	return true
}

func retryBackoff(attempt uint32) time.Duration {
	delay := 15 * time.Second
	for count := uint32(1); count < attempt && delay < 15*time.Minute; count++ {
		delay *= 2
	}
	if delay > 15*time.Minute {
		return 15 * time.Minute
	}
	return delay
}
