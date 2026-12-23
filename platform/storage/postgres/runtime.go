package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/kubecheck"
)

// CheckRuntime is called by an operator with database access. Resolve the
// immutable correlation and validate the current binding before any HTTP I/O.
func (s *Store) CheckRuntime(ctx context.Context, id domain.ObservationID, client *kubecheck.Client) (domain.RuntimeCheck, error) {
	return s.checkRuntime(ctx, id, client, nil)
}
func (s *Store) checkRuntime(ctx context.Context, id domain.ObservationID, client *kubecheck.Client, selection *int64) (domain.RuntimeCheck, error) {
	b := client.Binding()
	digests, media, _, err := runtimeInputs(ctx, s.pool, id, b)
	if err != nil {
		return domain.RuntimeCheck{}, err
	}
	check := client.Empty()
	switch len(digests) {
	case 0:
		check.Reason = "missing_artifact"
	case 1:
		check = client.Check(ctx, digests[0])
		// A different repository digest may be a platform child of an index
		// (or the reverse). Require positive manifest metadata on both sides.
		if check.Reason == "unresolved_digest" && manifest(media[0]) {
			observed := kubecheck.Digest(check.Replicas[0].ImageID)
			var kinds []string
			err = s.pool.QueryRow(ctx, `SELECT ARRAY(SELECT DISTINCT media_type FROM release_artifacts
 WHERE organization_id=$1 AND service_id=$2 AND artifact_type='oci-image' AND digest=$3)`, b.Organization, b.Service, observed).Scan(&kinds)
			if err != nil {
				return domain.RuntimeCheck{}, observationError(err)
			}
			if len(kinds) == 1 && manifest(kinds[0]) {
				check.Result = "mismatch"
				check.Reason = "different_manifest"
			}
		}
	default:
		check.Reason = "ambiguous_artifact"
	}
	err = s.pool.QueryRow(ctx, `INSERT INTO runtime_checks(organization_id,run_id,evidence,baseline_id)
 VALUES ($1,$2,$3::jsonb - 'checked_at',$4) RETURNING checked_at`, b.Organization, id, check, selection).Scan(&check.CheckedAt)
	return check, err
}

func manifest(media string) bool {
	return media == "application/vnd.oci.image.manifest.v1+json" || media == "application/vnd.docker.distribution.manifest.v2+json"
}

func readRuntimeChecks(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, id domain.ObservationID) ([]domain.RuntimeCheck, error) {
	rows, err := tx.Query(ctx, `
 SELECT evidence,checked_at FROM runtime_checks WHERE id IN (
    (SELECT id FROM runtime_checks WHERE organization_id=$1 AND run_id=$2
     ORDER BY checked_at DESC,id DESC LIMIT 1)
    UNION
    (SELECT id FROM runtime_checks WHERE organization_id=$1 AND run_id=$2 AND evidence->>'result'='confirmed'
     ORDER BY checked_at DESC,id DESC LIMIT 1)
 ) ORDER BY checked_at DESC,id DESC`, org, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.RuntimeCheck, error) {
		var r domain.RuntimeCheck
		err := row.Scan(&r, &r.CheckedAt)
		return r, err
	})
}

type runtimeQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Both CLI resolution and detail reads compare the observation (o) to the
// current revision, not the historically reported revision. Keep missing
// rows visible to detail. Disabling also advances the revision.
const currentDestinationJoin = `
 LEFT JOIN destination_bindings d ON (d.organization_id,d.service_id,d.environment_id,d.id)
    =(o.organization_id,o.service_id,o.environment_id,o.binding_id)
 LEFT JOIN destination_binding_revisions r ON (r.organization_id,r.binding_id,r.revision)
    =(d.organization_id,d.id,d.current_revision)`

const destinationStatusSQL = `CASE
 WHEN r.binding_id IS NULL THEN 'unavailable'
 WHEN NOT r.enabled THEN 'disabled'
 WHEN r.revision IS DISTINCT FROM o.binding_revision THEN 'revision_changed'
 WHEN r.destination_type <> 'kubernetes' OR o.binding_match <> 'matched' OR o.binding_disabled THEN 'unavailable'
 ELSE 'eligible' END`

const runtimeArtifactJoin = ` LEFT JOIN release_artifacts a ON (a.organization_id,a.service_id,a.release_id)
    =(o.organization_id,o.service_id,o.release_id)
    AND o.artifact_ids ? a.id AND a.artifact_type='oci-image'
    AND o.release_match IN ('matched','artifacts_only') AND NOT o.source_mismatch`

func runtimeInputs(ctx context.Context, q runtimeQuerier, id domain.ObservationID, b kubecheck.Binding) ([]string, []string, domain.ObservationHeader, error) {
	var digests, media []string
	var header domain.ObservationHeader
	err := q.QueryRow(ctx, `
 SELECT o.reported_header,COALESCE(array_agg(a.digest) FILTER (WHERE a.id IS NOT NULL),'{}'),
        COALESCE(array_agg(a.media_type) FILTER (WHERE a.id IS NOT NULL),'{}')
 FROM deployment_observations o
`+currentDestinationJoin+`
`+runtimeArtifactJoin+`
 WHERE o.organization_id=$1 AND o.id=$2 AND o.service_id=$3 AND o.environment_id=$4
   AND o.binding_id=$5 AND (`+destinationStatusSQL+`)='eligible' AND r.locator=$6::jsonb
 GROUP BY o.id`, b.Organization, id, b.Service, b.Environment, b.Destination, map[string]string{
		"cluster_id": b.Cluster, "namespace": b.Namespace, "workload_kind": "deployment", "workload_name": b.Deployment,
	}).Scan(&header, &digests, &media)
	if err != nil {
		return nil, nil, header, observationError(err)
	}
	return digests, media, header, nil
}
