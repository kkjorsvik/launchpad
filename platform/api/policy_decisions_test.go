package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type policyRateRepo struct {
	*fakeRepo
	*testMachineAuthenticator
	decision domain.RecordedDecision
}

func (r *policyRateRepo) MachinePolicyDecision(_ context.Context, p domain.MachinePrincipal, service domain.ServiceID, env domain.EnvironmentID, id int64) (domain.RecordedDecision, error) {
	if p != r.principal || service != "svc-a" || env != "env-stage" || id != r.decision.ID {
		return domain.RecordedDecision{}, domain.ErrNotFound
	}
	return r.decision, nil
}

func (r *policyRateRepo) PromotionAdvice(ctx context.Context, p domain.MachinePrincipal, q domain.PromotionQuery) (domain.PromotionAdvisory, error) {
	d, err := r.MachinePolicyDecision(ctx, p, q.Service, q.Source, q.DecisionID)
	return domain.PromotionAdvisory{Result: d.Verdict, Reason: "recorded_pass", Decision: d}, err
}

func TestMachinePolicyRateLimitIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		id, token := generatedMachineToken(t)
		p := domain.MachinePrincipal{OrganizationID: testOrg, MachineIdentityID: "machine-1", CredentialID: id, AuthenticationMethod: domain.MachineAuthenticationCredential, Source: domain.MachineSource{System: "ci", Instance: "test"}}
		repo := &policyRateRepo{
			fakeRepo:                 newFakeRepo(),
			testMachineAuthenticator: &testMachineAuthenticator{principal: p},
			decision:                 domain.RecordedDecision{PolicyEvaluation: domain.PolicyEvaluation{ID: 42, Verdict: "pass", Baseline: 7}},
		}
		h, err := NewHandler(testOrg, repo, fakeAuthenticator{})
		if err != nil {
			t.Fatal(err)
		}
		get := func(path string, want int) *httptest.ResponseRecorder {
			t.Helper()
			req := httptest.NewRequest("GET", path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != want {
				t.Fatalf("GET %s returned %d, want %d", req.URL.Path, w.Code, want)
			}
			return w
		}
		advisory := "/v1/machine/promotion-advisory?service_id=svc-a&source_environment_id=env-stage&decision_id=42&configuration_revision=1&digest=sha256:" + strings.Repeat("a", 64)
		for range 60 {
			get(advisory, 200)
		}
		if retry := get(advisory, 429).Header().Get("Retry-After"); retry != "60" {
			t.Fatalf("Retry-After = %q, want 60", retry)
		}
		w := get("/v1/machine/policy-decisions?service_id=svc-a&environment_id=env-stage&decision_id=42", 200)
		var got domain.RecordedDecision
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got != repo.decision {
			t.Fatalf("unexpected decision: %+v", got)
		}
	})
}
