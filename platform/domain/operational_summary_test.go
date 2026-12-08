package domain

import (
	"testing"
	"time"
)

func TestSummaryWindowAndCounts(t *testing.T) {
	now := time.Date(2026, 1, 2, 1, 0, 0, 0, time.FixedZone("west", -6*3600))
	for r, hours := range map[SummaryRange]int{Range24Hours: 24, Range7Days: 168, Range30Days: 720} {
		w, err := NewSummaryWindow(r, now)
		if err != nil || w.AsOf.Location() != time.UTC || w.AsOf.Sub(w.Since) != time.Duration(hours)*time.Hour {
			t.Fatalf("%+v %v", w, err)
		}
	}
	var c SummaryCounts
	for _, state := range []ObservationResult{ObservationSucceeded, ObservationFailed, ObservationRolledBack, ObservationDisputed, ObservationInProgress, ObservationCancelled, ObservationNoChange, ObservationRefused} {
		if err := c.Add(state, state == ObservationInProgress, 2); err != nil {
			t.Fatal(err)
		}
	}
	if c.Total != 16 || c.Stale != 2 || c.InProgress != 2 || c.Cancelled != 2 || c.NoChange != 2 || c.Refused != 2 {
		t.Fatalf("%+v", c)
	}
	if err := c.Add("unknown", false, 1); err == nil {
		t.Fatal("accepted unknown state")
	}
	var m SummaryCorrelation
	for _, v := range []ObservationMatch{ObservationMatched, ObservationArtifactsOnly, ObservationReferenceOnly, ObservationAmbiguous, ObservationUnmatched} {
		if err := m.Add(v, 1); err != nil {
			t.Fatal(err)
		}
	}
	if m.Matched != 1 || m.NotMatched != 4 || m.Unmatched != 1 {
		t.Fatalf("%+v", m)
	}
}
