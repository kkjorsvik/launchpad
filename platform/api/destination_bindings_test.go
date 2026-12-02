package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/destinations"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// bindingRepo is an in-memory test double that mirrors the storage contract
// documented in platform/destinations/README.md: contiguous immutable
// revisions, expected-revision conflicts, organization scoping, and the
// service/environment association requirement. It says nothing about
// PostgreSQL behavior (see the integration tests in storage/postgres).
type bindingRepo struct {
	*fakeRepo
	bmu       sync.Mutex
	bindings  map[domain.OrganizationID]map[domain.DestinationBindingID]*storedBinding
	next      int
	connError map[domain.ProviderConnectionID]error
	// corrupt, when set, rewrites every binding the adapter returns.
	corrupt func(*domain.DestinationBinding)
}

type storedBinding struct {
	binding   domain.DestinationBinding
	revisions []domain.DestinationBindingRevision
}

const (
	validLocator  = `{"account_id":"123456789012","region":"us-east-1","cluster":"prod","service":"api"}`
	validSettings = `"destination_type":"aws-ecs","locator":` + validLocator + `,"enabled":true`
	validCreate   = `{"service_id":"svc-a","environment_id":"env-dev",` + validSettings + `}`
)

func newBindingFixture(t *testing.T) (*bindingRepo, http.Handler) {
	t.Helper()
	repo := &bindingRepo{fakeRepo: newFakeRepo(), bindings: map[domain.OrganizationID]map[domain.DestinationBindingID]*storedBinding{},
		connError: map[domain.ProviderConnectionID]error{"pc-missing": domain.ErrNotFound, "pc-off": domain.ErrConflict, "pc-github": domain.ErrUnsupportedExecutionConnection}}
	h, err := NewHandler(testOrg, repo, fakeAuthenticator{})
	if err != nil {
		t.Fatal(err)
	}
	return repo, h
}

func (f *bindingRepo) out(b domain.DestinationBinding) domain.DestinationBinding {
	if f.corrupt != nil {
		f.corrupt(&b)
	}
	return b
}

func (f *bindingRepo) store(org domain.OrganizationID) map[domain.DestinationBindingID]*storedBinding {
	if f.bindings[org] == nil {
		f.bindings[org] = map[domain.DestinationBindingID]*storedBinding{}
	}
	return f.bindings[org]
}

func (f *bindingRepo) checkSettings(s domain.DestinationBindingSettings) error {
	if err := destinations.Validate(s); err != nil {
		return err
	}
	if s.ExecutionConnectionID != nil {
		if err := f.connError[*s.ExecutionConnectionID]; err != nil {
			return err
		}
	}
	return nil
}

func (f *bindingRepo) CreateDestinationBinding(_ context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, env domain.EnvironmentID, s domain.DestinationBindingSettings) (domain.DestinationBinding, error) {
	if err := f.record("CreateDestinationBinding", actor, org, service, env, s); err != nil {
		return domain.DestinationBinding{}, err
	}
	f.bmu.Lock()
	defer f.bmu.Unlock()
	associated := map[[2]string]bool{{"svc-a", "env-dev"}: true, {"svc-a", "env-prod"}: true, {"svc-b", "env-dev"}: true}
	if !associated[[2]string{string(service), string(env)}] {
		return domain.DestinationBinding{}, domain.ErrNotFound
	}
	if err := f.checkSettings(s); err != nil {
		return domain.DestinationBinding{}, err
	}
	f.next++
	id := domain.DestinationBindingID(fmt.Sprintf("binding_%d", f.next))
	rev := domain.DestinationBindingRevision{BindingID: id, OrganizationID: org, Revision: 1, DestinationBindingSettings: s, CreatedBy: actor, CreatedAt: epoch}
	b := domain.DestinationBinding{ID: id, OrganizationID: org, ServiceID: service, EnvironmentID: env, CreatedBy: actor, CreatedAt: epoch, Current: rev}
	f.store(org)[id] = &storedBinding{binding: b, revisions: []domain.DestinationBindingRevision{rev}}
	return f.out(b), nil
}

func (f *bindingRepo) ListDestinationBindings(_ context.Context, actor domain.UserID, org domain.OrganizationID) ([]domain.DestinationBinding, error) {
	if err := f.record("ListDestinationBindings", actor, org); err != nil {
		return nil, err
	}
	f.bmu.Lock()
	defer f.bmu.Unlock()
	result := []domain.DestinationBinding{}
	for i := 1; i <= f.next; i++ {
		if s, ok := f.store(org)[domain.DestinationBindingID(fmt.Sprintf("binding_%d", i))]; ok {
			result = append(result, f.out(s.binding))
		}
	}
	return result, nil
}

