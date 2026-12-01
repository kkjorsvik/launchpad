package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func queueDeploymentJob(ctx context.Context, tx pgx.Tx, actorID domain.UserID, organizationID domain.OrganizationID,
	request domain.DeploymentRequest, now time.Time) (domain.Job, error) {
	id, err := newID("job")
	if err != nil {
		return domain.Job{}, err
	}
	job := domain.Job{ID: domain.JobID(id), RequestID: request.ID, Status: domain.JobQueued,
		IdempotencyKey: "deployment-request:" + string(request.ID), CreatedAt: now, UpdatedAt: now}
	if _, err := tx.Exec(ctx, `INSERT INTO jobs(id, organization_id, request_id, status, attempt_count, idempotency_key, created_at, updated_at)
		VALUES ($1,$2,$3,$4,0,$5,$6,$6)`, job.ID, organizationID, request.ID, job.Status, job.IdempotencyKey, now); err != nil {
		return domain.Job{}, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "deployment.job.queued", "job", string(job.ID), now); err != nil {
		return domain.Job{}, fmt.Errorf("audit queued deployment job: %w", err)
	}
	return job, nil
}
