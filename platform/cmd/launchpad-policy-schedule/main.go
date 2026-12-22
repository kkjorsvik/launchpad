package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kkjorsvik/launchpad/platform/internal/operator"
	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
)

func parse(args []string) (string, time.Time) {
	if len(args) == 1 {
		switch args[0] {
		case "enable", "disable", "run":
			return args[0], time.Time{}
		}
	}
	if len(args) == 2 && args[0] == "tick" {
		const layout = "2006-01-02T15:04:00Z"
		slot, err := time.Parse(layout, args[1])
		if err == nil && !slot.IsZero() && slot.Format(layout) == args[1] {
			return "tick", slot
		}
	}
	return "", time.Time{}
}

func main() {
	action, slot := parse(os.Args[1:])
	if action == "" {
		fmt.Fprintln(os.Stderr, "usage: launchpad-policy-schedule enable | disable | run | tick YYYY-MM-DDTHH:MM:00Z")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if action == "run" {
		for ctx.Err() == nil {
			// Compute the intended slot before sleeping. Never round a delayed
			// worker start or retry to the current minute.
			slot = nextSlot(time.Now())
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(slot)):
				if time.Now().Before(slot.Add(time.Minute)) {
					execute(ctx, "tick", slot)
				}
			}
		}
		return
	}
	if !execute(ctx, action, slot) {
		os.Exit(1)
	}
}

func nextSlot(now time.Time) time.Time { return now.UTC().Truncate(time.Minute).Add(time.Minute) }

func execute(parent context.Context, action string, slot time.Time) bool {
	ctx, cancel := context.WithTimeout(parent, postgres.PolicyAttemptTimeout)
	defer cancel()
	if err := invoke(ctx, action, slot); err != nil {
		failure := map[string]any{"status": "failed", "action": action, "schedule_id": postgres.PolicyScheduleID}
		if !slot.IsZero() {
			failure["scheduled_for"] = slot
		}
		_ = json.NewEncoder(os.Stderr).Encode(failure)
		return false
	}
	return true
}

func invoke(ctx context.Context, action string, slot time.Time) error {
	db, err := postgres.Open(ctx, os.Getenv("LAUNCHPAD_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	target := operator.Target()
	enc := json.NewEncoder(os.Stdout)
	if action == "tick" {
		result, err := db.RunPolicyTick(ctx, target, slot)
		if err != nil {
			return err
		}
		return enc.Encode(result)
	}
	enabled := action == "enable"
	if err = db.SetPolicySchedule(ctx, target, enabled); err != nil {
		return err
	}
	return enc.Encode(map[string]any{"schedule_id": postgres.PolicyScheduleID, "enabled": enabled})
}