func (f *bindingRepo) find(org domain.OrganizationID, id domain.DestinationBindingID) (*storedBinding, error) {
	s, ok := f.store(org)[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return s, nil
}

func (f *bindingRepo) GetDestinationBinding(_ context.Context, actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID) (domain.DestinationBinding, error) {
	if err := f.record("GetDestinationBinding", actor, org, id); err != nil {
		return domain.DestinationBinding{}, err
	}
	f.bmu.Lock()
	defer f.bmu.Unlock()
	s, err := f.find(org, id)
	if err != nil {
		return domain.DestinationBinding{}, err
	}
	return f.out(s.binding), nil
}

func (f *bindingRepo) GetDestinationBindingRevision(_ context.Context, actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID, revision int64) (domain.DestinationBindingRevision, error) {
	if err := f.record("GetDestinationBindingRevision", actor, org, id, revision); err != nil {
		return domain.DestinationBindingRevision{}, err
	}
	f.bmu.Lock()
	defer f.bmu.Unlock()
	s, err := f.find(org, id)
	if err != nil || revision < 1 || revision > int64(len(s.revisions)) {
		return domain.DestinationBindingRevision{}, domain.ErrNotFound
	}
	return s.revisions[revision-1], nil
}

func (f *bindingRepo) change(actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID, expected int64, replacement *domain.DestinationBindingSettings) (domain.DestinationBinding, error) {
	f.bmu.Lock()
	defer f.bmu.Unlock()
	s, err := f.find(org, id)
	if err != nil {
		return domain.DestinationBinding{}, err
	}
	if expected != s.binding.Current.Revision {
		return domain.DestinationBinding{}, domain.ErrConflict
	}
	settings := s.binding.Current.DestinationBindingSettings
	if replacement != nil {
		if err := f.checkSettings(*replacement); err != nil {
			return domain.DestinationBinding{}, err
		}
		settings = *replacement
	} else {
		settings.Enabled = false
	}
	rev := domain.DestinationBindingRevision{BindingID: id, OrganizationID: org, Revision: expected + 1, DestinationBindingSettings: settings, CreatedBy: actor, CreatedAt: epoch.Add(1)}
	s.revisions = append(s.revisions, rev)
	s.binding.Current = rev
	return f.out(s.binding), nil
}

func (f *bindingRepo) ReviseDestinationBinding(_ context.Context, actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID, expected int64, s domain.DestinationBindingSettings) (domain.DestinationBinding, error) {
	if err := f.record("ReviseDestinationBinding", actor, org, id, expected, s); err != nil {
		return domain.DestinationBinding{}, err
	}
	return f.change(actor, org, id, expected, &s)
}

func (f *bindingRepo) DisableDestinationBinding(_ context.Context, actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID, expected int64) (domain.DestinationBinding, error) {
	if err := f.record("DisableDestinationBinding", actor, org, id, expected); err != nil {
		return domain.DestinationBinding{}, err
	}
	return f.change(actor, org, id, expected, nil)
}

// ---- helpers ------------------------------------------------------------------------

func adminCall(h http.Handler, method, path, body string) (int, map[string]any, string) {
	response := serve(h, req{method: method, path: path, body: body, user: userAdmin})
	var decoded map[string]any
	_ = json.Unmarshal(response.Body.Bytes(), &decoded)
	return response.Code, decoded, response.Body.String()
}

func mustCreate(t *testing.T, h http.Handler) string {
	t.Helper()
	status, body, raw := adminCall(h, "POST", "/v1/destination-bindings", validCreate)
	if status != http.StatusCreated {
		t.Fatalf("create = %d %s", status, raw)
	}
	return body["id"].(string)
}

func reviseBody(expected int, locatorService string) string {
	return fmt.Sprintf(`{"expected_revision":%d,"destination_type":"aws-ecs","locator":{"account_id":"123456789012","region":"us-east-1","cluster":"prod","service":%q},"enabled":true}`, expected, locatorService)
}

// ---- tests --------------------------------------------------------------------------

func TestDestinationBindingAdminBoundary(t *testing.T) {
	routes := []struct {
		req
		want int
	}{
		{req{method: "POST", path: "/v1/destination-bindings", body: validCreate}, 201},
		{req{method: "GET", path: "/v1/destination-bindings"}, 200},
		{req{method: "GET", path: "/v1/destination-bindings/binding_1"}, 200},
		{req{method: "PUT", path: "/v1/destination-bindings/binding_1", body: reviseBody(1, "api2")}, 200},
		{req{method: "POST", path: "/v1/destination-bindings/binding_1/disable", body: `{"expected_revision":1}`}, 200},
		{req{method: "GET", path: "/v1/destination-bindings/binding_1/revisions"}, 200},
		{req{method: "GET", path: "/v1/destination-bindings/binding_1/revisions/1"}, 200},
	}
	for _, route := range routes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			for _, user := range append(append([]domain.UserID{}, allUsers...), userSuspend, userGhost, "") {
				repo, h := newBindingFixture(t)
				mustCreate(t, h) // binding_1 exists for every route
				before := len(repo.allCalls())
				r := route.req
				r.user = user
				response := serve(h, r)
				calls := repo.allCalls()[before:]
				if user == userAdmin {
					if response.Code != route.want {
						t.Fatalf("admin status=%d body=%s", response.Code, response.Body)
					}
					for _, c := range calls {
						if c.Actor != userAdmin || c.Org != testOrg {
							t.Fatalf("unscoped repository call: %+v", c)
						}
					}
					continue
				}
				if response.Code != http.StatusForbidden && response.Code != http.StatusUnauthorized {
					t.Fatalf("user %q status=%d", user, response.Code)
				}
				for _, c := range calls {
					if strings.Contains(c.Method, "DestinationBinding") {
						t.Fatalf("non-administrator %q reached persistence: %s", user, c.Method)
					}
				}
			}
			repo, h := newBindingFixture(t)
			repo.world.suspendedMembership = true
			r := route.req
			r.user = userAdmin
			if got := serve(h, r); got.Code != http.StatusForbidden {
				t.Fatalf("suspended administrator membership status=%d", got.Code)
			}
			repo2, h2 := newBindingFixture(t)
			repo2.mutateSnapshot = func(s *domain.AuthorizationContext) { s.Organization.Status = domain.OrganizationArchived }
			if got := serve(h2, r); got.Code != http.StatusForbidden {
				t.Fatalf("archived organization status=%d", got.Code)
			}
			for _, rp := range []*bindingRepo{repo, repo2} {
				for _, c := range rp.allCalls() {
					if strings.Contains(c.Method, "DestinationBinding") {
						t.Fatalf("blocked administrator reached persistence: %s", c.Method)
					}
				}
			}
		})
	}
}

