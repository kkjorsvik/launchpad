package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type serviceBindingReadFixture struct {
	*fakeRepo
	destinations []domain.ServiceDestination
}

func (f *serviceBindingReadFixture) ListVisibleServiceDestinations(_ context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID) ([]domain.ServiceDestination, error) {
	snapshot, ok := f.world.snapshot(actor)
	if !ok || org != testOrg || domain.Authorize(snapshot, domain.AuthorizationRequest{Capability: domain.CapabilityViewService, ServiceID: service}) != nil {
		return nil, domain.ErrNotFound
	}
	return f.destinations, nil
}
func (f *serviceBindingReadFixture) GetVisibleServiceDestinationRevision(ctx context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, id domain.DestinationBindingID, revision int64) (domain.ServiceDestination, error) {
	items, err := f.ListVisibleServiceDestinations(ctx, actor, org, service)
	if err != nil {
		return domain.ServiceDestination{}, err
	}
	for _, d := range items {
		if d.ID == id && d.Revision == revision {
			return d, nil
		}
	}
	return domain.ServiceDestination{}, domain.ErrNotFound
}
func TestServiceDestinationReducedResponse(t *testing.T) {
	for _, tc := range []struct {
		typ           domain.DestinationType
		locator, want map[string]string
	}{
		{domain.DestinationECS, map[string]string{"account_id": "hidden-account", "cluster": "hidden-cluster", "region": "us-east-1", "service": "api"}, map[string]string{"region": "us-east-1", "service": "api"}},
		{domain.DestinationKubernetes, map[string]string{"cluster_id": "hidden-cluster", "namespace": "apps", "workload_kind": "deployment", "workload_name": "site"}, map[string]string{"namespace": "apps", "workload_kind": "deployment", "workload_name": "site"}},
		{domain.DestinationS3, map[string]string{"account_id": "hidden-account", "bucket": "hidden-bucket", "region": "us-east-1", "prefix": ""}, map[string]string{"region": "us-east-1", "prefix": ""}},
	} {
		t.Run(string(tc.typ), func(t *testing.T) {
			connection := domain.ProviderConnectionID("hidden-connection")
			b := domain.DestinationBinding{ID: "binding_1", OrganizationID: testOrg, ServiceID: "svc-a", EnvironmentID: "env-dev", CreatedBy: "hidden-actor",
				Current: domain.DestinationBindingRevision{Revision: 2, CreatedAt: epoch, DestinationBindingSettings: domain.DestinationBindingSettings{DestinationType: tc.typ, Locator: tc.locator, ExecutionConnectionID: &connection, Enabled: false}}}
			d := domain.ProjectServiceDestination(b)
			if !reflect.DeepEqual(d.Display, tc.want) {
				t.Fatal("incorrect domain projection")
			}
			// Simulate an adapter returning an additional forbidden field.
			d.Display["credential_reference"] = "hidden-reference"
			f := &serviceBindingReadFixture{fakeRepo: newFakeRepo(), destinations: []domain.ServiceDestination{d}}
			h, err := NewHandler(testOrg, f, fakeAuthenticator{})
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{"/v1/services/svc-a/destination-bindings", "/v1/services/svc-a/destination-bindings/binding_1/revisions/2"} {
				for _, actor := range []domain.UserID{userAdmin, userViewer} {
					w := serve(h, req{method: "GET", path: path, user: actor})
					if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "hidden-") ||
						strings.Contains(w.Body.String(), `"locator"`) || strings.Contains(w.Body.String(), `"execution_connection_id"`) || strings.Contains(w.Body.String(), `"created_by"`) {
						t.Fatalf("leaky response: %d %s", w.Code, w.Body.String())
					}
					var item serviceDestinationResponse
					if strings.HasSuffix(path, "/destination-bindings") {
						var list []serviceDestinationResponse
						if json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list) != 1 {
							t.Fatal("invalid list")
						}
						item = list[0]
					} else if json.Unmarshal(w.Body.Bytes(), &item) != nil {
						t.Fatal("invalid detail")
					}
					if !reflect.DeepEqual(item.Display, tc.want) || item.Enabled || item.Revision != 2 {
						t.Fatalf("bad projection %+v", item)
					}
				}
				for _, actor := range []domain.UserID{userOtherDev, userApprover, userOutsider} {
					if w := serve(h, req{method: "GET", path: path, user: actor}); w.Code != 404 {
						t.Fatalf("unauthorized status %d", w.Code)
					}
				}
				for _, token := range []string{"", "lpm1.synthetic", workerToken} {
					if w := serve(h, req{method: "GET", path: path, header: map[string]string{"Authorization": "Bearer " + token}}); w.Code != 401 {
						t.Fatalf("nonhuman status %d", w.Code)
					}
				}
			}
			f.destinations[0].OrganizationID = "foreign"
			if w := serve(h, req{method: "GET", path: "/v1/services/svc-a/destination-bindings", user: userViewer}); w.Code != 500 {
				t.Fatal("foreign adapter result was not refused")
			}
		})
	}
}

