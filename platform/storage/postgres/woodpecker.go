package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/woodpecker"
)

// CheckWoodpecker releases the database connection before provider I/O.
func (s *Store) CheckWoodpecker(ctx context.Context, id domain.ObservationID, c *woodpecker.Client) (domain.WoodpeckerCheck, error) {
	b := c.Binding()
	var h domain.ObservationHeader
	var commit string
	err := s.pool.QueryRow(ctx, `SELECT o.reported_header,coalesce(r.source_commit,'')
 FROM deployment_observations o LEFT JOIN releases r
 ON (r.organization_id,r.service_id,r.id)=(o.organization_id,o.service_id,o.reported_header->'Release'->>'ID')
 AND (SELECT count(*) FROM release_sources WHERE organization_id=r.organization_id AND service_id=r.service_id AND release_id=r.id)<=1
 WHERE o.organization_id=$1 AND o.service_id=$2 AND o.environment_id=$3 AND o.id=$4
 AND o.source_system='woodpecker' AND o.source_instance=$5 AND (o.external_job=$6 OR ($7 AND o.external_job=''))`, b.Organization, b.Service, b.Environment, id, b.Instance, b.Job, b.GitOpsPush).Scan(&h, &commit)
	if err != nil {
		return domain.WoodpeckerCheck{}, observationError(err)
	}
	// Only an explicit release reference or one reported source is comparable.
	switch {
	case len(h.Release.Sources) > 1:
		commit = ""
	case len(h.Release.Sources) == 1 && h.Release.ID == "":
		commit = h.Release.Sources[0].Commit
	case len(h.Release.Sources) == 1 && h.Release.Sources[0].Commit != commit:
		// An unresolved or contradictory explicit release cannot disambiguate a claim.
		commit = ""
	}
	v := c.Check(ctx, h, commit)
	err = s.pool.QueryRow(ctx, `INSERT INTO woodpecker_checks(organization_id,run_id,result,provider,repository,repository_id,number,pipeline_id,expected_commit,observed_commit,rerun_count,status,reason)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING checked_at`, b.Organization, id, v.Result, v.Provider, v.Repository, v.RepositoryID, v.Number, v.PipelineID, v.Expected, v.Commit, v.Reruns, v.Status, v.Reason).Scan(&v.CheckedAt)
	return v, err
}

func readWoodpeckerChecks(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, id domain.ObservationID) ([]domain.WoodpeckerCheck, error) {
	rows, err := tx.Query(ctx, `SELECT checked_at,result,provider,repository,repository_id,number,pipeline_id,expected_commit,observed_commit,rerun_count,status,reason FROM woodpecker_checks
 WHERE id IN (
 (SELECT id FROM woodpecker_checks WHERE organization_id=$1 AND run_id=$2 ORDER BY checked_at DESC,id DESC LIMIT 1)
 UNION
 (SELECT id FROM woodpecker_checks WHERE organization_id=$1 AND run_id=$2 AND result='confirmed' ORDER BY checked_at DESC,id DESC LIMIT 1))
 ORDER BY checked_at DESC,id DESC`, org, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.WoodpeckerCheck, error) {
		var v domain.WoodpeckerCheck
		err := row.Scan(&v.CheckedAt, &v.Result, &v.Provider, &v.Repository, &v.RepositoryID, &v.Number, &v.PipelineID, &v.Expected, &v.Commit, &v.Reruns, &v.Status, &v.Reason)
		return v, err
	})
}
