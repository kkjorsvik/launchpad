package postgres

import (
	"testing"
	"time"
)

func TestPolicyFreshness(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		sample          string
		age             time.Duration
		reason, outcome string
	}{
		{"confirmed", 0, "confirmed", "pass"},
		{"confirmed", 30*time.Minute - time.Microsecond, "confirmed", "pass"},
		{"confirmed", 30 * time.Minute, "stale", "insufficient_evidence"},
		{"mismatch", 30 * time.Minute, "stale", "insufficient_evidence"},
		{"mismatch", -time.Microsecond, "future_timestamp", "insufficient_evidence"},
		{"mismatch", 0, "mismatch", "fail"},
		{"denied", 0, "unavailable", "insufficient_evidence"},
		{"rollout", 0, "pending", "insufficient_evidence"},
		{"pending", 0, "pending", "insufficient_evidence"},
		{"ambiguous", 0, "inconclusive", "insufficient_evidence"},
	} {
		at := now.Add(-tc.age)
		r := PolicyRule{Sample: tc.sample, EvidenceID: 1, CheckedAt: &at}
		evaluateRule(&r, now, DefaultFreshness, "eligible", true)
		if r.Reason != tc.reason || r.Outcome != tc.outcome {
			t.Errorf("%+v: %+v", tc, r)
		}
	}
	missing := PolicyRule{EvidenceID: 1, Sample: "confirmed"}
	evaluateRule(&missing, now, DefaultFreshness, "eligible", true)
	if missing.Reason != "missing_timestamp" {
		t.Fatal(missing)
	}
	var unchecked PolicyRule
	evaluateRule(&unchecked, now, DefaultFreshness, "eligible", false)
	fail := PolicyRule{Outcome: "fail"}
	if unchecked.Reason != "unchecked" || verdict(fail, unchecked) != "fail" || verdict(unchecked, fail) != "fail" {
		t.Fatal(unchecked)
	}
}

func TestConfiguredBoundary(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, threshold := range []time.Duration{2 * time.Minute, 17 * time.Minute} {
		for _, sample := range []string{"confirmed", "mismatch"} {
			checked := now.Add(-threshold)
			rule := PolicyRule{Sample: sample, EvidenceID: 1, CheckedAt: &checked}
			evaluateRule(&rule, now, threshold, "eligible", true)
			if rule.Reason != "stale" || rule.Outcome != "insufficient_evidence" {
				t.Fatal(rule)
			}
			checked = checked.Add(time.Microsecond)
			evaluateRule(&rule, now, threshold, "eligible", true)
			if rule.Reason != sample {
				t.Fatal(rule)
			}
		}
	}
}

func TestAdvisoryAge(t *testing.T) {
	now := time.Now()
	if advisoryAge(PolicyRule{}, 60, now) != "missing_evidence" {
		t.Fatal("missing")
	}
	for _, tc := range []struct {
		age  time.Duration
		want string
	}{
		{-time.Second, "future_evidence"}, {time.Minute - time.Microsecond, ""}, {time.Minute, "stale"}, {time.Hour, "stale"},
	} {
		at := now.Add(-tc.age)
		if got := advisoryAge(PolicyRule{EvidenceID: 1, CheckedAt: &at}, 60, now); got != tc.want {
			t.Fatal(tc, got)
		}
	}
}
