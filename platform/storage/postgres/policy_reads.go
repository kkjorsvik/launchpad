package postgres

import (
	"context"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// VisiblePolicyDecisions resolves visibility, selection and settings in one
// snapshot. Manual rows predate pair columns, so scope through the selection.
func (s *Store) VisiblePolicyDecisions(ctx context.Context, actor domain.UserID, org domain.OrganizationID, q domain.PolicyQuery) (domain.PolicyPage, error) {
	var p domain.PolicyPage
	if q.Limit < 1 || q.Limit > 100 || q.After < 0 {
		return p, domain.ErrInvalidObservation
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return p, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	snapshot, err := observationVisibility(ctx, tx, actor, org)
	if err != nil {
		return p, err
	}
	if domain.Authorize(snapshot, domain.AuthorizationRequest{Capability: domain.CapabilityViewService, ServiceID: q.Service}) != nil {
		return p, domain.ErrNotFound
	}
	err = tx.QueryRow(ctx, `SELECT (SELECT max(id) FROM verification_baselines
 WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3)
 FROM service_environments WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3
 AND ($4::text='' OR EXISTS (SELECT FROM deployment_observations
 WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 AND id=$4))`, org, q.Service, q.Environment, q.Observation).Scan(&p.Baseline)
	if err != nil {
		return p, observationError(err)
	}
	var c PolicyConfiguration
	err = tx.QueryRow(ctx, configQuery+" LIMIT 1", org, q.Service, q.Environment).Scan(&c.Revision, &c.Enabled, &c.ArgoSeconds, &c.KubernetesSeconds, &c.CreatedAt)
	if err == nil {
		p.Configuration = &c
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return p, err
	}

	// The cursor must itself belong to this scope, even on observation pages.
	const scoped = decisionScope + `
 AND ($4::text='' OR e.run_id=$4)`
	args := []any{org, q.Service, q.Environment, q.Observation, q.After}
	if q.After != 0 {
		var ok bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1"+scoped+" AND e.id=$5)", args...).Scan(&ok); err != nil {
			return p, err
		}
		if !ok {
			return p, domain.ErrNotFound
		}
	}
	// Manual baseline-convergence revision 1 always used 1800 seconds.
	// Keep that historical value independent of future operator defaults.
	if q.Observation == "" {
		p.Schedule, err = readSchedule(ctx, tx, org, q)
		if err != nil {
			return domain.PolicyPage{}, err
		}
	}

	rows, err := tx.Query(ctx, `WITH page AS (SELECT e.*`+scoped+`
 AND ($5::bigint=0 OR (e.evaluated_at,e.id)<(SELECT evaluated_at,id FROM policy_evaluations WHERE id=$5))
 ORDER BY e.evaluated_at DESC,e.id DESC LIMIT $6)
`+decisionProjection+` ORDER BY e.evaluated_at DESC,e.id DESC`, append(args, q.Limit+1)...)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	p.Items = []domain.RecordedDecision{}
	for rows.Next() {
		if len(p.Items) == q.Limit {
			next := strconv.FormatInt(p.Items[q.Limit-1].ID, 10)
			p.Next = &next
			break
		}
		var d domain.RecordedDecision
		if err = scanDecision(rows, &d); err != nil {
			return domain.PolicyPage{}, err
		}
		p.Items = append(p.Items, d)
	}
	return p, rows.Err()
}

const decisionProjection = ` SELECT e.scheduled_for,e.id,e.policy_id,e.revision,e.evaluated_at,e.baseline_id,e.run_id,e.destination_status,
 e.argo_rule,e.kubernetes_rule,e.verdict,e.configuration_revision,
 CASE WHEN e.configuration_revision IS NULL AND e.revision=1 THEN 1800 ELSE c.argo_seconds END,
 CASE WHEN e.configuration_revision IS NULL AND e.revision=1 THEN 1800 ELSE c.kubernetes_seconds END
 FROM page e LEFT JOIN policy_configurations c ON
 (c.organization_id,c.service_id,c.environment_id,c.revision)=(e.organization_id,e.service_id,e.environment_id,e.configuration_revision)
 AND (e.service_id,e.environment_id)=($2,$3)
`

func scanDecision(row pgx.Row, d *domain.RecordedDecision) error {
	err := row.Scan(&d.ScheduledFor, &d.ID, &d.Policy, &d.Revision, &d.EvaluatedAt, &d.Baseline, &d.Observation, &d.Destination, &d.Argo, &d.Kubernetes, &d.Verdict, &d.ConfigurationRevision, &d.ArgoSeconds, &d.KubernetesSeconds)
	if d.ScheduledFor != nil {
		slot := d.ScheduledFor.UTC()
		d.ScheduledFor = &slot
	}
	return err
}

const decisionScope = ` FROM policy_evaluations e JOIN verification_baselines b
 ON (b.organization_id,b.run_id,b.id)=(e.organization_id,e.run_id,e.baseline_id)
 WHERE b.organization_id=$1 AND b.service_id=$2 AND b.environment_id=$3`

// MachinePolicyDecision checks the credential's fixed grants and reads the
// original selection and settings in the same read-only snapshot.
func (s *Store) MachinePolicyDecision(ctx context.Context, p domain.MachinePrincipal, service domain.ServiceID, env domain.EnvironmentID, id int64) (domain.RecordedDecision, error) {
	var d domain.RecordedDecision
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return d, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return machineDecision(ctx, tx, p, service, env, id)
}

func machineDecision(ctx context.Context, tx pgx.Tx, p domain.MachinePrincipal, service domain.ServiceID, env domain.EnvironmentID, id int64) (domain.RecordedDecision, error) {
	var d domain.RecordedDecision
	var err error
	scope := domain.MachineScope{Capability: domain.MachineCapabilityReadPolicyDecision, ServiceID: service, EnvironmentID: &env}
	if err = checkMachinePrincipalAuthorization(ctx, tx, p, scope); err != nil {
		return d, domain.ErrNotFound
	}
	err = scanDecision(tx.QueryRow(ctx, `WITH page AS (SELECT e.*`+decisionScope+` AND e.id=$4)`+decisionProjection, p.OrganizationID, service, env, id), &d)
	if err != nil {
		return d, observationError(err)
	}
	return d, nil
}
