//go:build integration

package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

type machineReleaseVerifier struct {
	calls  int
	err    error
	during func()
}

func (v *machineReleaseVerifier) VerifyRepository(context.Context, string, string) (sourcecontrol.RepositoryVerification, error) {
	return sourcecontrol.RepositoryVerification{}, sourcecontrol.ErrNotConfigured
}
func (v *machineReleaseVerifier) VerifyCommit(_ context.Context, url, commit string) error {
	v.calls++
	if url != "https://github.com/example/catalog" || len(commit) != 40 {
		return sourcecontrol.ErrCommitUnavailable
	}
	if v.during != nil {
		v.during()
	}
	return v.err
}

func TestMachineReleaseHTTP(t *testing.T) {
	f := newLifecycleFixture(t)
	s, ctx, org := f.store, f.ctx, f.organization
	m, err := s.CreateMachineIdentity(ctx, f.admin.ID, org, "build reporter")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.RegisterMachineSource(ctx, f.admin.ID, org, m.ID, domain.MachineSource{System: "ci", Instance: "example"}); err != nil {
		t.Fatal(err)
	}
	g, err := s.CreateMachineGrant(ctx, f.admin.ID, org, m.ID, domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: f.service.ID})
	if err != nil {
		t.Fatal(err)
	}
	reportGrant, err := s.CreateMachineGrant(ctx, f.admin.ID, org, m.ID, domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID})
	if err != nil {
		t.Fatal(err)
	}
	c, token, err := s.IssueMachineCredential(ctx, f.admin.ID, org, m.ID, []domain.MachineGrantID{g.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_, reportToken, err := s.IssueMachineCredential(ctx, f.admin.ID, org, m.ID, []domain.MachineGrantID{reportGrant.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	verifier := &machineReleaseVerifier{}
	auth := machineHTTPHumanAuth{admin: f.admin.ID, member: f.requester.ID}
	handler, err := api.NewHandlerWithSourceControl(org, s, auth, verifier)
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/machine/services/" + string(f.service.ID) + "/releases"
	humanPath := "/v1/services/" + string(f.service.ID) + "/releases"
	request := func(h http.Handler, method, path, credential, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+credential)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), token) || strings.Contains(w.Body.String(), reportToken) {
			t.Fatalf("%s %s status=%d want=%d", method, path, w.Code, want)
		}
		return w
	}
	body := func(digit string, typed bool) string {
		source := fmt.Sprintf(`"sources":[{"service_repository_id":%q,"commit":%q}]`, f.link.ID, strings.Repeat("a", 40))
		digest := "sha256:" + strings.Repeat(digit, 64)
		if !typed {
			return fmt.Sprintf(`{%s,"image_digest":%q}`, source, digest)
		}
		return fmt.Sprintf(`{%s,"artifacts":[{"name":"app","type":"oci-image","digest":%q,"media_type":"application/vnd.oci.image.manifest.v1+json","locator":{"registry":"registry.example.com","repository":"team/app"}},{"name":"site","type":"static-bundle","digest":"sha256:%s","media_type":"application/zip","locator":{"bucket":"test-bucket","key":"site.zip","version_id":"v1"}}]}`, source, digest, strings.Repeat("d", 64))
	}
	request(handler, "POST", path, "synthetic-admin", body("c", true), 401)
	request(handler, "POST", humanPath, token, body("c", true), 401)
	request(handler, "POST", path, reportToken, body("c", true), 403)
	other, err := s.CreateService(ctx, f.admin.ID, org, f.team.ID, nil, nil, "other", "Other")
	if err != nil {
		t.Fatal(err)
	}
	request(handler, "POST", "/v1/machine/services/"+string(other.ID)+"/releases", token, body("c", true), 403)
	foreign, err := api.NewHandlerWithSourceControl("org_other", s, auth, verifier)
	if err != nil {
		t.Fatal(err)
	}
	request(foreign, "POST", path, token, body("c", true), 401)
	if verifier.calls != 0 {
		t.Fatal("unauthorized verification")
	}
	request(handler, "POST", path, token, `{"source_commit":"`+strings.Repeat("a", 40)+`","image_digest":"sha256:`+strings.Repeat("c", 64)+`"}`, 400)
	request(handler, "POST", path, token, strings.Replace(body("c", true), string(f.link.ID), "foreign-link", 1), 400)
	request(handler, "POST", path, token, strings.Repeat(" ", 128*1024+1), 400)
	verifier.err = sourcecontrol.ErrCommitUnavailable
	request(handler, "POST", path, token, body("c", true), 422)
	verifier.err = nil
	verifier.during = func() {
		if err := s.SetServiceRepositoryConnection(ctx, f.admin.ID, org, f.service.ID, f.link.ID, ""); err != nil {
			t.Fatal(err)
		}
	}
	request(handler, "POST", path, token, body("c", true), 409)
	verifier.during = nil
	w := request(handler, "POST", path, token, body("c", true), 201)
	var response struct {
		ID         domain.ReleaseID
		CreatedBy  string                     `json:"created_by"`
		Machine    domain.MachineIdentityID   `json:"created_by_machine_id"`
		Credential domain.MachineCredentialID `json:"created_by_credential_id"`
		Artifacts  []json.RawMessage
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.ID == "" || response.CreatedBy != "" || response.Machine != m.ID || response.Credential != c.ID || len(response.Artifacts) != 2 {
		t.Fatal("invalid machine attribution/response", err)
	}
	r, err := s.LoadRelease(ctx, response.ID)
	if err != nil || r.CreatedBy != "" || r.CreatedByMachineID == nil || *r.CreatedByMachineID != m.ID || len(r.Artifacts) != 2 || len(r.Sources) != 1 || r.Sources[0].RepositoryURL != f.link.Repository.CanonicalURL {
		t.Fatal("invalid persisted release", err)
	}
	var audits int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE organization_id=$1 AND target_id=$2 AND action='release.create' AND actor_id IS NULL AND machine_actor_id=$3 AND machine_credential_actor_id=$4`, org, r.ID, m.ID, c.ID).Scan(&audits); err != nil || audits != 1 {
		t.Fatal("missing machine audit", err)
	}
	request(handler, "POST", path, token, body("c", true), 409)
	request(handler, "POST", path, token, body("e", false), 201)
	var staticInput map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body("c", true)), &staticInput); err != nil {
		t.Fatal(err)
	}
	var typedArtifacts []json.RawMessage
	if err := json.Unmarshal(staticInput["artifacts"], &typedArtifacts); err != nil {
		t.Fatal(err)
	}
	staticInput["artifacts"], _ = json.Marshal(typedArtifacts[1:])
	staticBody, _ := json.Marshal(staticInput)
	request(handler, "POST", path, token, string(staticBody), 201)
	// A retry using the same image but a different credential cannot create a
	// second record. It also cannot change the first creator's attribution.
	rotated, rotatedToken, err := s.RotateMachineCredential(ctx, f.admin.ID, org, m.ID, c.ID, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	request(handler, "POST", path, token, body("c", true), 401)
	token, c = rotatedToken, rotated
	request(handler, "POST", path, token, body("c", true), 409)

	request(handler, "GET", humanPath, token, "", 401)
	request(handler, "GET", humanPath, "synthetic-admin", "", 200)
	request(handler, "POST", humanPath, "synthetic-admin", body("f", false), 201)
	if _, err := s.pool.Exec(ctx, `UPDATE releases SET created_by_machine_id=NULL WHERE id=$1`, r.ID); err == nil {
		t.Fatal("attribution mutated")
	}
	if _, err := s.pool.Exec(ctx, `CREATE FUNCTION fail_machine_release_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='release.create' AND NEW.machine_actor_id IS NOT NULL THEN RAISE EXCEPTION 'audit test'; END IF; RETURN NEW; END; $$; CREATE TRIGGER fail_machine_release_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_machine_release_audit()`); err != nil {
		t.Fatal(err)
	}
	request(handler, "POST", path, token, body("9", false), 500)
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM releases WHERE organization_id=$1 AND image_digest=$2`, org, "sha256:"+strings.Repeat("9", 64)).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed audit committed", err)
	}
	if _, err := s.pool.Exec(ctx, `DROP TRIGGER fail_machine_release_audit ON audit_events`); err != nil {
		t.Fatal(err)
	}
	expiring, expiresToken, err := s.IssueMachineCredential(ctx, f.admin.ID, org, m.ID, []domain.MachineGrantID{g.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	verifier.during = func() {
		if _, err := s.pool.Exec(ctx, `UPDATE machine_credentials SET created_at=clock_timestamp()-interval '2 hours',expires_at=clock_timestamp()-interval '1 hour' WHERE id=$1`, expiring.ID); err != nil {
			t.Fatal(err)
		}
	}
	request(handler, "POST", path, expiresToken, body("9", false), 403)
	verifier.during = nil
	request(handler, "POST", path, expiresToken, body("9", false), 401)
	// Revoke after successful authentication and verification, before writer.
	verifier.during = func() {
		if _, err := s.RevokeMachineCredential(ctx, f.admin.ID, org, m.ID, c.ID); err != nil {
			t.Fatal(err)
		}
	}
	request(handler, "POST", path, token, body("9", false), 403)
	verifier.during = nil
	request(handler, "POST", path, token, body("9", false), 401)
	_, fresh, err := s.IssueMachineCredential(ctx, f.admin.ID, org, m.ID, []domain.MachineGrantID{g.ID, reportGrant.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	verifier.during = func() {
		if _, err := s.RevokeMachineGrant(ctx, f.admin.ID, org, m.ID, g.ID); err != nil {
			t.Fatal(err)
		}
	}
	request(handler, "POST", path, fresh, body("9", false), 403)
	verifier.during = nil
	// Another live grant permits authentication, not release creation.
	request(handler, "POST", path, fresh, body("9", false), 403)
	if _, err := s.DisableMachineIdentity(ctx, f.admin.ID, org, m.ID); err != nil {
		t.Fatal(err)
	}
	request(handler, "POST", path, fresh, body("9", false), 401)
}
