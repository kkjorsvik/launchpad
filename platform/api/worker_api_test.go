package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

var workerRoutes = []struct{ name, method, path, body string }{
	{"claim", "POST", "/internal/v1/jobs/claim", `{"worker_id":"w1"}`},
	{"heartbeat", "POST", "/internal/v1/jobs/job-1/heartbeat", `{"worker_id":"w1","lease_token":"tok"}`},
	{"complete", "POST", "/internal/v1/jobs/job-1/complete", `{"worker_id":"w1","lease_token":"tok","outcome":"failed","outcome_code":"x"}`},
}

func workerReq(path, body, token string) req {
	r := req{method: "POST", path: path, body: body, header: map[string]string{}}
	if token != "" {
		r.header["Authorization"] = token
	}
	return r
}

func TestWorkerRoutesRequireTheWorkerCredential(t *testing.T) {
	credentials := map[string]string{
		"missing":             "",
		"wrong token":         "Bearer " + strings.Repeat("x", len(workerToken)),
		"prefix of token":     "Bearer " + workerToken[:len(workerToken)-1],
		"token with suffix":   "Bearer " + workerToken + "x",
		"basic scheme":        "Basic " + workerToken,
		"bare token":          workerToken,
		"extra parts":         "Bearer " + workerToken + " extra",
		"empty bearer":        "Bearer ",
		"human credential":    "Bearer user:" + string(userAdmin),
		"human admin session": "Bearer user:u-admin",
	}
	for _, route := range workerRoutes {
		for name, credential := range credentials {
			f := newFixture(t)
			response := f.do(workerReq(route.path, route.body, credential))
			if response.Code != http.StatusUnauthorized {
				t.Errorf("%s with %s credential: status %d", route.name, name, response.Code)
			}
			mustContain(t, bodyString(response), "worker_authentication_required")
			if calls := f.repo.allCalls(); len(calls) != 0 {
				t.Errorf("%s with %s credential reached storage: %+v", route.name, name, calls)
			}
		}
	}
}

func TestWorkerCredentialInAQueryStringOrCookieIsIgnored(t *testing.T) {
	f := newFixture(t)
	response := serve(f.handler, req{method: "POST", path: "/internal/v1/jobs/claim?token=" + workerToken, body: `{"worker_id":"w1"}`,
		header: map[string]string{"Cookie": "token=" + workerToken, "X-Worker-Token": workerToken}})
	if response.Code != http.StatusUnauthorized || len(f.repo.allCalls()) != 0 {
		t.Errorf("status %d, calls %+v", response.Code, f.repo.allCalls())
	}
}

func TestWorkerAndHumanCredentialsAreSeparate(t *testing.T) {
	f := newFixture(t)
	for _, route := range []struct{ method, path, body string }{
		{"GET", "/v1/services", ""},
		{"GET", "/v1/users", ""},
		{"POST", "/v1/teams", `{"slug":"x","name":"X"}`},
		{"GET", "/v1/deployment-requests/req-prod/approval-status", ""},
	} {
		response := f.do(req{method: route.method, path: route.path, body: route.body, header: map[string]string{"Authorization": "Bearer " + workerToken}})
		if response.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with the worker token: %d", route.method, route.path, response.Code)
		}
	}
	if f.repo.loadCount() != 0 || len(f.repo.allCalls()) != 0 {
		t.Errorf("worker token reached storage: %+v", f.repo.allCalls())
	}
}

func TestWorkerRoutesAreAbsentWithoutAWorkerAuthenticator(t *testing.T) {
	if _, err := NewHandlerWithWorker(testOrg, newFakeRepo(), fakeAuthenticator{}, nil); err == nil {
		t.Error("a nil worker authenticator was accepted")
	}
	if _, err := NewHandlerWithWorkerAndSourceControl(testOrg, newFakeRepo(), fakeAuthenticator{}, nil, nil); err == nil {
		t.Error("a nil worker authenticator was accepted")
	}
	handler, err := NewHandler(testOrg, newFakeRepo(), fakeAuthenticator{})
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range workerRoutes {
		response := serve(handler, req{method: route.method, path: route.path, body: route.body, header: map[string]string{"Authorization": "Bearer " + workerToken}})
		if response.Code != http.StatusNotFound {
			t.Errorf("%s: %d", route.name, response.Code)
		}
	}
}

