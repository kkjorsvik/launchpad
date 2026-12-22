//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

// Uses the selected runtime fixture and its enabled policy revision 5.
func testPolicyTicks(t *testing.T, ctx context.Context, s *Store, target VerificationTarget, slot time.Time) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	run := func(at time.Time) PolicyTick {
		t.Helper()
		r, err := s.RunPolicyTick(ctx, target, at)
		must(err)
		return r
	}
	count := func(want int) {
		t.Helper()
		var n int
		must(s.pool.QueryRow(ctx, "SELECT count(*) FROM policy_evaluations WHERE schedule_id IS NOT NULL").Scan(&n))
		if n != want {
			t.Fatalf("got %d scheduled decisions, want %d", n, want)
		}
	}
	count(0)
	bad := target
	bad.Argo.Path = "wrong"
	if _, err := s.RunPolicyTick(ctx, bad, slot); err == nil {
		t.Fatal("target mismatch")
	}
	if err := s.SetPolicySchedule(ctx, bad, false); err == nil {
		t.Fatal("disabled outside target")
	}

	// Fail at COMMIT, after the insert returned a decision ID.
	_, err := s.pool.Exec(ctx, `CREATE FUNCTION fail_tick() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'fixture'; END $$;
 CREATE CONSTRAINT TRIGGER fail_tick AFTER INSERT ON policy_evaluations
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION fail_tick()`)
	must(err)
	if r, err := s.RunPolicyTick(ctx, target, slot); err == nil || r.Decision != nil {
		t.Fatal(r, err)
	}
	count(0)
	_, err = s.pool.Exec(ctx, "DROP TRIGGER fail_tick ON policy_evaluations; DROP FUNCTION fail_tick()")
	must(err)

	type attempt struct {
		r   PolicyTick
		err error
	}
	results := make(chan attempt, 8)
	worker := func(at time.Time) { r, err := s.RunPolicyTick(ctx, target, at); results <- attempt{r, err} }
	for range 8 {
		go worker(slot)
	}
	var id int64
	for range 8 {
		a := <-results
		must(a.err)
		switch a.r.Status {
		case "recorded":
			if id != 0 || a.r.Decision == nil || *a.r.Decision.ConfigurationRevision != 5 || a.r.Decision.Argo.EvidenceID == 0 {
				t.Fatal(a)
			}
			id = a.r.DecisionID
		case "skipped":
			if a.r.Reason != "overlap" {
				t.Fatal(a)
			}
		case "duplicate":
		default:
			t.Fatal(a)
		}
	}
	if retry := run(slot); retry.Status != "duplicate" || retry.DecisionID != id || id == 0 {
		t.Fatal(retry)
	}
	count(1)
	if d, err := s.EvaluatePolicy(ctx, target); err != nil || d.ID == id {
		t.Fatal(d, err)
	}
	count(1)

	// Hold back the next insert without blocking its scope/duplicate reads.
	gate, err := s.pool.Begin(ctx)
	must(err)
	defer func() { _ = gate.Rollback(ctx) }()
	_, err = gate.Exec(ctx, "LOCK TABLE policy_evaluations IN SHARE MODE")
	must(err)
	go worker(slot.Add(time.Minute))
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting bool
		must(s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_locks WHERE relation='policy_evaluations'::regclass
 AND mode='RowExclusiveLock' AND NOT granted AND database=(SELECT oid FROM pg_database WHERE datname=current_database()))`).Scan(&waiting))
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not reach insert")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if r := run(slot.Add(2 * time.Minute)); r.Reason != "overlap" {
		t.Fatal(r)
	}
	disable := make(chan error, 1)
	go func() { disable <- s.SetPolicySchedule(ctx, target, false) }()
	// Observe the disable queued behind the worker, itself blocked by gate.
	for {
		select {
		case err := <-disable:
			t.Fatal("disable passed active worker", err)
		default:
		}
		var queued bool
		must(s.pool.QueryRow(ctx, `SELECT EXISTS (
          SELECT FROM pg_stat_activity w, pg_stat_activity d
          WHERE $1=ANY(pg_blocking_pids(w.pid)) AND w.pid=ANY(pg_blocking_pids(d.pid))
        )`, int32(gate.Conn().PgConn().PID())).Scan(&queued))
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("disable did not queue behind worker")
		}
		time.Sleep(10 * time.Millisecond)
	}
	must(gate.Commit(ctx))
	active := <-results
	must(active.err)
	if active.r.Status != "recorded" {
		t.Fatal(active)
	}
	must(<-disable)
	if r := run(slot.Add(2 * time.Minute)); r.Reason != "schedule_disabled" {
		t.Fatal(r)
	}
	if r := run(slot); r.Status != "duplicate" || r.DecisionID != id {
		t.Fatal(r)
	}
	count(2)

	// A new revision changes future decisions, including for the same selection.
	must(s.SetPolicySchedule(ctx, target, true))
	_, err = s.ConfigurePolicy(ctx, target, 5, true, time.Minute, time.Hour)
	must(err)
	stale := run(slot.Add(3 * time.Minute)).Decision
	if stale == nil || stale.Argo.Reason != "stale" || stale.Kubernetes.Outcome != "pass" ||
		*stale.ConfigurationRevision != 6 || stale.Argo.EvidenceID != active.r.Decision.Argo.EvidenceID {
		t.Fatal(stale)
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO argo_checks
      (organization_id,run_id,result,provider,application,expected_revision,observed_revision,sync_status,health,baseline_id)
      SELECT organization_id,run_id,'unavailable',provider,application,expected_revision,'','','',baseline_id
      FROM argo_checks WHERE id=$1`, stale.Argo.EvidenceID)
	must(err)
	newer := run(slot.Add(4 * time.Minute)).Decision
	if newer == nil || newer.Argo.Reason != "unavailable" || newer.Verdict != "insufficient_evidence" {
		t.Fatal(newer)
	}
	_, err = s.SelectBaseline(ctx, target, stale.Observation)
	must(err)
	empty := run(slot.Add(5 * time.Minute)).Decision
	if empty == nil || empty.Baseline == stale.Baseline || empty.Argo.Reason != "unchecked" || empty.Kubernetes.Reason != "unchecked" {
		t.Fatal(empty)
	}
	if r := run(slot); r.Status != "duplicate" || r.DecisionID != id {
		t.Fatal(r)
	}
	must(s.SetPolicySchedule(ctx, target, false))
	count(5)
}