func TestDestinationListPageQuery(t *testing.T) {
	for _, tc := range []struct {
		raw        string
		paged, bad bool
		limit      int
	}{
		{"", false, false, 25}, {"service_id=svc-a&enabled=false", false, false, 25},
		{"limit=1", true, false, 1}, {"limit=100&enabled=false&after=binding_1", true, false, 100}, {"after=binding_1", true, false, 25},
		{"limit=0", true, true, 0}, {"limit=101", true, true, 0}, {"limit=", true, true, 0}, {"after=", true, true, 0},
		{"limit=1&limit=2", true, true, 0}, {"limit=2&unknown=x", true, true, 0}, {"limit=2&service_id=a&service_id=b", true, true, 0},
		{"limit=2&enabled=no", true, true, 0}, {"after=%2Fforeign", true, true, 0},
	} {
		q, paged, err := parseDestinationListPage(tc.raw)
		if paged != tc.paged || (err != nil) != tc.bad || !tc.bad && q.Limit != tc.limit {
			t.Fatalf("%q: %+v %v %v", tc.raw, q, paged, err)
		}
	}
}

func TestRevisionFallbackMaximumCursor(t *testing.T) {
	_, h := newBindingFixture(t)
	id := mustCreate(t, h)
	w := serve(h, req{method: http.MethodGet, path: "/v1/destination-bindings/" + id + "/revisions?after_revision=9223372036854775807", user: userAdmin})
	if w.Code != 200 || bodyString(w) != `{"revisions":[],"next_after_revision":null}` {
		t.Fatalf("overflow cursor: %d %s", w.Code, bodyString(w))
	}
}

// The production adapter supports a batch read; the handler should not
// call GetDestinationBinding/GetDestinationBindingRevision per history row.
type batchRevisionFixture struct {
	*bindingRepo
	page  domain.DestinationRevisionPage
	calls int
}

func (f *batchRevisionFixture) ListDestinationBindingRevisionPage(_ context.Context, actor domain.UserID, org domain.OrganizationID, id domain.DestinationBindingID, after int64, limit int) (domain.DestinationRevisionPage, error) {
	f.calls++
	if actor != userAdmin || org != testOrg || id != "binding_batch" || after != 0 || limit != 1 {
		return domain.DestinationRevisionPage{}, domain.ErrAccessDenied
	}
	return f.page, nil
}

func TestOptimizedRevisionPageUsesBatchAdapter(t *testing.T) {
	base, _ := newBindingFixture(t)
	next := int64(1)
	rev := domain.DestinationBindingRevision{BindingID: "binding_batch", OrganizationID: testOrg, Revision: 1, CreatedBy: userAdmin, CreatedAt: epoch,
		DestinationBindingSettings: domain.DestinationBindingSettings{DestinationType: domain.DestinationECS, Enabled: true,
			Locator: map[string]string{"account_id": "123456789012", "region": "us-east-1", "cluster": "prod", "service": "api"}}}
	f := &batchRevisionFixture{bindingRepo: base, page: domain.DestinationRevisionPage{Revisions: []domain.DestinationBindingRevision{rev}, NextAfterRevision: &next}}
	h, err := NewHandler(testOrg, f, fakeAuthenticator{})
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/destination-bindings/binding_batch/revisions?limit=1"
	w := serve(h, req{method: "GET", path: path, user: userAdmin})
	if w.Code != 200 || f.calls != 1 || len(base.allCalls()) != 0 {
		t.Fatalf("batch not used: %d %s", w.Code, bodyString(w))
	}
	w = serve(h, req{method: "GET", path: path, user: userViewer})
	if w.Code != 403 || f.calls != 1 {
		t.Fatal("member reached administrator batch")
	}
	f.page.Revisions[0].OrganizationID = "foreign"
	w = serve(h, req{method: "GET", path: path, user: userAdmin})
	if w.Code != 500 || strings.Contains(w.Body.String(), "prod") {
		t.Fatal("foreign revision disclosed")
	}
}
