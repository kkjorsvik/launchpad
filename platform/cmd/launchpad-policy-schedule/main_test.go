package main

import (
	"testing"
	"time"
)

func TestSlot(t *testing.T) {
	now := time.Date(2026, 1, 1, 23, 59, 0, 0, time.FixedZone("west", -6*3600))
	got := nextSlot(now)
	action, slot := parse([]string{"tick", "2026-01-02T06:00:00Z"})
	if action != "tick" || slot != got || got.Location() != time.UTC {
		t.Fatal(action, slot, got)
	}
	for _, args := range [][]string{nil, {"tick"}, {"enable", "run"}, {"tick", "2026-01-01T00:00:01Z"}, {"tick", "2026-01-01T00:00:00+00:00"}, {"tick", "now"}} {
		if a, _ := parse(args); a != "" {
			t.Fatal(args)
		}
	}
}
