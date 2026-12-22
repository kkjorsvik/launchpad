package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// Called only inside the authorized pair snapshot. The latest evaluation can
// be a retry of an older slot and may be outside the current history page.
func readSchedule(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, q domain.PolicyQuery) (*domain.PolicySchedule, error) {
	args := []any{org, q.Service, q.Environment}
	p := &domain.PolicySchedule{}
	var asOf time.Time
	err := tx.QueryRow(ctx, `SELECT transaction_timestamp(),coalesce((SELECT CASE WHEN enabled THEN 'enabled' ELSE 'disabled' END
 FROM policy_schedules WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3),'never_enabled')`, args...).Scan(&asOf, &p.State)
	if err != nil {
		return nil, err
	}
	var d domain.RecordedDecision
	err = scanDecision(tx.QueryRow(ctx, `WITH page AS (SELECT * FROM policy_evaluations
 WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 AND schedule_id=$4
 ORDER BY evaluated_at DESC,id DESC LIMIT 1)`+decisionProjection, append(args, PolicyScheduleID)...), &d)
	if err == nil {
		p.Last = &d
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	p.Activity, err = readActivity(ctx, tx, org, q, asOf)
	return p, err
}

func readActivity(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, q domain.PolicyQuery, asOf time.Time) ([]domain.ScheduleActivity, error) {
	activity := []domain.ScheduleActivity{}
	rows, err := tx.Query(ctx, scheduleActivitySQL, org, q.Service, q.Environment, PolicyScheduleID, PolicyAttemptTimeout.Seconds(), asOf)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a domain.ScheduleActivity
		if err := rows.Scan(&a.Status, &a.Slot, &a.Observed, &a.DecisionID, &a.Reason); err != nil {
			return nil, err
		}
		a.Slot = a.Slot.UTC()
		activity = append(activity, a)
	}
	return activity, rows.Err()
}

// Limit each indexed stream before merging. A gap is a read-time inference,
// never a persisted failure. State at a slot is unknown before the first switch.
const scheduleActivitySQL = `
WITH minutes AS (
 SELECT generate_series(date_trunc('minute',$6::timestamptz) - interval '14 minutes',
                         $6::timestamptz - $5::float8 * interval '1 second',interval '1 minute') AS slot
), activity AS (
 (SELECT 'recorded' AS status,scheduled_for AS slot,evaluated_at AS observed,id AS decision_id,verdict AS reason,id
  FROM policy_evaluations
  WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 AND schedule_id=$4
  ORDER BY evaluated_at DESC,id DESC LIMIT 20)
 UNION ALL
 (SELECT kind,scheduled_for,observed_at,NULL,reason,id FROM policy_schedule_events
  WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 AND scheduled_for IS NOT NULL
  ORDER BY observed_at DESC,id DESC LIMIT 20)
 UNION ALL
 SELECT 'no_recorded_outcome',m.slot,NULL,NULL,'',NULL FROM minutes m
 WHERE (SELECT kind FROM policy_schedule_events
        WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3
          AND scheduled_for IS NULL AND observed_at<=m.slot
        ORDER BY observed_at DESC,id DESC LIMIT 1)='enabled'
 AND NOT EXISTS(SELECT FROM policy_evaluations
     WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 AND schedule_id=$4 AND scheduled_for=m.slot)
 AND NOT EXISTS(SELECT FROM policy_schedule_events
     WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 AND scheduled_for=m.slot)
)
SELECT status,slot,observed,decision_id,reason FROM activity
ORDER BY coalesce(observed,slot) DESC,status,id DESC LIMIT 20`
