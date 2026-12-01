package api

import (
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestValidServiceEnvironmentIDs(t *testing.T) {
	tests := []struct {
		name string
		ids  []domain.EnvironmentID
		want bool
	}{
		{name: "no selected environments is allowed", ids: nil, want: true},
		{name: "distinct environments are allowed", ids: []domain.EnvironmentID{"env-dev", "env-prod"}, want: true},
		{name: "empty ID is rejected", ids: []domain.EnvironmentID{"env-dev", ""}, want: false},
		{name: "duplicate ID is rejected", ids: []domain.EnvironmentID{"env-dev", "env-dev"}, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := validServiceEnvironmentIDs(test.ids); got != test.want {
				t.Fatalf("validServiceEnvironmentIDs(%v) = %t, want %t", test.ids, got, test.want)
			}
		})
	}
}
