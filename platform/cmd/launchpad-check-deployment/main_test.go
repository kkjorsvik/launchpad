package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestIndependentChecks(t *testing.T) {
	failure := errors.New("sensitive connection details")
	for _, tc := range []struct {
		name         string
		a, k         error
		wantA, wantK string
	}{
		{"persisted outcomes", nil, nil, "denied", "mismatch"},
		{"first fails", failure, nil, "check_failed", "mismatch"},
		{"second fails", nil, failure, "denied", "check_failed"},
		{"both fail", failure, failure, "check_failed", "check_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			var ids []domain.ObservationID
			ok := run("obs_test", &buf, func(id domain.ObservationID) (domain.ArgoCheck, error) {
				ids = append(ids, id)
				return domain.ArgoCheck{Result: "denied"}, tc.a
			}, func(id domain.ObservationID) (domain.RuntimeCheck, error) {
				ids = append(ids, id)
				return domain.RuntimeCheck{Result: "mismatch"}, tc.k
			}, true)
			if len(ids) != 2 || ids[0] != "obs_test" || ids[1] != ids[0] || ok != (tc.a == nil && tc.k == nil) {
				t.Fatal(ids, ok)
			}
			s := buf.String()
			if !strings.Contains(s, `"baseline_observation_id":"obs_test"`) || strings.Contains(s, "sensitive") || !strings.Contains(s, tc.wantA) || !strings.Contains(s, tc.wantK) {
				t.Fatal(s)
			}
		})
	}
}
