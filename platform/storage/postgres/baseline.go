package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/argo"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/kubecheck"
	"github.com/kkjorsvik/launchpad/platform/observations"
)

// VerificationTarget contains only trusted, non-credential operator settings.
// Persist the config fingerprint, never an endpoint to dial from the database.
type VerificationTarget struct {
	Argo       argo.Binding
	Kubernetes kubecheck.Binding
	KubeOrigin string
}

type Selection struct {
	id          int64
	observation domain.ObservationID
	target      VerificationTarget
}

func (s Selection) Observation() domain.ObservationID { return s.observation }

var ErrBaseline = errors.New("invalid verification target or incomplete baseline inputs")
var ErrTargetChanged = errors.New("operator settings differ from the selected verification target")

func (t VerificationTarget) fingerprint() ([]byte, error) {
	a, k := t.Argo, t.Kubernetes
	if a.Validate() != nil || k.Validate(t.KubeOrigin) != nil || a.Organization != k.Organization || a.Service != k.Service || a.Environment != k.Environment {
		return nil, ErrBaseline
	}
	encoded, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(encoded)
	return sum[:], nil
}

func validateBaseline(ctx context.Context, q runtimeQuerier, t VerificationTarget, id domain.ObservationID) error {
	digests, _, h, err := runtimeInputs(ctx, q, id, t.Kubernetes)
	if err != nil {
		return err
	}
	if len(digests) != 1 || !observations.ValidGitOpsCommit(h.ExpectedGitOpsCommit) {
		return ErrBaseline
	}
	return nil
}

