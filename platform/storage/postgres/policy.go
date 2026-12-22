package postgres

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

type PolicyRule struct {
	EvidenceID int64      `json:"evidence_id,omitempty"`
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
	Sample     string     `json:"sample,omitempty"`
	Outcome    string     `json:"outcome"`
	Reason     string     `json:"reason"`
}

type PolicyEvaluation struct {
	ID          int64                `json:"id"`
	Policy      string               `json:"policy_id"`
	Revision    int                  `json:"revision"`
	EvaluatedAt time.Time            `json:"evaluated_at"`
	Baseline    int64                `json:"baseline_id"`
	Observation domain.ObservationID `json:"observation_id"`
	Destination string               `json:"destination_status"`
	Argo        PolicyRule           `json:"argo_revision"`
	Kubernetes  PolicyRule           `json:"kubernetes_digest"`
	Verdict     string               `json:"verdict"`
}

func (r *PolicyRule) evaluate(now time.Time, status string, consistent bool) {
	r.Outcome = "insufficient_evidence"
	switch {
	case status != "eligible":
		r.Reason = "baseline_needs_review_" + status
	case r.EvidenceID == 0:
		r.Reason = "unchecked"
	case r.CheckedAt == nil || r.CheckedAt.IsZero():
		r.Reason = "missing_timestamp"
	case r.CheckedAt.After(now):
		r.Reason = "future_timestamp"
	case now.Sub(*r.CheckedAt) >= 30*time.Minute:
		r.Reason = "stale"
	case !consistent:
		r.Reason = "inconclusive"
	case r.Sample == "confirmed":
		r.Outcome = "pass"
		r.Reason = "confirmed"
	case r.Sample == "mismatch":
		r.Outcome = "fail"
		r.Reason = "mismatch"
	case r.Sample == "unavailable" || r.Sample == "denied":
		r.Reason = "unavailable"
	case r.Sample == "pending" || r.Sample == "rollout":
		r.Reason = "pending"
	default:
		r.Reason = "inconclusive"
	}
}

func verdict(a, k PolicyRule) string {
	if a.Outcome == "fail" || k.Outcome == "fail" {
		return "fail"
	}
	if a.Outcome == "pass" && k.Outcome == "pass" {
		return "pass"
	}
	return "insufficient_evidence"
}

// EvaluatePolicy appends one decision without locking the baseline or calling providers.
// Only the target originally selected by this operator scope can evaluate it.
func (s *Store) EvaluatePolicy(ctx context.Context, t VerificationTarget) (PolicyEvaluation, error) {
	var d PolicyEvaluation
	hash, err := t.fingerprint()
	if err != nil {
		return d, err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return d, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	k := t.Kubernetes
	var stored []byte
	var application string
	err = tx.QueryRow(ctx, `SELECT b.id,b.run_id,b.target_hash,b.application,`+destinationStatusSQL+`,statement_timestamp()
 FROM verification_baselines b
 JOIN deployment_observations o ON (o.organization_id,o.id,o.service_id,o.environment_id)
   =(b.organization_id,b.run_id,b.service_id,b.environment_id)
 `+currentDestinationJoin+`
 WHERE b.organization_id=$1 AND b.service_id=$2 AND b.environment_id=$3 ORDER BY b.id DESC LIMIT 1`, k.Organization, k.Service, k.Environment).Scan(&d.Baseline, &d.Observation, &stored, &application, &d.Destination, &d.EvaluatedAt)
	if err != nil {
		return d, observationError(err)
	}
	if !bytes.Equal(hash, stored) {
		return d, ErrTargetChanged
	}
	var sha, digest string
	if d.Destination == "eligible" {
		digests, _, header, e := runtimeInputs(ctx, tx, d.Observation, k)
		if e != nil && !errors.Is(e, domain.ErrNotFound) {
			return d, e
		}
		if e != nil || len(digests) != 1 || header.ExpectedGitOpsCommit == "" {
			d.Destination = "unavailable"
		} else {
			sha, digest = header.ExpectedGitOpsCommit, digests[0]
		}
	}
	a, r := &d.Argo, &d.Kubernetes
	var argoOK, kubeOK bool
	err = tx.QueryRow(ctx, `SELECT id,checked_at,result,
 provider=$2 AND application=$3 AND expected_revision=$4 AND
 (result<>'mismatch' OR (observed_revision<>'' AND observed_revision<>expected_revision))
 FROM argo_checks WHERE baseline_id=$1 ORDER BY checked_at DESC,id DESC LIMIT 1`, d.Baseline, t.Argo.Origin, application, sha).Scan(&a.EvidenceID, &a.CheckedAt, &a.Sample, &argoOK)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return d, err
	}
	err = tx.QueryRow(ctx, `SELECT id,checked_at,evidence->>'result',evidence @> $2::jsonb
 FROM runtime_checks WHERE baseline_id=$1 ORDER BY checked_at DESC,id DESC LIMIT 1`, d.Baseline, map[string]string{"cluster": k.Cluster, "namespace": k.Namespace, "deployment": k.Deployment, "container": k.Container, "expected_digest": digest}).Scan(&r.EvidenceID, &r.CheckedAt, &r.Sample, &kubeOK)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return d, err
	}
	a.evaluate(d.EvaluatedAt, d.Destination, argoOK)
	r.evaluate(d.EvaluatedAt, d.Destination, kubeOK)
	d.Policy, d.Revision = "baseline-convergence", 1
	d.Verdict = verdict(*a, *r)
	err = tx.QueryRow(ctx, `INSERT INTO policy_evaluations
 (organization_id,run_id,baseline_id,evaluated_at,policy_id,revision,verdict,destination_status,argo_rule,kubernetes_rule)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, k.Organization, d.Observation, d.Baseline, d.EvaluatedAt, d.Policy, d.Revision, d.Verdict, d.Destination, a, r).Scan(&d.ID)
	if err != nil {
		return d, err
	}
	return d, tx.Commit(ctx)
}