func TestDestinationBindingLifecycleAndRevisionHistory(t *testing.T) {
	_, h := newBindingFixture(t)
	status, created, raw := adminCall(h, "POST", "/v1/destination-bindings", validCreate)
	if status != http.StatusCreated {
		t.Fatalf("create = %d %s", status, raw)
	}
	id := created["id"].(string)
	for key, want := range map[string]any{"organization_id": string(testOrg), "service_id": "svc-a", "environment_id": "env-dev", "revision": float64(1),
		"destination_type": "aws-ecs", "enabled": true, "created_by": string(userAdmin), "updated_by": string(userAdmin), "execution_connection_id": nil} {
		if created[key] != want {
			t.Errorf("%s = %v, want %v", key, created[key], want)
		}
	}
	if created["locator"].(map[string]any)["cluster"] != "prod" {
		t.Fatalf("locator = %v", created["locator"])
	}

	// Revise twice, disable, then verify history and that nothing was rewritten.
	if status, body, raw := adminCall(h, "PUT", "/v1/destination-bindings/"+id, reviseBody(1, "api-v2")); status != 200 || body["revision"] != float64(2) {
		t.Fatalf("revise 1->2 = %d %s", status, raw)
	}
	if status, body, raw := adminCall(h, "PUT", "/v1/destination-bindings/"+id, reviseBody(2, "api-v3")); status != 200 || body["revision"] != float64(3) {
		t.Fatalf("revise 2->3 = %d %s", status, raw)
	}
	status, disabled, raw := adminCall(h, "POST", "/v1/destination-bindings/"+id+"/disable", `{"expected_revision":3}`)
	if status != 200 || disabled["revision"] != float64(4) || disabled["enabled"] != false || disabled["locator"].(map[string]any)["service"] != "api-v3" {
		t.Fatalf("disable = %d %s", status, raw)
	}

	// Disabled bindings stay visible, and can be filtered out for new work.
	_, _, list := adminCall(h, "GET", "/v1/destination-bindings", "")
	if !strings.Contains(list, id) || !strings.Contains(list, `"enabled":false`) {
		t.Fatalf("disabled binding vanished from the list: %s", list)
	}
	if _, _, onlyEnabled := adminCall(h, "GET", "/v1/destination-bindings?enabled=true", ""); strings.Contains(onlyEnabled, id) {
		t.Fatalf("enabled=true returned a disabled binding: %s", onlyEnabled)
	}
	if _, _, onlyDisabled := adminCall(h, "GET", "/v1/destination-bindings?enabled=false&service_id=svc-a&environment_id=env-dev", ""); !strings.Contains(onlyDisabled, id) {
		t.Fatalf("enabled=false filter lost the binding: %s", onlyDisabled)
	}
	if _, _, other := adminCall(h, "GET", "/v1/destination-bindings?service_id=svc-b", ""); strings.Contains(other, id) {
		t.Fatalf("service filter leaked: %s", other)
	}
	if status, body, _ := adminCall(h, "GET", "/v1/destination-bindings/"+id, ""); status != 200 || body["enabled"] != false || body["revision"] != float64(4) {
		t.Fatalf("get of a disabled binding = %d %v", status, body)
	}

	// Full history, oldest first, every revision a complete immutable snapshot.
	status, history, raw := adminCall(h, "GET", "/v1/destination-bindings/"+id+"/revisions", "")
	items, _ := history["revisions"].([]any)
	if status != 200 || len(items) != 4 || history["next_after_revision"] != nil {
		t.Fatalf("history = %d %s", status, raw)
	}
	wantService := []string{"api", "api-v2", "api-v3", "api-v3"}
	for i, item := range items {
		revision := item.(map[string]any)
		if revision["revision"] != float64(i+1) || revision["binding_id"] != id || revision["locator"].(map[string]any)["service"] != wantService[i] ||
			revision["enabled"] != (i < 3) || revision["created_by"] != string(userAdmin) {
			t.Errorf("revision %d = %v", i+1, revision)
		}
	}
	// Revision 1 still shows the original settings after all later edits.
	if status, first, _ := adminCall(h, "GET", "/v1/destination-bindings/"+id+"/revisions/1", ""); status != 200 || first["enabled"] != true || first["locator"].(map[string]any)["service"] != "api" {
		t.Fatalf("revision 1 changed: %d %v", status, first)
	}

	// Pagination: bounded pages with a cursor.
	_, page1, _ := adminCall(h, "GET", "/v1/destination-bindings/"+id+"/revisions?limit=3", "")
	if len(page1["revisions"].([]any)) != 3 || page1["next_after_revision"] != float64(3) {
		t.Fatalf("page 1 = %v", page1)
	}
	_, page2, _ := adminCall(h, "GET", "/v1/destination-bindings/"+id+"/revisions?limit=3&after_revision=3", "")
	if len(page2["revisions"].([]any)) != 1 || page2["next_after_revision"] != nil {
		t.Fatalf("page 2 = %v", page2)
	}
	_, past, _ := adminCall(h, "GET", "/v1/destination-bindings/"+id+"/revisions?after_revision=99", "")
	if len(past["revisions"].([]any)) != 0 {
		t.Fatalf("past the end = %v", past)
	}
	for _, bad := range []string{"limit=0", "limit=201", "limit=abc", "limit=-1", "after_revision=-1", "after_revision=x"} {
		if status, _, raw := adminCall(h, "GET", "/v1/destination-bindings/"+id+"/revisions?"+bad, ""); status != 400 || !strings.Contains(raw, "invalid_pagination") {
			t.Errorf("%s = %d %s", bad, status, raw)
		}
	}
	for path, want := range map[string]int{"/revisions/0": 400, "/revisions/-1": 400, "/revisions/abc": 400, "/revisions/99": 404} {
		if status, _, raw := adminCall(h, "GET", "/v1/destination-bindings/"+id+path, ""); status != want {
			t.Errorf("%s = %d %s", path, status, raw)
		}
	}

	// A disabled binding is re-enabled only by an explicit revision.
	if status, body, raw := adminCall(h, "PUT", "/v1/destination-bindings/"+id, reviseBody(4, "api-v3")); status != 200 || body["enabled"] != true || body["revision"] != float64(5) {
		t.Fatalf("explicit re-enable = %d %s", status, raw)
	}
}

