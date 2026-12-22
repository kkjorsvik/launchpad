package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

const PolicyAttemptTimeout = 10 * time.Second

const PolicyScheduleID = "baseline-convergence-minute"

var errNeverConfigured = errors.New("policy never configured")

type PolicyTick struct {
	Status     string            `json:"status"`
	Reason     string            `json:"reason,omitempty"`
	Schedule   string            `json:"schedule_id"`
	Slot       time.Time         `json:"scheduled_for"`
	DecisionID int64             `json:"decision_id,omitempty"`
	Decision   *PolicyEvaluation `json:"decision,omitempty"`
}

// SetPolicySchedule uses the same trusted target check as policy edits.
// An update waits for an admitted tick before changing the switch.
func (s *Store) SetPolicySchedule(ctx context.Context, t VerificationTarget, enabled bool) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, _, err = policyScope(ctx, tx, t); err != nil {
		return err
	}
	k := t.Kubernetes
	_, err = tx.Exec(ctx, `INSERT INTO policy_schedules(organization_id,service_id,environment_id,enabled)
 VALUES($1,$2,$3,$4) ON CONFLICT (organization_id,service_id,environment_id)
 DO UPDATE SET enabled=excluded.enabled`, k.Organization, k.Service, k.Environment, enabled)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RunPolicyTick retries once with a fresh snapshot if the previous holder
// committed just as this transaction took its repeatable-read snapshot.
func (s *Store) RunPolicyTick(ctx context.Context, t VerificationTarget, slot time.Time) (PolicyTick, error) {
	if slot.IsZero() || !slot.Equal(slot.Truncate(time.Minute)) || slot.After(time.Now()) {
		return PolicyTick{}, errors.New("expected an elapsed UTC minute boundary")
	}
	if _, err := t.fingerprint(); err != nil {
		return PolicyTick{}, err
	}
	result, err := s.policyTick(ctx, t, slot.UTC())
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.Code == "40001" || pg.Code == "23505" && pg.ConstraintName == "policy_occurrence") {
		result, err = s.policyTick(ctx, t, slot.UTC())
	}
	// Both transactions (including any internal retry) have ended. A
	// best-effort observation must never change the result of the tick.
	if result.Status != "recorded" && !errors.Is(err, ErrTargetChanged) && !errors.Is(err, errCommitUnknown) {
		kind, reason := result.Status, result.Reason
		if err != nil {
			kind, reason = "failed", "evaluation_error"
		}
		logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		k := t.Kubernetes
		_, _ = s.pool.Exec(logCtx, `INSERT INTO policy_schedule_events
        (organization_id,service_id,environment_id,scheduled_for,kind,reason)
        VALUES($1,$2,$3,$4,$5,$6)`, k.Organization, k.Service, k.Environment, slot.UTC(), kind, reason)
	}
	return result, err
}

var errCommitUnknown = errors.New("policy commit outcome unknown")

func (s *Store) policyTick(ctx context.Context, t VerificationTarget, slot time.Time) (PolicyTick, error) {
	out := PolicyTick{Schedule: PolicyScheduleID, Slot: slot, Status: "skipped"}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return PolicyTick{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	k := t.Kubernetes
	var enabled bool
	err = tx.QueryRow(ctx, `SELECT enabled FROM policy_schedules
 WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 FOR UPDATE NOWAIT`, k.Organization, k.Service, k.Environment).Scan(&enabled)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "55P03" {
		out.Reason = "overlap"
		return out, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return PolicyTick{}, err
	}

	// Resolve the enrolled target before disclosing an earlier decision ID.
	d, application, err := policyScope(ctx, tx, t)
	if errors.Is(err, domain.ErrNotFound) {
		out.Reason = "missing_baseline"
		return out, nil
	} else if err != nil {
		return PolicyTick{}, err
	}
	err = tx.QueryRow(ctx, `SELECT id FROM policy_evaluations WHERE organization_id=$1 AND service_id=$2
 AND environment_id=$3 AND schedule_id=$4 AND scheduled_for=$5`, k.Organization, k.Service, k.Environment, PolicyScheduleID, slot).Scan(&out.DecisionID)
	if err == nil {
		out.Status = "duplicate"
		return out, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return PolicyTick{}, err
	}
	if !enabled {
		out.Reason = "schedule_disabled"
		return out, nil
	}
	d, err = evaluatePolicy(ctx, tx, t, d, application, &slot)
	switch {
	case errors.Is(err, errNeverConfigured):
		out.Reason = "never_configured"
	case errors.Is(err, ErrPolicyDisabled):
		out.Reason = "policy_disabled"
	case err != nil:
		return PolicyTick{}, err
	default:
		if err = tx.Commit(ctx); err != nil {
			// A lost COMMIT response is not evidence of failure. PostgreSQL
			// rejections and explicit rollbacks are known failures.
			if !errors.As(err, &pg) && !errors.Is(err, pgx.ErrTxCommitRollback) {
				return PolicyTick{}, errCommitUnknown
			}
			return PolicyTick{}, err
		}
		out.Status = "recorded"
		out.DecisionID = d.ID
		out.Decision = &d
	}
	return out, nil
}
