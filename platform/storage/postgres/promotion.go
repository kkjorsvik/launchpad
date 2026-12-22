package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// PromotionAdvice checks applicability only. The decision remains the sole
// source of a verdict, even when a more recent sample or decision exists.
func (s *Store) PromotionAdvice(ctx context.Context, p domain.MachinePrincipal, q domain.PromotionQuery) (domain.PromotionAdvisory, error) {
	var out domain.PromotionAdvisory
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	d, err := machineDecision(ctx, tx, p, q.Service, q.Source, q.DecisionID)
	if err != nil {
		return out, err
	}
	out.Decision = d
	out.CandidateDigest = q.Digest
	out.Result = "insufficient_evidence"
	var current int64
	var enabled bool
	var revision int64
	err = tx.QueryRow(ctx, `SELECT transaction_timestamp(),b.id,coalesce(c.enabled,false),coalesce(c.revision,0)
 FROM verification_baselines b LEFT JOIN (`+configQuery+` LIMIT 1) c ON true
 WHERE b.organization_id=$1 AND b.service_id=$2 AND b.environment_id=$3
 ORDER BY b.id DESC LIMIT 1`, p.OrganizationID, q.Service, q.Source).Scan(&out.CheckedAt, &current, &enabled, &revision)
	if err != nil {
		return out, err
	}
	switch {
	case d.Baseline != current:
		out.Reason = "baseline_changed"
	case revision == 0 || !enabled:
		out.Reason = "configuration_inactive"
	case d.ConfigurationRevision == nil || *d.ConfigurationRevision != revision || revision != q.ConfigurationRevision:
		out.Reason = "configuration_changed"
	case d.Destination != "eligible":
		out.Reason = "baseline_needs_review"
	default:
		out.Reason, err = advisoryEvidence(ctx, tx, p.OrganizationID, q, d, out.CheckedAt)
		if err != nil {
			return out, err
		}
		if out.Reason == "" {
			out.Result = d.Verdict
			out.Reason = "recorded_" + d.Verdict
		}
	}
	return out, nil
}

func advisoryEvidence(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, q domain.PromotionQuery, d domain.RecordedDecision, now time.Time) (string, error) {
	var digests []string
	var status string
	// Use the same observation-linked artifact IDs and live destination as
	// runtime verification. Neither the reported source nor a tag identifies it.
	err := tx.QueryRow(ctx, `SELECT `+destinationStatusSQL+`,
 COALESCE(array_agg(a.digest) FILTER (WHERE a.id IS NOT NULL),'{}')
 FROM deployment_observations o `+currentDestinationJoin+runtimeArtifactJoin+`
 WHERE o.organization_id=$1 AND o.service_id=$2 AND o.environment_id=$3 AND o.id=$4
 GROUP BY o.id,r.binding_id,r.enabled,r.revision,r.destination_type`, org, q.Service, q.Source, d.Observation).Scan(&status, &digests)
	if err != nil {
		return "", err
	}
	switch {
	case status != "eligible":
		return "baseline_needs_review", nil
	case len(digests) != 1:
		return "artifact_unavailable", nil
	case digests[0] != q.Digest:
		return "artifact_mismatch", nil
	}
	if reason := advisoryAge(d.Argo, d.ArgoSeconds, now); reason != "" {
		return "argo_" + reason, nil
	}
	if reason := advisoryAge(d.Kubernetes, d.KubernetesSeconds, now); reason != "" {
		return "kubernetes_" + reason, nil
	}
	// A newer check supersedes the recorded evidence. Never substitute it.
	var same, matches bool
	err = tx.QueryRow(ctx, `SELECT
 a.id=$4 AND a.checked_at=$5 AND a.result=$6 AND
 k.id=$7 AND k.checked_at=$8 AND k.evidence->>'result'=$9,
 coalesce(k.evidence->>'expected_digest'=$10,false)
 FROM (SELECT * FROM argo_checks WHERE baseline_id=$1 AND organization_id=$2 AND run_id=$3 ORDER BY checked_at DESC,id DESC LIMIT 1) a
 CROSS JOIN (SELECT * FROM runtime_checks WHERE baseline_id=$1 AND organization_id=$2 AND run_id=$3 ORDER BY checked_at DESC,id DESC LIMIT 1) k`,
		d.Baseline, org, d.Observation, d.Argo.EvidenceID, d.Argo.CheckedAt, d.Argo.Sample, d.Kubernetes.EvidenceID, d.Kubernetes.CheckedAt, d.Kubernetes.Sample, q.Digest).Scan(&same, &matches)
	if errors.Is(err, pgx.ErrNoRows) {
		return "missing_evidence", nil
	}
	if err != nil {
		return "", err
	}
	if !same {
		return "evidence_changed", nil
	}
	if !matches {
		return "runtime_digest_mismatch", nil
	}
	return "", nil
}

func advisoryAge(r domain.PolicyRule, seconds int, now time.Time) string {
	switch {
	case r.EvidenceID == 0 || r.CheckedAt == nil || r.CheckedAt.IsZero():
		return "missing_evidence"
	case r.CheckedAt.After(now):
		return "future_evidence"
	case now.Sub(*r.CheckedAt) >= time.Duration(seconds)*time.Second:
		return "stale"
	}
	return ""
}