func TestDestinationBindingExpectedRevisionConflicts(t *testing.T) {
	_, h := newBindingFixture(t)
	id := mustCreate(t, h)
	if status, _, raw := adminCall(h, "PUT", "/v1/destination-bindings/"+id, reviseBody(1, "api-v2")); status != 200 {
		t.Fatal(raw)
	}
	for name, call := range map[string]func() (int, string){
		"stale revise": func() (int, string) {
			s, _, raw := adminCall(h, "PUT", "/v1/destination-bindings/"+id, reviseBody(1, "api-stale"))
			return s, raw
		},
		"future revise": func() (int, string) {
			s, _, raw := adminCall(h, "PUT", "/v1/destination-bindings/"+id, reviseBody(9, "api-future"))
			return s, raw
		},
		"stale disable": func() (int, string) {
			s, _, raw := adminCall(h, "POST", "/v1/destination-bindings/"+id+"/disable", `{"expected_revision":1}`)
			return s, raw
		},
	} {
		status, raw := call()
		if status != http.StatusConflict || strings.TrimSpace(raw) != `{"error":"conflict"}` {
			t.Errorf("%s = %d %s", name, status, raw)
		}
	}
	// The failed attempts changed nothing.
	if _, body, _ := adminCall(h, "GET", "/v1/destination-bindings/"+id, ""); body["revision"] != float64(2) || body["locator"].(map[string]any)["service"] != "api-v2" {
		t.Fatalf("a conflicting write modified the binding: %v", body)
	}
}

