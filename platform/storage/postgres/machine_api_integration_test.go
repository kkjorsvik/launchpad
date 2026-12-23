//go:build integration

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// Synthetic human auth for the real HTTP + PostgreSQL lifecycle test. The
// actual WorkOS and generic OIDC paths are covered by their local fixtures.
type machineHTTPHumanAuth struct{ admin, member domain.UserID }

func (a machineHTTPHumanAuth) Authenticate(_ context.Context, r *http.Request) (api.Principal, error) {
	switch r.Header.Get("Authorization") {
	case "Bearer synthetic-admin":
		return api.Principal{UserID: a.admin}, nil
	case "Bearer synthetic-member":
		return api.Principal{UserID: a.member}, nil
	default:
		return api.Principal{}, api.ErrUnauthenticated
	}
}

func TestMachineHTTPPersistenceLifecycle(t *testing.T) {
	f := newLifecycleFixture(t)
	s := f.store
	ctx := f.ctx
	org := f.organization
	auth := machineHTTPHumanAuth{admin: f.admin.ID, member: f.requester.ID}
	worker, _ := api.NewStaticWorkerAuthenticator(strings.Repeat("w", 32))
	handler, err := api.NewHandlerWithWorker(org, s, auth, worker)
	if err != nil {
		t.Fatal(err)
	}
	request := func(h http.Handler, method, path, token, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s status=%d want=%d", method, path, w.Code, want)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("response cacheable")
		}
		return w
	}
	admin := "synthetic-admin"
	base := "/v1/machine-identities"
	readID := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		var v struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.ID == "" {
			t.Fatal("missing response identity")
		}
		return v.ID
	}
	request(handler, "POST", base, "synthetic-member", `{"name":"CI"}`, 403)
	mid := domain.MachineIdentityID(readID(request(handler, "POST", base, admin, `{"name":"CI"}`, 201)))
	path := base + "/" + string(mid)
	request(handler, "GET", base, admin, "", 200)
	request(handler, "GET", path, admin, "", 200)
	request(handler, "PUT", path, admin, `{"name":"CI renamed"}`, 200)
	request(handler, "PUT", path+"/source", admin, `{"system":"github-actions","instance":"github.com"}`, 200)
	request(handler, "PUT", path+"/source", admin, `{"system":"ci","instance":"other"}`, 409)
	releaseBody := fmt.Sprintf(`{"capability":"release.register","service_id":%q}`, f.service.ID)
	gid := domain.MachineGrantID(readID(request(handler, "POST", path+"/grants", admin, releaseBody, 201)))
	request(handler, "POST", path+"/grants", admin, releaseBody, 409)
	request(handler, "POST", path+"/grants", admin, fmt.Sprintf(`{"capability":"deployment.request","service_id":%q,"environment_id":%q}`, f.service.ID, f.required.ID), 400)
	request(handler, "GET", path+"/grants", admin, "", 200)
	expires := time.Now().Add(time.Hour).Format(time.RFC3339Nano)
	issueBody := fmt.Sprintf(`{"grant_ids":[%q],"expires_at":%q}`, gid, expires)
	credentials := path + "/credentials"
	type issueResponse struct {
		Credential struct {
			ID       domain.MachineCredentialID `json:"id"`
			GrantIDs []domain.MachineGrantID    `json:"grant_ids"`
		} `json:"credential"`
		Secret string `json:"secret"`
	}
	issued := func(path, body string) issueResponse {
		t.Helper()
		w := request(handler, "POST", path, admin, body, 201)
		var data issueResponse
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || data.Secret == "" || data.Credential.ID == "" {
			t.Fatal("invalid issue response")
		}
		return data
	}
	first := issued(credentials, issueBody)
	cid := string(first.Credential.ID)
	// Foreign listener rejects before updating metadata; both identities belong
	// to separate organization scopes even when one human administers both.
	const foreign domain.OrganizationID = "org_foreign"
	if _, err := s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'foreign','Foreign','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('foreign-admin',$1,$2,'admin','active',now())`, foreign, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	foreignHandler, err := api.NewHandler(foreign, s, auth)
	if err != nil {
		t.Fatal(err)
	}
	request(foreignHandler, "GET", "/v1/machine/self", first.Secret, "", 401)
	request(foreignHandler, "GET", path, admin, "", 404)
	request(foreignHandler, "GET", credentials+"/"+cid, admin, "", 404)
	request(foreignHandler, "POST", credentials+"/"+cid+"/revoke", admin, "", 404)
	meta, err := s.GetMachineCredential(ctx, f.admin.ID, org, mid, first.Credential.ID)
	if err != nil || meta.LastUsedAt != nil {
		t.Fatal("foreign authentication updated last use")
	}
	noSecret := func(w *httptest.ResponseRecorder, secrets ...string) {
		t.Helper()
		for _, secret := range secrets {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatal("credential leaked")
			}
		}
		if strings.Contains(w.Body.String(), `"secret"`) || strings.Contains(w.Body.String(), `"verifier"`) {
			t.Fatal("credential field leaked")
		}
	}
	noSecret(request(handler, "GET", credentials, admin, "", 200), first.Secret)
	noSecret(request(handler, "GET", credentials+"/"+cid, admin, "", 200), first.Secret)
	noSecret(request(handler, "GET", "/v1/machine/self", first.Secret, "", 200), first.Secret)
	request(handler, "GET", base, first.Secret, "", 401)
	request(handler, "POST", "/internal/v1/jobs/claim", first.Secret, `{}`, 401)
	request(handler, "POST", "/v1/deployment-observations", first.Secret, `{}`, 422)
	request(handler, "GET", "/v1/machine/self", admin, "", 401)
	request(handler, "GET", "/v1/machine/self", strings.Repeat("w", 32), "", 401)
	reportBody := fmt.Sprintf(`{"capability":"deployment.observation.report","service_id":%q,"environment_id":%q}`, f.service.ID, f.required.ID)
	reportID := domain.MachineGrantID(readID(request(handler, "POST", path+"/grants", admin, reportBody, 201)))
	p, err := s.AuthenticateMachineCredentialForOrganization(ctx, org, first.Secret)
	if err != nil {
		t.Fatal(err)
	}
	releaseScope := domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: f.service.ID}
	reportScope := domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID}
	if err := s.CheckMachinePrincipalAuthorization(ctx, p, releaseScope); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckMachinePrincipalAuthorization(ctx, p, reportScope); !errors.Is(err, domain.ErrAccessDenied) {
		t.Fatal("existing credential scope expanded")
	}
	rotateBody := fmt.Sprintf(`{"expires_at":%q}`, expires)
	request(handler, "POST", credentials+"/"+cid+"/rotate", admin, fmt.Sprintf(`{"expires_at":%q,"grant_ids":[%q]}`, expires, reportID), 400)
	rotated := issued(credentials+"/"+cid+"/rotate", rotateBody)
	if rotated.Secret == first.Secret || len(rotated.Credential.GrantIDs) != 1 || rotated.Credential.GrantIDs[0] != gid {
		t.Fatal("rotation altered scope or reused secret")
	}
	request(handler, "GET", "/v1/machine/self", first.Secret, "", 401)
	noSecret(request(handler, "GET", "/v1/machine/self", rotated.Secret, "", 200), first.Secret, rotated.Secret)
	noSecret(request(handler, "GET", credentials, admin, "", 200), first.Secret, rotated.Secret)
	request(handler, "POST", path+"/grants/"+string(gid)+"/revoke", admin, "", 200)
	request(handler, "GET", "/v1/machine/self", rotated.Secret, "", 401)
	reportIssue := fmt.Sprintf(`{"grant_ids":[%q],"expires_at":%q}`, reportID, expires)
	third := issued(credentials, reportIssue)
	noSecret(request(handler, "POST", credentials+"/"+string(third.Credential.ID)+"/revoke", admin, "", 200), third.Secret)
	request(handler, "GET", "/v1/machine/self", third.Secret, "", 401)
	expired := issued(credentials, reportIssue)
	if _, err := s.pool.Exec(ctx, `UPDATE machine_credentials SET created_at=clock_timestamp()-interval '2 hours',expires_at=clock_timestamp()-interval '1 hour' WHERE id=$1`, expired.Credential.ID); err != nil {
		t.Fatal(err)
	}
	request(handler, "GET", "/v1/machine/self", expired.Secret, "", 401)
	last := issued(credentials, reportIssue)
	request(handler, "POST", path+"/disable", admin, "", 200)
	request(handler, "GET", "/v1/machine/self", last.Secret, "", 401)
	request(handler, "POST", credentials, admin, reportIssue, 409)
	request(handler, "POST", credentials+"/"+string(last.Credential.ID)+"/rotate", admin, rotateBody, 409)
	request(handler, "DELETE", path, admin, "", 404)
	noSecret(request(handler, "GET", credentials, admin, "", 200), first.Secret, rotated.Secret, third.Secret, expired.Secret, last.Secret)
	var audits string
	if err := s.pool.QueryRow(ctx, `SELECT string_agg(row_to_json(a)::text,'') FROM audit_events a WHERE organization_id=$1`, org).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{first.Secret, rotated.Secret, third.Secret, expired.Secret, last.Secret} {
		if strings.Contains(audits, secret) {
			t.Fatal("secret in audit")
		}
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1 AND target_kind='machine_credential' AND actor_kind='human' AND actor_id=$2`, org, f.admin.ID).Scan(&count); err != nil || count != 7 {
		t.Fatalf("credential audit count=%d err=%v", count, err)
	}
}

func policyClient(t *testing.T, f *lifecycleFixture, q domain.PolicyQuery, name string) (get func(string, string, int) string, read, report string, revoke func()) {
	t.Helper()
	s, ctx, org, admin := f.store, f.ctx, f.organization, f.admin.ID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	handler, err := api.NewHandler(org, s, machineHTTPHumanAuth{admin: admin})
	must(err)
	m, err := s.CreateMachineIdentity(ctx, admin, org, name)
	must(err)
	_, err = s.RegisterMachineSource(ctx, admin, org, m.ID, domain.MachineSource{System: "woodpecker", Instance: "ci.example"})
	must(err)
	issue := func(capability domain.MachineCapability) (domain.MachineGrantID, string) {
		g, err := s.CreateMachineGrant(ctx, admin, org, m.ID, domain.MachineScope{Capability: capability, ServiceID: q.Service, EnvironmentID: &q.Environment})
		must(err)
		_, token, err := s.IssueMachineCredential(ctx, admin, org, m.ID, []domain.MachineGrantID{g.ID}, time.Now().Add(time.Hour))
		must(err)
		return g.ID, token
	}
	_, report = issue(domain.MachineCapabilityReportDeployment)
	grant, read := issue(domain.MachineCapabilityReadPolicyDecision)
	get = func(token, path string, want int) string {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s got %d want %d", path, w.Code, want)
		}
		return w.Body.String()
	}

	return get, read, report, func() {
		_, err := s.RevokeMachineGrant(ctx, admin, org, m.ID, grant)
		must(err)
	}
}

// Compare both kinds of decision with the human history projection.
func testDecisionLookup(t *testing.T, f *lifecycleFixture, q domain.PolicyQuery, manual, scheduled domain.RecordedDecision) {
	t.Helper()
	get, read, report, revoke := policyClient(t, f, q, "policy CI")
	const route = "/v1/machine/policy-decisions?"
	pair := fmt.Sprintf("service_id=%s&environment_id=%s", q.Service, q.Environment)
	base := route + pair + "&decision_id="
	path := fmt.Sprint(base, manual.ID)
	get("", path, 401)
	get("bad", path, 401)
	for _, bad := range []string{route + pair, route + "decision_id=1", base + "0", base + "01", base + "latest", base + "9223372036854775808", path + "&decision_id=2", path + "&limit=1"} {
		get(read, bad, 400)
	}
	missing := get(read, base+"9223372036854775807", 404)
	if get(report, path, 404) != missing || get(read, strings.Replace(path, string(q.Service), "svc_other", 1), 404) != missing || get(read, strings.Replace(path, string(q.Environment), "env_other", 1), 404) != missing {
		t.Fatal("scope disclosure")
	}
	for _, d := range []domain.RecordedDecision{manual, scheduled} {
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(get(read, fmt.Sprint(base, d.ID), 200)) != string(b) {
			t.Fatal("lookup differs from history")
		}
	}
	revoke()
	get(read, path, 401)
}

func testPromotion(t *testing.T, f *lifecycleFixture, q domain.PolicyQuery, d PolicyEvaluation) func(string) {
	t.Helper()
	get, read, report, _ := policyClient(t, f, q, "staging advisory")
	digest := "sha256:" + strings.Repeat("c", 64)
	base := fmt.Sprintf("/v1/machine/promotion-advisory?service_id=%s&source_environment_id=%s&decision_id=%d&configuration_revision=1&digest=", q.Service, q.Environment, d.ID)
	path := base + digest
	get("", path, 401)
	missing := get(report, path, 404)
	for _, bad := range []string{strings.Replace(path, string(q.Service), "svc_other", 1), strings.Replace(path, string(q.Environment), "env_other", 1), strings.Replace(path, fmt.Sprintf("decision_id=%d", d.ID), "decision_id=999999", 1)} {
		if get(read, bad, 404) != missing {
			t.Fatal("scope disclosure")
		}
	}
	for _, bad := range []string{base, base + "latest", base + strings.ToUpper(digest), path + "&digest=" + digest, strings.Replace(path, "configuration_revision=1&", "", 1), strings.Replace(path, "revision=1", "revision=0", 1)} {
		get(read, bad, 400)
	}
	check := func(url, result, reason string) {
		t.Helper()
		var a domain.PromotionAdvisory
		if err := json.Unmarshal([]byte(get(read, url, 200)), &a); err != nil {
			t.Fatal(err)
		}
		if a.Result != result || a.Reason != reason || a.Decision.ID != d.ID || a.Decision.Verdict != "pass" || a.Decision.Baseline != d.Baseline || a.Decision.Kubernetes.EvidenceID != d.Kubernetes.EvidenceID {
			t.Fatal(a)
		}
	}
	check(path, "pass", "recorded_pass")
	check(base+"sha256:"+strings.Repeat("d", 64), "insufficient_evidence", "artifact_mismatch")
	check(strings.Replace(path, "revision=1", "revision=2", 1), "insufficient_evidence", "configuration_changed")
	// Change only the isolated evidence payload, keeping its row ID and timestamp.
	setDigest := func(value string) {
		_, err := f.store.pool.Exec(f.ctx, `UPDATE runtime_checks SET evidence=jsonb_set(evidence,'{expected_digest}',to_jsonb($2::text)) WHERE id=$1`, d.Kubernetes.EvidenceID, value)
		if err != nil {
			t.Fatal(err)
		}
	}
	setDigest("sha256:" + strings.Repeat("e", 64))
	check(path, "insufficient_evidence", "runtime_digest_mismatch")
	setDigest(digest)
	return func(reason string) { check(path, "insufficient_evidence", reason) }
}