func TestWorkerAuthenticatorRejectsWeakTokens(t *testing.T) {
	for _, token := range []string{"", "short", strings.Repeat("a", 31), "   " + strings.Repeat("a", 31) + "   "} {
		if _, err := NewStaticWorkerAuthenticator(token); err == nil {
			t.Errorf("token of %d bytes accepted", len(token))
		}
	}
	if _, err := NewStaticWorkerAuthenticator(strings.Repeat("a", 32)); err != nil {
		t.Error(err)
	}
	var nilAuth *StaticWorkerAuthenticator
	if err := nilAuth.AuthenticateWorker(nil, nil); err == nil {
		t.Error("nil authenticator authenticated")
	}
	handler := RequireWorkerAuthentication(nil, http.NotFoundHandler())
	if response := serve(handler, req{method: "GET", path: "/"}); response.Code != http.StatusServiceUnavailable {
		t.Errorf("nil authenticator: %d", response.Code)
	}
}

func TestWorkerRequestBodiesAreValidatedBeforeStorage(t *testing.T) {
	huge := `{"worker_id":"` + strings.Repeat("a", 20*1024) + `"}`
	bodies := map[string]string{
		"empty":            "",
		"not json":         "worker_id=w1",
		"truncated":        `{"worker_id":"w1"`,
		"array":            `[]`,
		"wrong type":       `{"worker_id":7}`,
		"unknown field":    `{"worker_id":"w1","lease_token":"t","outcome":"failed","admin":true}`,
		"trailing value":   `{"worker_id":"w1"} {"worker_id":"w2"}`,
		"trailing garbage": `{"worker_id":"w1"}x`,
		"oversized":        huge,
	}
	for _, route := range workerRoutes {
		for name, body := range bodies {
			f := newFixture(t)
			response := f.do(workerReq(route.path, body, "Bearer "+workerToken))
			if response.Code != http.StatusBadRequest {
				t.Errorf("%s with %s body: status %d (%s)", route.name, name, response.Code, bodyString(response))
			}
			if calls := f.repo.allCalls(); len(calls) != 0 {
				t.Errorf("%s with %s body reached storage: %+v", route.name, name, calls)
			}
		}
	}
}

func TestWorkerRoutesRejectUnexpectedMethods(t *testing.T) {
	for _, route := range workerRoutes {
		for _, method := range []string{"GET", "PUT", "PATCH", "DELETE", "OPTIONS"} {
			f := newFixture(t)
			response := f.do(req{method: method, path: route.path, body: route.body, header: map[string]string{"Authorization": "Bearer " + workerToken}})
			if response.Code == http.StatusOK || response.Code == http.StatusNoContent || len(f.repo.allCalls()) != 0 {
				t.Errorf("%s %s: status %d, calls %+v", method, route.path, response.Code, f.repo.allCalls())
			}
		}
	}
}

func TestWorkerClaimResponses(t *testing.T) {
	f := newFixture(t)
	token := "Bearer " + workerToken
	// Empty queue.
	response := f.do(workerReq("/internal/v1/jobs/claim", `{"worker_id":"w1"}`, token))
	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Errorf("empty queue: %d %q", response.Code, response.Body.String())
	}
	// A lease is returned with the immutable release identity and the lease token.
	f.repo.claim = func(workerID string) (domain.JobLease, error) {
		if workerID != "w1" {
			t.Errorf("worker ID = %q", workerID)
		}
		return domain.JobLease{
			Job:     domain.Job{ID: "job-1", AttemptCount: 1},
			Request: domain.DeploymentRequest{ID: "req-1", ServiceID: "svc-a", EnvironmentID: "env-dev", ReleaseID: "rel-1"},
			Release: domain.Release{SourceCommit: commit40, ImageDigest: digest,
				Sources: []domain.ReleaseSource{{ID: "rs-1", ServiceRepositoryID: "link-1", RepositoryID: "repo-1", RepositoryURL: "https://github.com/acme/app", SourcePath: ".", Commit: commit40}}},
			LeaseToken: "lease-secret", LeaseExpiresAt: epoch.Add(time.Minute),
		}, nil
	}
	response = f.do(workerReq("/internal/v1/jobs/claim", `{"worker_id":"w1"}`, token))
	if response.Code != http.StatusOK {
		t.Fatalf("claim: %d %s", response.Code, bodyString(response))
	}
	var claimed map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &claimed); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "request_id", "attempt", "lease_token", "lease_expires_at", "service_id", "environment_id", "release_id", "source_commit", "sources", "image_digest"} {
		if _, ok := claimed[key]; !ok {
			t.Errorf("claim response lacks %q: %v", key, claimed)
		}
	}
	// Nothing about the requester, approver or other users is exposed to workers.
	for key := range claimed {
		if strings.Contains(key, "requested_by") || strings.Contains(key, "approv") || strings.Contains(key, "email") {
			t.Errorf("claim response exposes %q", key)
		}
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("claim response is cacheable: %q", response.Header().Get("Cache-Control"))
	}
}