func TestDestinationBindingConcurrentUpdatesHaveOneWinner(t *testing.T) {
	_, h := newBindingFixture(t)
	id := mustCreate(t, h)
	var wg sync.WaitGroup
	statuses := make([]int, 8)
	for i := range statuses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i], _, _ = adminCall(h, "PUT", "/v1/destination-bindings/"+id, reviseBody(1, fmt.Sprintf("writer-%d", i)))
		}()
	}
	wg.Wait()
	ok, conflict := 0, 0
	for _, status := range statuses {
		switch status {
		case 200:
			ok++
		case 409:
			conflict++
		default:
			t.Fatalf("unexpected status %d", status)
		}
	}
	if ok != 1 || conflict != len(statuses)-1 {
		t.Fatalf("winners=%d conflicts=%d", ok, conflict)
	}
	if _, body, _ := adminCall(h, "GET", "/v1/destination-bindings/"+id, ""); body["revision"] != float64(2) {
		t.Fatalf("revision = %v", body["revision"])
	}
}

func TestDestinationBindingRejectsMalformedRequestsWithoutEcho(t *testing.T) {
	const canary = "raw-secret-canary"
	create := func(mutate func(string) string) string { return mutate(validCreate) }
	bodies := map[string]string{
		"not json":          `{"service_id":`,
		"trailing document": validCreate + `{}`,
		"empty body":        ``,
		"unknown field": create(func(s string) string {
			return strings.Replace(s, `"enabled":true`, `"enabled":true,"credentials":"`+canary+`"`, 1)
		}),
		"client sets id": create(func(s string) string { return strings.Replace(s, `{"service_id"`, `{"id":"binding_x","service_id"`, 1) }),
		"client sets org": create(func(s string) string {
			return strings.Replace(s, `{"service_id"`, `{"organization_id":"other","service_id"`, 1)
		}),
		"client sets revision": create(func(s string) string { return strings.Replace(s, `{"service_id"`, `{"revision":7,"service_id"`, 1) }),
		"client sets created_by": create(func(s string) string {
			return strings.Replace(s, `{"service_id"`, `{"created_by":"u-owner","service_id"`, 1)
		}),
		"enabled missing":     create(func(s string) string { return strings.Replace(s, `,"enabled":true`, ``, 1) }),
		"enabled not boolean": create(func(s string) string { return strings.Replace(s, `"enabled":true`, `"enabled":"yes"`, 1) }),
		"unknown destination": create(func(s string) string { return strings.Replace(s, `"aws-ecs"`, `"`+canary+`"`, 1) }),
		"missing destination": create(func(s string) string { return strings.Replace(s, `"destination_type":"aws-ecs",`, ``, 1) }),
		"bad account":         create(func(s string) string { return strings.Replace(s, `123456789012`, `12345`, 1) }),
		"bad region":          create(func(s string) string { return strings.Replace(s, `us-east-1`, `Mars`, 1) }),
		"arn in cluster": create(func(s string) string {
			return strings.Replace(s, `"cluster":"prod"`, `"cluster":"arn:aws:ecs:us-east-1:123456789012:cluster/prod"`, 1)
		}),
		"extra locator key": create(func(s string) string {
			return strings.Replace(s, `"service":"api"`, `"service":"api","token":"`+canary+`"`, 1)
		}),
		"missing locator key":    create(func(s string) string { return strings.Replace(s, `,"service":"api"`, ``, 1) }),
		"locator not an object":  create(func(s string) string { return strings.Replace(s, validLocator, `"`+canary+`"`, 1) }),
		"locator value number":   create(func(s string) string { return strings.Replace(s, `"cluster":"prod"`, `"cluster":7`, 1) }),
		"service id empty":       create(func(s string) string { return strings.Replace(s, `"svc-a"`, `""`, 1) }),
		"service id has space":   create(func(s string) string { return strings.Replace(s, `"svc-a"`, `"svc a"`, 1) }),
		"service id traversal":   create(func(s string) string { return strings.Replace(s, `"svc-a"`, `"../x"`, 1) }),
		"environment id missing": create(func(s string) string { return strings.Replace(s, `"environment_id":"env-dev",`, ``, 1) }),
		"empty connection id": create(func(s string) string {
			return strings.Replace(s, `"enabled":true`, `"enabled":true,"execution_connection_id":""`, 1)
		}),
		"oversized body": `{"service_id":"` + strings.Repeat("a", 20000) + `"}`,
	}
	for name, body := range bodies {
		repo, h := newBindingFixture(t)
		status, _, raw := adminCall(h, "POST", "/v1/destination-bindings", body)
		if status != http.StatusBadRequest || strings.Contains(raw, canary) {
			t.Errorf("POST %s: %d %s", name, status, raw)
		}
		for _, c := range repo.allCalls() {
			if strings.Contains(c.Method, "DestinationBinding") {
				t.Errorf("POST %s reached persistence", name)
			}
		}
	}
	revise := map[string]string{
		"missing expected revision": `{"destination_type":"aws-ecs","locator":` + validLocator + `,"enabled":true}`,
		"zero":                      reviseBody(0, "api"),
		"negative":                  reviseBody(-3, "api"),
		"string":                    strings.Replace(reviseBody(1, "api"), `"expected_revision":1`, `"expected_revision":"1"`, 1),
		"fraction":                  strings.Replace(reviseBody(1, "api"), `"expected_revision":1`, `"expected_revision":1.5`, 1),
		"cannot move binding":       strings.Replace(reviseBody(1, "api"), `{"expected_revision"`, `{"service_id":"svc-b","expected_revision"`, 1),
		"bad locator":               strings.Replace(reviseBody(1, "api"), `"cluster":"prod"`, `"cluster":"has space"`, 1),
		"unknown field":             strings.Replace(reviseBody(1, "api"), `"enabled":true`, `"enabled":true,"note":"`+canary+`"`, 1),
	}
	for name, body := range revise {
		repo, h := newBindingFixture(t)
		mustCreate(t, h)
		before := len(repo.allCalls())
		status, _, raw := adminCall(h, "PUT", "/v1/destination-bindings/binding_1", body)
		if status != http.StatusBadRequest || strings.Contains(raw, canary) || len(repo.allCalls()) != before {
			t.Errorf("PUT %s: %d %s (calls %d→%d)", name, status, raw, before, len(repo.allCalls()))
		}
	}
	for name, body := range map[string]string{"empty": ``, "missing field": `{}`, "zero": `{"expected_revision":0}`, "extra": `{"expected_revision":1,"enabled":true}`, "string": `{"expected_revision":"1"}`} {
		repo, h := newBindingFixture(t)
		mustCreate(t, h)
		before := len(repo.allCalls())
		if status, _, raw := adminCall(h, "POST", "/v1/destination-bindings/binding_1/disable", body); status != http.StatusBadRequest || len(repo.allCalls()) != before {
			t.Errorf("disable %s: %d %s", name, status, raw)
		}
	}
	// Invalid filters and identifiers.
	_, h := newBindingFixture(t)
	for _, q := range []string{"enabled=maybe", "service_id=a%20b", "environment_id=../x"} {
		if status, _, _ := adminCall(h, "GET", "/v1/destination-bindings?"+q, ""); status != http.StatusBadRequest {
			t.Errorf("filter %q = %d", q, status)
		}
	}
	for _, path := range []string{"/v1/destination-bindings/" + strings.Repeat("a", 300), "/v1/destination-bindings/a%20b"} {
		if status, _, _ := adminCall(h, "GET", path, ""); status != http.StatusNotFound {
			t.Errorf("%q = %d", path[:40], status)
		}
	}
}

func TestDestinationBindingErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{domain.ErrNotFound, 404, "not_found"},
		{domain.ErrAccessDenied, 403, "access_denied"},
		{domain.ErrConflict, 409, "conflict"},
		{domain.ErrInvalidDestinationBinding, 400, "invalid_destination_binding"},
		{domain.ErrUnsupportedExecutionConnection, 422, "unsupported_execution_connection"},
		{errors.New("pq: password authentication failed raw-secret-canary"), 500, "internal_error"},
	} {
		for _, call := range []req{
			{method: "POST", path: "/v1/destination-bindings", body: validCreate},
			{method: "GET", path: "/v1/destination-bindings"},
			{method: "GET", path: "/v1/destination-bindings/binding_1"},
			{method: "GET", path: "/v1/destination-bindings/binding_1/revisions"},
			{method: "GET", path: "/v1/destination-bindings/binding_1/revisions/1"},
			{method: "PUT", path: "/v1/destination-bindings/binding_1", body: reviseBody(1, "api")},
			{method: "POST", path: "/v1/destination-bindings/binding_1/disable", body: `{"expected_revision":1}`},
		} {
			repo, h := newBindingFixture(t)
			repo.failWith = tc.err
			call.user = userAdmin
			response := serve(h, call)
			if response.Code != tc.status || strings.Contains(response.Body.String(), "raw-secret-canary") || !strings.Contains(response.Body.String(), `"`+tc.code+`"`) {
				t.Errorf("%v on %s %s: %d %s", tc.err, call.method, call.path, response.Code, response.Body)
			}
		}
	}
	// Execution-connection failures surface through the same fixed codes.
	for connection, want := range map[string]int{"pc-missing": 404, "pc-off": 409, "pc-github": 422} {
		_, h := newBindingFixture(t)
		body := strings.Replace(validCreate, `"enabled":true`, `"enabled":true,"execution_connection_id":"`+connection+`"`, 1)
		if status, _, raw := adminCall(h, "POST", "/v1/destination-bindings", body); status != want {
			t.Errorf("connection %s = %d %s", connection, status, raw)
		}
	}
	// Association failures: a service not bound to the environment is not found.
	_, h := newBindingFixture(t)
	if status, _, _ := adminCall(h, "POST", "/v1/destination-bindings", strings.Replace(validCreate, `"svc-a"`, `"svc-b"`, 1)); status != 201 {
		t.Fatal("svc-b/env-dev is associated")
	}
	if status, _, _ := adminCall(h, "POST", "/v1/destination-bindings", strings.Replace(validCreate, `"env-dev"`, `"env-nope"`, 1)); status != 404 {
		t.Fatalf("unassociated environment = %d", status)
	}
}

