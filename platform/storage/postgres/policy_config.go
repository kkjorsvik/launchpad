package postgres

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

var ErrPolicyDisabled = errors.New("policy disabled")

const DefaultFreshness = 30 * time.Minute

func ValidFreshness(d time.Duration) bool {
	return d >= time.Second && d <= 24*time.Hour && d%time.Second == 0
}

type PolicyConfiguration struct {
	Revision          int64     `json:"revision"`
	Enabled           bool      `json:"enabled"`
	ArgoSeconds       int       `json:"argo_seconds"`
	KubernetesSeconds int       `json:"kubernetes_seconds"`
	CreatedAt         time.Time `json:"created_at"`
}

// Check the same trusted operator target for edits, history and evaluation.
// A changed destination must still be evaluable as needing review.
func policyScope(ctx context.Context, tx pgx.Tx, t VerificationTarget) (PolicyEvaluation, string, error) {
	var d PolicyEvaluation
	hash, err := t.fingerprint()
	if err != nil {
		return d, "", err
	}
	k := t.Kubernetes
	var stored []byte
	var application string
	err = tx.QueryRow(ctx, `SELECT b.id,b.run_id,b.target_hash,b.application,`+destinationStatusSQL+`,statement_timestamp()
 FROM verification_baselines b
 JOIN deployment_observations o ON (o.organization_id,o.id,o.service_id,o.environment_id)
   =(b.organization_id,b.run_id,b.service_id,b.environment_id)
 `+currentDestinationJoin+`
 WHERE b.organization_id=$1 AND b.service_id=$2 AND b.environment_id=$3 ORDER BY b.id DESC LIMIT 1`,
		k.Organization, k.Service, k.Environment).Scan(&d.Baseline, &d.Observation, &stored, &application, &d.Destination, &d.EvaluatedAt)
	if err != nil {
		return d, "", observationError(err)
	}
	if !bytes.Equal(hash, stored) {
		return d, "", ErrTargetChanged
	}
	return d, application, nil
}

const configQuery = `SELECT revision,enabled,argo_seconds,kubernetes_seconds,created_at
 FROM policy_configurations WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3
 ORDER BY revision DESC`

func currentConfig(ctx context.Context, tx pgx.Tx, t VerificationTarget) (PolicyConfiguration, error) {
	k := t.Kubernetes
	var c PolicyConfiguration
	err := tx.QueryRow(ctx, configQuery+" LIMIT 1", k.Organization, k.Service, k.Environment).Scan(&c.Revision, &c.Enabled, &c.ArgoSeconds, &c.KubernetesSeconds, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		seconds := int(DefaultFreshness / time.Second)
		return PolicyConfiguration{Enabled: true, ArgoSeconds: seconds, KubernetesSeconds: seconds}, nil
	}
	return c, err
}

func (s *Store) PolicyHistory(ctx context.Context, t VerificationTarget) ([]PolicyConfiguration, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, _, err = policyScope(ctx, tx, t); err != nil {
		return nil, err
	}
	k := t.Kubernetes
	rows, err := tx.Query(ctx, configQuery, k.Organization, k.Service, k.Environment)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PolicyConfiguration])
}

// ConfigurePolicy only inserts. Two writers who saw the same current revision
// compete for the same primary key even when there was no previous row.
func (s *Store) ConfigurePolicy(ctx context.Context, t VerificationTarget, expected int64, enabled bool, argo, kube time.Duration) (PolicyConfiguration, error) {
	var c PolicyConfiguration
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return c, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, _, err = policyScope(ctx, tx, t); err != nil {
		return c, err
	}
	c, err = currentConfig(ctx, tx, t)
	if err != nil {
		return PolicyConfiguration{}, err
	}
	if expected != c.Revision {
		return PolicyConfiguration{}, domain.ErrConflict
	}
	if enabled {
		for _, d := range []time.Duration{argo, kube} {
			if !ValidFreshness(d) {
				return PolicyConfiguration{}, errors.New("freshness must be whole seconds from 1s through 24h")
			}
		}
		c.ArgoSeconds = int(argo / time.Second)
		c.KubernetesSeconds = int(kube / time.Second)
	}
	k := t.Kubernetes
	c.Revision++
	c.Enabled = enabled
	err = tx.QueryRow(ctx, `INSERT INTO policy_configurations
 (organization_id,service_id,environment_id,revision,enabled,argo_seconds,kubernetes_seconds)
 VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING created_at`,
		k.Organization, k.Service, k.Environment, c.Revision, c.Enabled, c.ArgoSeconds, c.KubernetesSeconds).Scan(&c.CreatedAt)
	if err != nil {
		return PolicyConfiguration{}, translateConstraintError(err)
	}
	return c, translateConstraintError(tx.Commit(ctx))
}
