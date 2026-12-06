package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestReleasePageQueryCompatibility(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		paged bool
		limit int
		after domain.ReleaseID
		bad   bool
	}{
		{"", false, 25, "", false},
		{"legacy=ignored", false, 25, "", false},
		{"limit=1", true, 1, "", false},
		{"limit=100", true, 100, "", false},
		{"after=rel_abc", true, 25, "rel_abc", false},
		{"limit=7&after=rel_abc", true, 7, "rel_abc", false},
		{"limit=0", true, 0, "", true},
		{"limit=101", true, 0, "", true},
		{"limit=-1", true, 0, "", true},
		{"limit=", true, 0, "", true},
		{"limit=abc", true, 0, "", true},
		{"limit=1&limit=2", true, 0, "", true},
		{"after=", true, 0, "", true},
		{"after=a&after=b", true, 0, "", true},
		{"after=%2Fforeign", true, 0, "", true},
		{"limit=2&unknown=x", true, 0, "", true},
		{"limit=%ZZ", false, 0, "", true},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			q, paged, err := parseReleasePage(tc.raw)
			if (err != nil) != tc.bad || paged != tc.paged {
				t.Fatalf("paged=%v err=%v", paged, err)
			}
			if !tc.bad && (q.Limit != tc.limit || q.After != tc.after) {
				t.Fatalf("query=%+v", q)
			}
		})
	}
}

func TestServiceDetailExistingVisibility(t *testing.T) {
	for _, tc := range []struct {
		user    domain.UserID
		service string
		want    int
	}{
		{userAdmin, "svc-a", 200}, {userViewer, "svc-a", 200}, {userOtherDev, "svc-a", 404},
		{userApprover, "svc-a", 404}, {userAdmin, "missing", 404}, {userAdmin, "svc-foreign", 404},
		{userSuspend, "svc-a", 403}, {userGhost, "svc-a", 401}, {"", "svc-a", 401},
	} {
		t.Run(string(tc.user)+tc.service, func(t *testing.T) {
			f := newFixture(t)
			f.repo.mutateSnapshot = func(s *domain.AuthorizationContext) {
				s.Services = append(s.Services, domain.Service{ID: "svc-foreign", OrganizationID: "foreign", OwningTeamID: "team-a"})
			}
			w := f.do(req{method: "GET", path: "/v1/services/" + tc.service, user: tc.user})
			if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status %d body %s", w.Code, bodyString(w))
			}
			if tc.want == 200 {
				var list []serviceResponse
				var detail serviceResponse
				l := f.do(req{method: "GET", path: "/v1/services", user: tc.user})
				if json.Unmarshal(l.Body.Bytes(), &list) != nil || json.Unmarshal(w.Body.Bytes(), &detail) != nil {
					t.Fatal("bad JSON")
				}
				found := false
				for _, s := range list {
					if s.ID == detail.ID && reflect.DeepEqual(s, detail) {
						found = true
					}
				}
				if !found {
					t.Fatal("detail differs from legacy list")
				}
			}
		})
	}
}

func TestCatalogReadRoutesRejectNonHumanCredentials(t *testing.T) {
	for _, path := range []string{"/v1/services/svc-a", "/v1/services/svc-a/releases/rel-1", "/v1/services/svc-a/releases?limit=1", "/v1/catalog-metadata"} {
		for _, token := range []string{"", "lpm1.synthetic", workerToken} {
			f := newFixture(t)
			r := req{method: "GET", path: path, header: map[string]string{"Authorization": "Bearer " + token}}
			if w := f.do(r); w.Code != http.StatusUnauthorized || f.repo.loadCount() != 0 {
				t.Fatalf("%s: %d", path, w.Code)
			}
		}
	}
}

func TestCatalogNewReadRoutesRejectUnrecognizedQuery(t *testing.T) {
	for _, path := range []string{"/v1/services/svc-a", "/v1/services/svc-a/releases/rel-1", "/v1/catalog-metadata"} {
		f := newFixture(t)
		w := f.do(req{method: "GET", path: path + "?organization_id=foreign", user: userAdmin})
		if w.Code != 400 || bodyString(w) != `{"error":"invalid_query"}` || f.repo.loadCount() != 0 {
			t.Fatalf("%s %d %s", path, w.Code, bodyString(w))
		}
	}
}