// Use a fixed clock and roll back the synthetic transitions.
func testScheduleWindow(t *testing.T, ctx context.Context, s *Store, target VerificationTarget) {
	t.Helper()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	k := target.Kubernetes
	q := domain.PolicyQuery{Service: k.Service, Environment: k.Environment}
	slot := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, e := range []struct {
		offset int
		kind   string
	}{{-5, "enabled"}, {-3, "disabled"}, {0, "enabled"}} {
		_, err = tx.Exec(ctx, `INSERT INTO policy_schedule_events(organization_id,service_id,environment_id,observed_at,kind)
 VALUES($1,$2,$3,$4,$5)`, k.Organization, k.Service, k.Environment, slot.Add(time.Duration(e.offset)*time.Minute-time.Second), e.kind)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		elapsed time.Duration
		count   int
	}{{9 * time.Second, 2}, {10 * time.Second, 3}, {time.Hour, 14}, {time.Hour + 10*time.Second, 15}} {
		list, err := readActivity(ctx, tx, k.Organization, q, slot.Add(c.elapsed))
		if err != nil || len(list) != c.count {
			t.Fatal(c, list, err)
		}
		for _, a := range list {
			if a.Status != "no_recorded_outcome" || a.Observed != nil || a.Slot.Before(slot.Add(-5*time.Minute)) || a.Slot.Before(slot) && a.Slot.After(slot.Add(-4*time.Minute)) {
				t.Fatal(a)
			}
		}
	}
}