func TestWorkerErrorMapping(t *testing.T) {
	token := "Bearer " + workerToken
	cases := []struct {
		name   string
		route  int
		err    error
		status int
		code   string
	}{
		{"claim invalid worker", 0, domain.ErrInvalidWorkerID, 400, "invalid_worker_request"},
		{"claim internal failure", 0, domainError(secretFailure), 500, "internal_error"},
		{"heartbeat lease lost", 1, domain.ErrJobLeaseLost, 409, "job_lease_lost"},
		{"heartbeat unknown job", 1, domain.ErrNotFound, 404, "not_found"},
		{"heartbeat invalid worker", 1, domain.ErrInvalidWorkerID, 400, "invalid_worker_request"},
		{"heartbeat internal failure", 1, domainError(secretFailure), 500, "internal_error"},
		{"complete lease lost", 2, domain.ErrJobLeaseLost, 409, "job_lease_lost"},
		{"complete unknown job", 2, domain.ErrNotFound, 404, "not_found"},
		{"complete invalid outcome", 2, domain.ErrInvalidJobOutcome, 400, "invalid_worker_request"},
		{"complete internal failure", 2, domainError(secretFailure), 500, "internal_error"},
	}
	for _, test := range cases {
		f := newFixture(t)
		f.repo.failWith = test.err
		route := workerRoutes[test.route]
		response := f.do(workerReq(route.path, route.body, token))
		if response.Code != test.status || !strings.Contains(bodyString(response), test.code) {
			t.Errorf("%s: %d %s", test.name, response.Code, bodyString(response))
		}
		for _, secret := range []string{"hunter2", "10.9.8.7", "lease", "tok"} {
			if strings.Contains(strings.ToLower(bodyString(response)), secret) && secret != "lease" {
				t.Errorf("%s: response leaks %q: %s", test.name, secret, bodyString(response))
			}
		}
	}
}

func TestWorkerJobIdentifiersAreDataOnly(t *testing.T) {
	f := newFixture(t)
	token := "Bearer " + workerToken
	for _, id := range []string{"job-1", "..%2F..%2Fadmin", "job%20with%20space", "%27%3B%20DROP%20TABLE%20jobs%3B--", strings.Repeat("a", 300)} {
		response := f.do(workerReq("/internal/v1/jobs/"+id+"/heartbeat", `{"worker_id":"w1","lease_token":"tok"}`, token))
		if response.Code != http.StatusOK && response.Code != http.StatusNotFound && response.Code != http.StatusBadRequest {
			t.Errorf("job %q: %d", id, response.Code)
		}
	}
	// Whatever the identifier is, it reaches storage only as the job ID argument.
	for _, c := range f.repo.allCalls() {
		if c.Method != "HeartbeatDeploymentJob" || c.Org != testOrg {
			t.Errorf("unexpected call %+v", c)
		}
	}
	// A path that does not name a job is routed nowhere.
	for _, path := range []string{"/internal/v1/jobs//heartbeat", "/internal/v1/jobs/heartbeat", "/internal/v1/jobs/job-1/heartbeat/extra", "/internal/v1/jobs/job-1/cancel"} {
		before := len(f.repo.allCalls())
		response := f.do(workerReq(path, `{"worker_id":"w1","lease_token":"tok"}`, token))
		if response.Code == http.StatusOK || len(f.repo.allCalls()) != before {
			t.Errorf("%s: %d", path, response.Code)
		}
	}
}

// The HTTP layer rejects completion outcomes outside the closed set before
// storage sees them.
func TestWorkerCompletionOutcomes(t *testing.T) {
	token := "Bearer " + workerToken
	for _, outcome := range []string{"succeeded", "retry", "failed"} {
		f := newFixture(t)
		response := f.do(workerReq("/internal/v1/jobs/job-1/complete", `{"worker_id":"w1","lease_token":"tok","outcome":"`+outcome+`","outcome_code":"x"}`, token))
		if response.Code != http.StatusOK {
			t.Errorf("%s: %d %s", outcome, response.Code, bodyString(response))
		}
		if len(f.repo.mutations()) != 1 {
			t.Errorf("%s: expected exactly one completion, got %+v", outcome, f.repo.mutations())
		}
	}
	for _, outcome := range []string{"", "cancelled", "running", "SUCCEEDED", "success", "queued", "retry_wait", "failed ", "succeeded\n", "x"} {
		f := newFixture(t)
		response := f.do(workerReq("/internal/v1/jobs/job-1/complete", `{"worker_id":"w1","lease_token":"tok","outcome":`+jsonString(outcome)+`,"outcome_code":"x"}`, token))
		if response.Code != http.StatusBadRequest {
			t.Errorf("outcome %q: status %d", outcome, response.Code)
		}
		if len(f.repo.mutations()) != 0 {
			t.Errorf("outcome %q reached storage", outcome)
		}
	}
}

func jsonString(s string) string {
	encoded, _ := json.Marshal(s)
	return string(encoded)
}
