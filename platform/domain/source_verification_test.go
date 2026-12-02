package domain

import "testing"

func TestSourceVerificationFreshness(t *testing.T) {
	current := SourceVerificationState{ConnectionID: "pc", ConnectionRevision: 2, RoutingRevision: 3}
	for _, tc := range []struct {
		name             string
		expected         *SourceVerificationState
		current          SourceVerificationState
		enabled, allowed bool
	}{
		{"legacy callers", nil, SourceVerificationState{}, true, true},
		{"explicit requires evidence", nil, current, true, false},
		{"matching", &current, current, true, true},
		{"disabled", &current, current, false, false},
		{"configuration changed", &SourceVerificationState{ConnectionID: "pc", ConnectionRevision: 1, RoutingRevision: 3}, current, true, false},
		{"route changed away and back", &SourceVerificationState{ConnectionID: "pc", ConnectionRevision: 2, RoutingRevision: 1}, current, true, false},
		{"cleared route still requires evidence", nil, SourceVerificationState{RoutingRevision: 4}, true, false},
		{"explicit cannot fall back", &current, SourceVerificationState{RoutingRevision: 4}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckSourceVerification(tc.expected, tc.current, tc.enabled)
			if (err == nil) != tc.allowed {
				t.Fatalf("allowed=%v error=%v", tc.allowed, err)
			}
		})
	}
}