func TestDestinationBindingOrganizationIsolation(t *testing.T) {
	repo, h := newBindingFixture(t)
	mustCreate(t, h)
	// A binding that belongs to ANOTHER organization, with a colliding-looking ID.
	foreign := domain.DestinationBindingRevision{BindingID: "binding_foreign", OrganizationID: "org-2", Revision: 1,
		DestinationBindingSettings: domain.DestinationBindingSettings{DestinationType: domain.DestinationECS, Enabled: true,
			Locator: map[string]string{"account_id": "999999999999", "region": "eu-west-1", "cluster": "other-org", "service": "secret-service"}}, CreatedBy: "u-x", CreatedAt: epoch}
	repo.store("org-2")["binding_foreign"] = &storedBinding{
		binding:   domain.DestinationBinding{ID: "binding_foreign", OrganizationID: "org-2", ServiceID: "svc-z", EnvironmentID: "env-z", Current: foreign},
		revisions: []domain.DestinationBindingRevision{foreign}}
	for _, call := range []req{
		{method: "GET", path: "/v1/destination-bindings/binding_foreign"},
		{method: "GET", path: "/v1/destination-bindings/binding_foreign/revisions"},
		{method: "GET", path: "/v1/destination-bindings/binding_foreign/revisions/1"},
		{method: "PUT", path: "/v1/destination-bindings/binding_foreign", body: reviseBody(1, "hijack")},
		{method: "POST", path: "/v1/destination-bindings/binding_foreign/disable", body: `{"expected_revision":1}`},
	} {
		call.user = userAdmin
		response := serve(h, call)
		if response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), "secret-service") || strings.Contains(response.Body.String(), "999999999999") {
			t.Errorf("%s %s = %d %s", call.method, call.path, response.Code, response.Body)
		}
	}
	if _, _, list := adminCall(h, "GET", "/v1/destination-bindings", ""); strings.Contains(list, "binding_foreign") || strings.Contains(list, "secret-service") {
		t.Fatalf("list leaked another organization: %s", list)
	}
	if got := repo.bindings["org-2"]["binding_foreign"].binding.Current.Revision; got != 1 {
		t.Fatalf("another organization's binding was modified (revision %d)", got)
	}
	for _, c := range repo.allCalls() {
		if strings.Contains(c.Method, "DestinationBinding") && c.Org != testOrg {
			t.Fatalf("repository call scoped to %q", c.Org)
		}
	}
}

// A buggy or malicious repository adapter must not be able to make the API
// serialize another organization's data or a malformed destination.
func TestDestinationBindingResponsesAreVerified(t *testing.T) {
	corruptions := map[string]func(*domain.DestinationBinding){
		"other organization":        func(b *domain.DestinationBinding) { b.OrganizationID = "org-2" },
		"revision from another org": func(b *domain.DestinationBinding) { b.Current.OrganizationID = "org-2" },
		"revision of another id":    func(b *domain.DestinationBinding) { b.Current.BindingID = "binding_other" },
		"zero revision":             func(b *domain.DestinationBinding) { b.Current.Revision = 0 },
		"malformed locator": func(b *domain.DestinationBinding) {
			b.Current.Locator = map[string]string{"account_id": "raw-secret-canary"}
		},
		"unknown destination type": func(b *domain.DestinationBinding) { b.Current.DestinationType = "raw-secret-canary" },
		"missing service":          func(b *domain.DestinationBinding) { b.ServiceID = "" },
	}
	for name, corrupt := range corruptions {
		for _, call := range []req{
			{method: "GET", path: "/v1/destination-bindings"},
			{method: "GET", path: "/v1/destination-bindings/binding_1"},
			{method: "GET", path: "/v1/destination-bindings/binding_1/revisions"},
			{method: "POST", path: "/v1/destination-bindings", body: validCreate},
			{method: "PUT", path: "/v1/destination-bindings/binding_1", body: reviseBody(1, "api")},
			{method: "POST", path: "/v1/destination-bindings/binding_1/disable", body: `{"expected_revision":1}`},
		} {
			repo, h := newBindingFixture(t)
			mustCreate(t, h)
			repo.corrupt = corrupt
			call.user = userAdmin
			response := serve(h, call)
			if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), "raw-secret-canary") || strings.Contains(response.Body.String(), "org-2") {
				t.Errorf("%s: %s %s = %d %s", name, call.method, call.path, response.Code, response.Body)
			}
		}
	}
	// A disable that returns an enabled binding is refused rather than reported.
	repo, h := newBindingFixture(t)
	mustCreate(t, h)
	repo.corrupt = func(b *domain.DestinationBinding) { b.Current.Enabled = true }
	if status, _, _ := adminCall(h, "POST", "/v1/destination-bindings/binding_1/disable", `{"expected_revision":1}`); status != 500 {
		t.Fatalf("disable returning an enabled binding = %d", status)
	}
	// A revision whose number or owner does not match the request is refused.
	for name, corrupt := range map[string]func(*domain.DestinationBindingRevision){
		"wrong revision number": func(r *domain.DestinationBindingRevision) { r.Revision = 5 },
		"wrong binding":         func(r *domain.DestinationBindingRevision) { r.BindingID = "binding_other" },
		"wrong organization":    func(r *domain.DestinationBindingRevision) { r.OrganizationID = "org-2" },
	} {
		repo, h := newBindingFixture(t)
		mustCreate(t, h)
		repo.bmu.Lock()
		corrupt(&repo.bindings[testOrg]["binding_1"].revisions[0])
		repo.bmu.Unlock()
		if status, _, _ := adminCall(h, "GET", "/v1/destination-bindings/binding_1/revisions/1", ""); status != 500 {
			t.Errorf("%s = %d", name, status)
		}
	}
}

