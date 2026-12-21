package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/argo"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// CheckArgo is operator-only. The immutable header must match every scope ID
// before making the request. No transaction or connection spans provider I/O.
func (s *Store) CheckArgo(ctx context.Context, id domain.ObservationID, c *argo.Client) (domain.ArgoCheck, error) {
	return s.checkArgo(ctx, id, c, nil)
}
func (s *Store) checkArgo(ctx context.Context, id domain.ObservationID, c *argo.Client, selection *int64) (domain.ArgoCheck, error) {
	b := c.Binding()
	var h domain.ObservationHeader
	err := s.pool.QueryRow(ctx, `SELECT reported_header FROM deployment_observations
 WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 AND id=$4`, b.Organization, b.Service, b.Environment, id).Scan(&h)
	if err != nil {
		return domain.ArgoCheck{}, observationError(err)
	}
	if h.ExpectedGitOpsCommit == "" {
		return domain.ArgoCheck{}, ErrMissingGitOps
	}
	check := c.Check(ctx, h.ExpectedGitOpsCommit)
	err = s.pool.QueryRow(ctx, `
        INSERT INTO argo_checks(organization_id,run_id,result,provider,application,
                                expected_revision,observed_revision,sync_status,health,baseline_id)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING checked_at`,
		b.Organization, id, check.Result, check.Provider, check.Application,
		check.Expected, check.Observed, check.Sync, check.Health, selection).Scan(&check.CheckedAt)
	return check, err
}

var ErrMissingGitOps = errors.New("no expected GitOps commit reported")

// Detail stays bounded even after many failed checks.
func readArgoChecks(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, id domain.ObservationID) ([]domain.ArgoCheck, error) {
	rows, err := tx.Query(ctx, `
        SELECT provider,application,expected_revision,observed_revision,sync_status,health,result,checked_at
        FROM argo_checks WHERE id IN (
            (SELECT id FROM argo_checks WHERE organization_id=$1 AND run_id=$2
             ORDER BY checked_at DESC,id DESC LIMIT 1)
            UNION
            (SELECT id FROM argo_checks WHERE organization_id=$1 AND run_id=$2 AND result='confirmed'
             ORDER BY checked_at DESC,id DESC LIMIT 1)
        ) ORDER BY checked_at DESC,id DESC`, org, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[domain.ArgoCheck])
}
