package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

func TestDeploymentRequestInputValidation(t *testing.T) {
	cases := map[string]struct {
		body    string
		headers map[string]string
	}{
		"no idempotency key":    {`{"environment_id":"env-dev","release_id":"rel-1"}`, nil},
		"blank idempotency key": {`{"environment_id":"env-dev","release_id":"rel-1"}`, map[string]string{"Idempotency-Key": "   "}},
		"oversized key":         {`{"environment_id":"env-dev","release_id":"rel-1"}`, map[string]string{"Idempotency-Key": strings.Repeat("k", 129)}},
		"missing environment":   {`{"release_id":"rel-1"}`, idempotency},
		"missing release":       {`{"environment_id":"env-dev"}`, idempotency},
		"empty object":          {`{}`, idempotency},
	}
	for name, test := range cases {
		f := newFixture(t)
		response := f.do(req{method: "POST", path: "/v1/services/svc-a/deployment-requests", body: test.body, user: userDev, header: test.headers})
		if response.Code != http.StatusBadRequest || len(f.repo.mutations()) != 0 {
			t.Errorf("%s: status %d, mutations %+v", name, response.Code, f.repo.mutations())
		}
	}
}

// The idempotency key and ownership of the request come from the caller's
// authenticated session; replays are reported to the client.
func TestDeploymentRequestPassesTrustedIdentityAndKey(t *testing.T) {
	f := newFixture(t)
	response := f.do(req{method: "POST", path: "/v1/services/svc-a/deployment-requests", user: userDev,
		body: `{"environment_id":"env-dev","release_id":"rel-1"}`, header: map[string]string{"Idempotency-Key": "  abc-123  "}})
	if response.Code != http.StatusCreated {
		t.Fatalf("%d %s", response.Code, bodyString(response))
	}
	calls := f.repo.mutations()
	if len(calls) != 1 || calls[0].Actor != userDev || calls[0].Args[len(calls[0].Args)-1] != "abc-123" {
		t.Errorf("calls = %+v", calls)
	}
	var body struct {
		RequestedBy string `json:"requested_by"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.RequestedBy != string(userDev) {
		t.Errorf("response = %s", bodyString(response))
	}
}

// can_approve never tells a requester they may approve their own request when
// the environment requires a different approver, and never to users without the grant.
func TestCanApproveReflectsSeparationOfDuties(t *testing.T) {
	f := newFixture(t)
	f.repo.world.grants = append(f.repo.world.grants, domain.EnvironmentGrant{ID: "g-dev-approve", OrganizationID: testOrg, EnvironmentID: "env-prod",
		Principal: domain.GrantPrincipal{Kind: domain.GrantPrincipalUser, UserID: userDev}, Capability: domain.CapabilityApproveDeployment, GrantedBy: userAdmin, GrantedAt: epoch})
	f.repo.summaries = []domain.DeploymentRequestSummary{{
		Request:     domain.DeploymentRequest{ID: "req-prod", ServiceID: "svc-a", EnvironmentID: "env-prod", ReleaseID: "rel-1", RequestedBy: userDev, CreatedAt: epoch},
		Environment: domain.Environment{ID: "env-prod", ApprovalPolicy: domain.ApprovalRequiredByDifferentUser},
	}}
	canApprove := func(user domain.UserID) bool {
		response := f.do(req{method: "GET", path: "/v1/services/svc-a/deployment-requests", user: user})
		if response.Code != http.StatusOK {
			t.Fatalf("%s: %d", user, response.Code)
		}
		var items []struct {
			CanApprove bool   `json:"can_approve"`
			Status     string `json:"status"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &items); err != nil || len(items) != 1 {
			t.Fatalf("%s: %v %s", user, err, bodyString(response))
		}
		if items[0].Status != "awaiting_approval" {
			t.Errorf("%s: status %q", user, items[0].Status)
		}
		return items[0].CanApprove
	}
	if canApprove(userDev) {
		t.Error("the requester may approve their own request")
	}
	if canApprove(userOwner) || canApprove(userAdmin) {
		t.Error("users without the approve grant may approve")
	}
	f.repo.summaries[0].Request.RequestedBy = userOwner
	if !canApprove(userDev) {
		t.Error("a different user holding the grant cannot approve")
	}
}

func TestSourceControlFailuresAreMappedWithoutDetails(t *testing.T) {
	cases := map[string]struct {
		err    error
		status int
	}{
		"not configured":     {sourcecontrol.ErrNotConfigured, 503},
		"unsupported host":   {sourcecontrol.ErrUnsupportedRepository, 422},
		"repo unavailable":   {sourcecontrol.ErrRepositoryUnavailable, 422},
		"path unavailable":   {sourcecontrol.ErrSourcePathUnavailable, 422},
		"commit unavailable": {sourcecontrol.ErrCommitUnavailable, 422},
		"provider down":      {sourcecontrol.ErrProviderUnavailable, 502},
		"unclassified":       {domainError(secretFailure), 502},
	}
	for name, test := range cases {
		f := newFixture(t)
		f.scm.repositoryEr = test.err
		response := f.do(req{method: "POST", path: "/v1/services/svc-a/repositories/link-1/verify", user: userOwner})
		if response.Code != test.status {
			t.Errorf("%s: %d %s", name, response.Code, bodyString(response))
		}
		for _, secret := range []string{"hunter2", "10.9.8.7"} {
			if strings.Contains(bodyString(response), secret) {
				t.Errorf("%s: response leaks %q", name, secret)
			}
		}
		if len(f.repo.mutations()) != 0 {
			t.Errorf("%s: a failed verification was recorded", name)
		}
	}
	// Without a configured verifier, verification fails closed.
	handler, err := NewHandler(testOrg, newFakeRepo(), fakeAuthenticator{})
	if err != nil {
		t.Fatal(err)
	}
	response := serve(handler, req{method: "POST", path: "/v1/services/svc-a/repositories/link-1/verify", user: userOwner})
	if response.Code != http.StatusServiceUnavailable {
		t.Errorf("no verifier: %d", response.Code)
	}
	// A link that does not belong to the service cannot be verified through it.
	f := newFixture(t)
	response = f.do(req{method: "POST", path: "/v1/services/svc-a/repositories/link-of-another-service/verify", user: userOwner})
	if response.Code != http.StatusNotFound || f.scm.repoCalls != 0 {
		t.Errorf("foreign link: %d (verifier calls %d)", response.Code, f.scm.repoCalls)
	}
}