// SelectBaseline is the only operation that changes the selection.
func (s *Store) SelectBaseline(ctx context.Context, t VerificationTarget, id domain.ObservationID) (*domain.VerificationBaseline, error) {
	hash, err := t.fingerprint()
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = validateBaseline(ctx, tx, t, id); err != nil {
		return nil, err
	}
	a, k := t.Argo, t.Kubernetes
	application := a.Namespace + "/" + a.Project + "/" + a.Application
	workload := k.Cluster + "/" + k.Namespace + "/" + k.Deployment + "/" + k.Container
	_, err = tx.Exec(ctx, `INSERT INTO verification_baselines
 (organization_id,service_id,environment_id,run_id,target_hash,application,workload)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, k.Organization, k.Service, k.Environment, id, hash, application, workload)
	if err != nil {
		return nil, err
	}
	b, err := readBaseline(ctx, tx, k.Organization, k.Service, k.Environment)
	if err != nil {
		return nil, err
	}
	return b, tx.Commit(ctx)
}

// Resolve once for both checks. A concurrent selection cannot redirect
// the second check or inherit results that are still in flight.
func (s *Store) ResolveBaseline(ctx context.Context, t VerificationTarget) (Selection, error) {
	return resolveBaseline(ctx, s.pool, t)
}

func resolveBaseline(ctx context.Context, q runtimeQuerier, t VerificationTarget) (Selection, error) {
	hash, err := t.fingerprint()
	if err != nil {
		return Selection{}, err
	}
	var selected Selection
	var stored []byte
	k := t.Kubernetes
	err = q.QueryRow(ctx, `SELECT id,run_id,target_hash FROM verification_baselines
 WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 ORDER BY id DESC LIMIT 1`, k.Organization, k.Service, k.Environment).Scan(&selected.id, &selected.observation, &stored)
	if err != nil {
		return Selection{}, observationError(err)
	}
	if !bytes.Equal(hash, stored) {
		return Selection{}, ErrTargetChanged
	}
	if err = validateBaseline(ctx, q, t, selected.observation); err != nil {
		return Selection{}, err
	}
	selected.target = t
	return selected, nil
}

func (b Selection) CheckArgo(ctx context.Context, s *Store, c *argo.Client) (domain.ArgoCheck, error) {
	if b.id == 0 || c.Binding() != b.target.Argo {
		return domain.ArgoCheck{}, ErrTargetChanged
	}
	return s.checkArgo(ctx, b.observation, c, &b.id)
}

func (b Selection) CheckRuntime(ctx context.Context, s *Store, c *kubecheck.Client) (domain.RuntimeCheck, error) {
	if b.id == 0 || c.Binding() != b.target.Kubernetes || c.Origin() != b.target.KubeOrigin {
		return domain.RuntimeCheck{}, ErrTargetChanged
	}
	return s.checkRuntime(ctx, b.observation, c, &b.id)
}

// Detail reads call this only after service.view authorization. Selection reads
// its own insert in the same snapshot used to validate the destination.
func readBaseline(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, service domain.ServiceID, env domain.EnvironmentID) (*domain.VerificationBaseline, error) {
	baselines, err := readBaselines(ctx, tx, org, service, env)
	return baselines[env], err
}

// An empty environment projects all selections for one authorized service.
func readBaselines(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, service domain.ServiceID, env domain.EnvironmentID) (map[domain.EnvironmentID]*domain.VerificationBaseline, error) {
	rows, err := tx.Query(ctx, `
 WITH current_selection AS (
 SELECT DISTINCT ON (environment_id) * FROM verification_baselines
 WHERE organization_id=$1 AND service_id=$2 AND ($3='' OR environment_id=$3) ORDER BY environment_id,id DESC
 )
 SELECT b.environment_id,b.run_id,b.selected_at,b.application,b.workload,`+destinationStatusSQL+`,
 EXISTS(SELECT 1 FROM deployment_observations newer
 WHERE newer.organization_id=$1 AND newer.service_id=$2 AND newer.environment_id=b.environment_id
 AND newer.binding_id=o.binding_id AND newer.binding_match='matched'
 AND newer.first_received_at>o.first_received_at),
 coalesce(a.result,'unchecked'),a.checked_at,
 (SELECT max(checked_at) FROM argo_checks WHERE baseline_id=b.id AND result='confirmed'),
 coalesce(k.result,'unchecked'),k.checked_at,
 (SELECT max(checked_at) FROM runtime_checks WHERE baseline_id=b.id AND evidence->>'result'='confirmed')
 FROM current_selection b
 JOIN deployment_observations o ON (o.organization_id,o.id)=(b.organization_id,b.run_id)
`+currentDestinationJoin+`
 LEFT JOIN LATERAL (SELECT result,checked_at FROM argo_checks WHERE baseline_id=b.id ORDER BY checked_at DESC,id DESC LIMIT 1) a ON true
 LEFT JOIN LATERAL (SELECT CASE WHEN evidence->>'reason'='mixed_digests' THEN 'mixed_digests'
 ELSE evidence->>'result' END AS result,checked_at FROM runtime_checks WHERE baseline_id=b.id ORDER BY checked_at DESC,id DESC LIMIT 1) k ON true`,
		org, service, env)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[domain.EnvironmentID]*domain.VerificationBaseline)
	for rows.Next() {
		var id domain.EnvironmentID
		var b domain.VerificationBaseline
		err = rows.Scan(&id, &b.Observation, &b.SelectedAt, &b.Application, &b.Workload, &b.DestinationStatus, &b.NewerReport,
			&b.Argo.Result, &b.Argo.CheckedAt, &b.Argo.ConfirmedAt, &b.Kubernetes.Result, &b.Kubernetes.CheckedAt, &b.Kubernetes.ConfirmedAt)
		if err != nil {
			return nil, err
		}
		result[id] = &b
	}
	return result, rows.Err()
}

// WithBaseline holds a target-scoped transaction lock through both independent
// writes. The callback uses separate connections so a failed write cannot
// abort the other check. Only resolution errors can become baseline skips.
func (s *Store) WithBaseline(ctx context.Context, t VerificationTarget, check func(Selection) error) (skip string, err error) {
	k := t.Kubernetes
	key, err := json.Marshal([]string{"launchpad.baseline", string(k.Organization), string(k.Service), string(k.Environment)})
	if err != nil {
		return "", err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return "", err
	}
	defer func() {
		// Provider deadlines can outlast the resolution context.
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if e := tx.Rollback(cleanup); e != nil {
			skip = ""
			err = e
		}
	}()
	var locked bool
	if err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1,0))`, string(key)).Scan(&locked); err != nil {
		return "", err
	}
	if !locked {
		return "overlap", nil
	}
	selected, err := resolveBaseline(ctx, tx, t)
	switch err {
	case domain.ErrNotFound:
		b, e := readBaseline(ctx, tx, k.Organization, k.Service, k.Environment)
		if e != nil {
			return "", e
		}
		if b == nil {
			return "missing_baseline", nil
		}
		if b.DestinationStatus != "eligible" {
			return "destination_" + b.DestinationStatus, nil
		}
		return "invalid_baseline", nil
	case ErrTargetChanged:
		return "target_changed", nil
	case ErrBaseline:
		return "invalid_target_or_inputs", nil
	case nil:
		return "", check(selected)
	default:
		return "", err
	}
}
