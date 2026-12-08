//go:build integration

package postgres

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestObservationHTTPReportingAndReads(t *testing.T) {
	f := newLifecycleFixture(t)
	s, ctx, org := f.store, f.ctx, f.organization
	m, err := s.CreateMachineIdentity(ctx, f.admin.ID, org, "pipeline reporter")
	if err != nil {
		t.Fatal(err)
	}
	source := domain.MachineSource{System: "github-actions", Instance: "github.com"}
	if _, err = s.RegisterMachineSource(ctx, f.admin.ID, org, m.ID, source); err != nil {
		t.Fatal(err)
	}
	g, err := s.CreateMachineGrant(ctx, f.admin.ID, org, m.ID, domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID})
	if err != nil {
		t.Fatal(err)
	}
	c, token, err := s.IssueMachineCredential(ctx, f.admin.ID, org, m.ID, []domain.MachineGrantID{g.ID}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	auth := machineHTTPHumanAuth{admin: f.admin.ID, member: f.requester.ID}
	handler, err := api.NewHandler(org, s, auth)
	if err != nil {
		t.Fatal(err)
	}
	base := "/v1/deployment-observations"
	req := func(handler http.Handler, method, path, token, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s status=%d want=%d body=%s", method, path, w.Code, status, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable response")
		}
		return w
	}
	at := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	locator, _ := json.Marshal(bindingSettings().Locator)
	event := fmt.Sprintf(`{"event_id":"finished","sequence":2,"kind":"finished","occurred_at":%q,"data":{"result":"succeeded","destination_effect":"changed"}}`, at)
	start := fmt.Sprintf(`{"event_id":"start","sequence":1,"kind":"started","occurred_at":%q,"data":{}}`, at)
	report := func(run, env, events string) string {
		return fmt.Sprintf(`{"schema":1,"source":{"system":"github-actions","instance":"github.com"},"run":{"id":%q,"attempt":1},"kind":"deploy","target":{"service":{"slug":"catalog"},"environment":{"slug":%q}},"release":{"artifacts":[{"name":"image","type":"oci-image","digest":%q}],"sources":[{"repository_url":%q,"commit":%q}]},"destination":{"type":"aws-ecs","locator":%s},"events":[%s]}`, run, env, f.release.ImageDigest, f.link.Repository.CanonicalURL, f.release.SourceCommit, locator, events)
	}
	body := report("run-a", "required", event)
	binding, err := s.CreateDestinationBinding(ctx, f.admin.ID, org, f.service.ID, f.required.ID, bindingSettings())
	if err != nil {
		t.Fatal(err)
	}
	withBinding := func(raw string) string {
		return strings.Replace(raw, `"events":`, fmt.Sprintf(`"binding":{"id":%q,"revision":1},"events":`, binding.ID), 1)
	}
	body = withBinding(body)
	changed := bindingSettings()
	changed.Locator["service"] = "changed-service"
	if _, err := s.ReviseDestinationBinding(ctx, f.admin.ID, org, binding.ID, 1, changed); err != nil {
		t.Fatal(err)
	}

	const foreignOrg domain.OrganizationID = "org_foreign"
	// Production bootstrap is intentionally single-organization. Seed a
	// second tenant and admin membership directly for this isolation check.
	if _, err := s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'foreign','Foreign','active',now())`, foreignOrg); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at) VALUES ('foreign-admin',$1,$2,'admin','active',now())`, foreignOrg, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	foreign, err := api.NewHandler(foreignOrg, s, auth)
	if err != nil {
		t.Fatal(err)
	}
	req(foreign, "POST", base, token, body, 401)

	req(handler, "POST", base, "synthetic-admin", body, 401)
	req(handler, "POST", base, token, strings.Replace(body, `"schema":1`, `"schema":1,"unknown":true`, 1), 400)
	req(handler, "POST", base, token, strings.Repeat(" ", 64*1024+1), 400)
	req(handler, "POST", base, token, strings.Replace(body, "github.com", "other.example", 1), 403)
	req(handler, "POST", base, token, report("run-a", "automatic", event), 403)
	req(handler, "POST", base, token, report("run-a", "unbound", event), 403)
	first := req(handler, "POST", base, token, body, 201)
	var result struct {
		Observation struct {
			ID      string
			Derived struct {
				State   string
				Release struct{ ID string }
			}
			Authorization string `json:"authorization_assessment"`
		}
	}
	if err := json.Unmarshal(first.Body.Bytes(), &result); err != nil || result.Observation.ID == "" || result.Observation.Derived.State != "succeeded" || result.Observation.Derived.Release.ID != string(f.release.ID) || result.Observation.Authorization != "not_evaluated" {
		t.Fatalf("bad response: %s", first.Body.String())
	}
	id := result.Observation.ID
	req(foreign, "GET", base+"/"+id, "synthetic-admin", "", 404)
	req(foreign, "GET", base, "synthetic-member", "", 403)

	before, err := s.GetMachineIdentity(ctx, f.admin.ID, org, m.ID)
	if err != nil || before.LastReportedAt == nil {
		t.Fatal("missing last report", err)
	}
	idBody := strings.Replace(strings.Replace(body, `"slug":"catalog"`, fmt.Sprintf(`"id":%q`, f.service.ID), 1), `"slug":"required"`, fmt.Sprintf(`"id":%q`, f.required.ID), 1)
	if w := req(handler, "POST", base, token, idBody, 200); w.Header().Get("Idempotent-Replay") != "true" {
		t.Fatal("missing replay marker")
	}
	after, err := s.GetMachineIdentity(ctx, f.admin.ID, org, m.ID)
	if err != nil || !after.LastReportedAt.Equal(*before.LastReportedAt) {
		t.Fatal("replay updated diagnostics", err)
	}
	conflict := strings.Replace(strings.Replace(event, "succeeded", "no_change", 1), "changed", "unchanged", 1)
	req(handler, "POST", base, token, withBinding(report("run-a", "required", start+","+conflict)), 409)
	current, err := s.GetDeploymentObservation(ctx, f.admin.ID, org, domain.ObservationID(id), 0)
	if err != nil || len(current.Events) != 1 || current.Correlation.Binding == nil || current.Correlation.Binding.Revision != 1 || current.Correlation.BindingMatch != domain.ObservationMatched {
		t.Fatal("partial batch", err)
	}
	req(handler, "POST", base, token, withBinding(report("run-a", "required", start)), 201)
	pipeline := `"reference":{"repository":"owner/repo","workflow":"deploy","number":"42","label":"Run #42","url":"https://github.com/owner/repo/actions/runs/123"},`
	addReference := func(raw string) string { return strings.Replace(raw, `"run":{`, `"run":{`+pipeline, 1) }
	// Existing run identities cannot gain metadata after their first event.
	req(handler, "POST", base, token, addReference(body), 409)
	newBody := addReference(report("run-b", "required", event))
	req(handler, "POST", base, token, strings.Replace(newBody, "https://github.com/", "https://other.example/", 1), 422)
	refResponse := req(handler, "POST", base, token, newBody, 201)
	var refResult struct {
		Observation struct {
			ID       string
			Reported struct {
				Run struct {
					Reference *domain.ExternalPipelineReference
				}
			}
		}
	}
	if err := json.Unmarshal(refResponse.Body.Bytes(), &refResult); err != nil || refResult.Observation.Reported.Run.Reference == nil || refResult.Observation.Reported.Run.Reference.Number != "42" {
		t.Fatal("pipeline reference missing")
	}
	req(handler, "POST", base, token, newBody, 200)
	req(handler, "POST", base, token, strings.Replace(newBody, "Run #42", "Run #43", 1), 409)
	req(handler, "POST", base, token, report("run-b", "required", event), 409)
	readRef := req(handler, "GET", base+"/"+refResult.Observation.ID, "synthetic-admin", "", 200)
	if !strings.Contains(readRef.Body.String(), `"url":"https://github.com/owner/repo/actions/runs/123"`) {
		t.Fatal("reference not preserved on read")
	}
	oldRead := req(handler, "GET", base+"/"+id, "synthetic-admin", "", 200)
	if strings.Contains(oldRead.Body.String(), `"number":"42"`) {
		t.Fatal("legacy run gained new reference")
	}
	req(handler, "GET", base, token, "", 401)
	req(handler, "GET", base+"/"+id, "synthetic-member", "", 404)
	req(handler, "GET", base+"?service_id="+string(f.service.ID), "synthetic-member", "", 403)
	if err := s.SetTeamMembership(ctx, f.admin.ID, org, f.team.ID, f.requester.ID, domain.TeamDeveloper, domain.MembershipActive); err != nil {
		t.Fatal(err)
	}
	observed := req(handler, "GET", base+"/"+id, "synthetic-member", "", 200)
	var evidence struct {
		Derived struct {
			Binding struct {
				Reference struct {
					ID       string
					Revision int64
				}
			}
		}
	}
	if err := json.Unmarshal(observed.Body.Bytes(), &evidence); err != nil || evidence.Derived.Binding.Reference.ID != string(binding.ID) || evidence.Derived.Binding.Reference.Revision != 1 {
		t.Fatal("historical binding reference not preserved")
	}
	ref := evidence.Derived.Binding.Reference
	registered := req(handler, "GET", fmt.Sprintf("/v1/services/%s/destination-bindings/%s/revisions/%d", f.service.ID, ref.ID, ref.Revision), "synthetic-member", "", 200)
	var projection struct {
		Revision int64
		Display  map[string]string
	}
	if err := json.Unmarshal(registered.Body.Bytes(), &projection); err != nil || projection.Revision != 1 || projection.Display["service"] != "test-service" || strings.Contains(registered.Body.String(), "test-cluster") {
		t.Fatal("observation revision projection used current locator or disclosed cluster")
	}
	var page struct {
		Items []json.RawMessage
		Next  string `json:"next_after"`
	}
	w := req(handler, "GET", base+"?state=succeeded&destination_type=aws-ecs&limit=1", "synthetic-member", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || page.Next == "" {
		t.Fatalf("bad page: %s", w.Body.String())
	}
	cursor := page.Next
	page.Items = nil
	page.Next = ""
	w = req(handler, "GET", base+"?state=succeeded&destination_type=aws-ecs&limit=1&after="+cursor, "synthetic-member", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || page.Next != "" {
		t.Fatalf("bad second page: %s", w.Body.String())
	}
	w = req(handler, "GET", base+"/"+id+"/events?limit=1", "synthetic-member", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || page.Next != "start" {
		t.Fatalf("bad event page: %s", w.Body.String())
	}
	req(handler, "GET", base+"/"+id+"/events?limit=1&after=start", "synthetic-member", "", 200)
	req(handler, "GET", base+"?limit=101", "synthetic-admin", "", 400)
	// A fresh handler has an independent, process-local rate window. Invalid
	// reports also consume the authenticated identity's budget.
	rateHandler, err := api.NewHandler(org, s, auth)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		req(rateHandler, "POST", base, token, `{}`, 422)
	}
	if w := req(rateHandler, "POST", base, token, body, 429); w.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
	if _, err := s.RevokeMachineCredential(ctx, f.admin.ID, org, m.ID, c.ID); err != nil {
		t.Fatal(err)
	}
	req(handler, "POST", base, token, body, 401)
}