func TestDestinationBindingsUnavailableWithoutAdapter(t *testing.T) {
	h, err := NewHandler(testOrg, newFakeRepo(), fakeAuthenticator{})
	if err != nil {
		t.Fatal(err)
	}
	if status, _, raw := adminCall(h, "GET", "/v1/destination-bindings", ""); status != http.StatusServiceUnavailable || !strings.Contains(raw, "destination_bindings_unavailable") {
		t.Fatalf("%d %s", status, raw)
	}
	// Authorization still precedes availability: others learn nothing.
	if response := serve(h, req{method: "GET", path: "/v1/destination-bindings", user: userDev}); response.Code != http.StatusForbidden {
		t.Fatalf("non-admin = %d", response.Code)
	}
}

func TestDestinationBindingsExposeNoDestructiveOrUnsupportedMethods(t *testing.T) {
	repo, h := newBindingFixture(t)
	mustCreate(t, h)
	before := len(repo.allCalls())
	for _, call := range []req{
		{method: "DELETE", path: "/v1/destination-bindings/binding_1"},
		{method: "PATCH", path: "/v1/destination-bindings/binding_1", body: `{}`},
		{method: "PUT", path: "/v1/destination-bindings", body: validCreate},
		{method: "POST", path: "/v1/destination-bindings/binding_1/revisions", body: `{}`},
		{method: "PUT", path: "/v1/destination-bindings/binding_1/revisions/1", body: `{}`},
		{method: "DELETE", path: "/v1/destination-bindings/binding_1/revisions/1"},
		{method: "POST", path: "/v1/destination-bindings/binding_1/enable", body: `{}`},
		{method: "POST", path: "/v1/destination-bindings/binding_1/execute", body: `{}`},
	} {
		call.user = userAdmin
		if response := serve(h, call); response.Code < 400 {
			t.Errorf("%s %s = %d", call.method, call.path, response.Code)
		}
	}
	if len(repo.allCalls()) != before {
		t.Fatal("an unsupported route reached the repository")
	}
}

// The new routes must sit behind the same authentication as every other
// protected route, including browser sessions and their CSRF rules.
func TestDestinationBindingsWithBrowserSessionAndBearerAuthentication(t *testing.T) {
	f := newBrowserFixture(t, nil)
	if r, _ := f.get("/v1/destination-bindings"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated = %d", r.StatusCode)
	}
	f.login()
	// Authenticated and authorized as administrator; this fixture's repository
	// has no binding adapter, so the API reports the feature unavailable.
	if r, body := f.get("/v1/destination-bindings"); r.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "destination_bindings_unavailable") {
		t.Fatalf("session GET = %d %s", r.StatusCode, body)
	}
	if r, body := f.do(f.client, "POST", "/v1/destination-bindings", map[string]string{"Origin": f.origin}, validCreate); r.StatusCode != http.StatusForbidden || !strings.Contains(body, "csrf_validation_failed") {
		t.Fatalf("session POST without CSRF = %d %s", r.StatusCode, body)
	}
	if r, body := f.do(f.client, "POST", "/v1/destination-bindings", map[string]string{"Origin": f.origin, "X-CSRF-Token": f.csrfValue()}, validCreate); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("session POST with CSRF = %d %s", r.StatusCode, body)
	}
	bearer := map[string]string{"Authorization": "Bearer " + f.op.AccessToken(f.op.Subject, apiAudience)}
	if r, _ := f.do(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, "GET", "/v1/destination-bindings", bearer, ""); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("bearer GET = %d", r.StatusCode)
	}
}
