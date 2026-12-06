package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestCurrentUserConsoleContext(t *testing.T) {
	for _, tc := range []struct {
		user domain.UserID
		role domain.OrganizationRole
	}{
		{userAdmin, domain.OrganizationAdmin},
		{userDev, domain.OrganizationMember},
		{userViewer, domain.OrganizationMember},
		{userOutsider, domain.OrganizationMember},
		{userApprover, domain.OrganizationMember},
	} {
		t.Run(string(tc.user), func(t *testing.T) {
			f := newFixture(t)
			f.repo.mutateSnapshot = func(s *domain.AuthorizationContext) {
				s.User.IdentityIssuer, s.User.IdentitySubject, s.User.Email = "private-issuer", "private-subject", "private-email"
			}
			w := f.do(req{method: "GET", path: "/v1/me", user: tc.user})
			want := currentUserResponse{UserID: tc.user, OrganizationRole: tc.role,
				Organization: organizationDisplay{ID: testOrg, Slug: "acme", Name: "Acme"}}
			if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d headers=%v", w.Code, w.Header())
			}
			b, _ := json.Marshal(want)
			if bodyString(w) != string(b) || len(f.repo.allCalls()) != 0 || f.repo.loadCount() != 1 {
				t.Fatalf("unexpected response or repository calls: %s", bodyString(w))
			}
		})
	}
}

func TestConsoleEnvironmentMetadataVisibility(t *testing.T) {
	for _, tc := range []struct {
		user domain.UserID
		ids  []domain.EnvironmentID
	}{
		{userAdmin, []domain.EnvironmentID{"env-dev", "env-prod", "env-unbound"}},
		{userOwner, []domain.EnvironmentID{"env-dev", "env-prod"}},
		{userDev, []domain.EnvironmentID{"env-dev", "env-prod"}},
		{userViewer, []domain.EnvironmentID{"env-dev", "env-prod"}},
		{userOtherDev, []domain.EnvironmentID{"env-dev"}},
		{userOutsider, []domain.EnvironmentID{}},
		{userApprover, []domain.EnvironmentID{}}, // direct approve grant does not imply service.view
	} {
		t.Run(string(tc.user), func(t *testing.T) {
			f := newFixture(t)
			f.repo.mutateSnapshot = func(s *domain.AuthorizationContext) {
				s.Environments = append(s.Environments, domain.Environment{ID: "env-unbound", OrganizationID: testOrg, Slug: "unbound", Name: "Unbound"},
					domain.Environment{ID: "env-foreign", OrganizationID: "foreign", Slug: "foreign", Name: "Foreign"})
				s.ServiceEnvironments = append(s.ServiceEnvironments, domain.ServiceEnvironment{ServiceID: "svc-a", EnvironmentID: "env-foreign"})
			}
			w := f.do(req{method: "GET", path: "/v1/environment-metadata", user: tc.user})
			var got []environmentDisplay
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got == nil || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("bad response: %d %s", w.Code, bodyString(w))
			}
			ids := make([]domain.EnvironmentID, 0, len(got))
			for _, e := range got {
				ids = append(ids, e.ID)
				if e.Name == "" || e.Slug == "" {
					t.Fatal("missing display metadata")
				}
			}
			expected, _ := json.Marshal(got)
			if !reflect.DeepEqual(ids, tc.ids) || string(expected) != bodyString(w) || len(f.repo.allCalls()) != 0 || f.repo.loadCount() != 1 {
				t.Fatalf("unexpected visibility or response: %+v", got)
			}
			// The admin endpoint remains protected.
			if tc.user != userAdmin {
				if w := f.do(req{method: "GET", path: "/v1/environments", user: tc.user}); w.Code != 403 {
					t.Fatal("admin endpoint exposed")
				}
			}
		})
	}
}

func TestConsoleContextDeniesUnauthorizedAndInconsistentSnapshots(t *testing.T) {
	for _, path := range []string{"/v1/me", "/v1/environment-metadata"} {
		for _, tc := range []struct {
			name      string
			user      domain.UserID
			mutate    func(*domain.AuthorizationContext)
			headers   map[string]string
			code      int
			errorCode string
		}{
			{"anonymous", "", nil, nil, 401, "authentication_required"},
			{"unlinked", userGhost, nil, nil, 401, "authentication_required"},
			{"suspended user", userSuspend, nil, nil, 403, "access_denied"},
			{"machine", "", nil, map[string]string{"Authorization": "Bearer lpm1.synthetic"}, 401, "authentication_required"},
			{"worker", "", nil, map[string]string{"Authorization": "Bearer " + workerToken}, 401, "authentication_required"},
			{"internal auth error", "", nil, map[string]string{"Authorization": "Bearer boom"}, 500, "internal_error"},
			{"foreign tenant", userAdmin, func(s *domain.AuthorizationContext) { s.Organization.ID = "foreign" }, nil, 401, "authentication_required"},
			{"mismatched principal", userAdmin, func(s *domain.AuthorizationContext) { s.User.ID = userDev }, nil, 401, "authentication_required"},
			{"inactive organization", userAdmin, func(s *domain.AuthorizationContext) { s.Organization.Status = "disabled" }, nil, 403, "access_denied"},
			{"missing membership", userAdmin, func(s *domain.AuthorizationContext) { s.OrganizationMemberships = nil }, nil, 403, "access_denied"},
			{"ambiguous membership", userAdmin, func(s *domain.AuthorizationContext) {
				s.OrganizationMemberships = append(s.OrganizationMemberships, s.OrganizationMemberships[0])
			}, nil, 403, "access_denied"},
			{"suspended membership", userAdmin, func(s *domain.AuthorizationContext) { s.OrganizationMemberships[0].Status = domain.MembershipSuspended }, nil, 403, "access_denied"},
			{"unknown role", userAdmin, func(s *domain.AuthorizationContext) { s.OrganizationMemberships[0].Role = "unknown" }, nil, 403, "access_denied"},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				f := newFixture(t)
				f.repo.mutateSnapshot = tc.mutate
				w := f.do(req{method: "GET", path: path, user: tc.user, header: tc.headers})
				expected, _ := json.Marshal(errorResponse{Error: tc.errorCode})
				if w.Code != tc.code || bodyString(w) != string(expected) || len(f.repo.allCalls()) != 0 {
					t.Fatalf("status=%d body=%s want=%d %s", w.Code, bodyString(w), tc.code, expected)
				}
			})
		}
		for _, method := range []string{"POST", "PUT", "DELETE"} {
			f := newFixture(t)
			if w := f.do(req{method: method, path: path, user: userAdmin}); w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
				t.Fatalf("unexpected mutation status %d", w.Code)
			}
		}
	}
}

func TestConsoleEnvironmentMetadataRejectsAmbiguousEnvironment(t *testing.T) {
	f := newFixture(t)
	f.repo.mutateSnapshot = func(s *domain.AuthorizationContext) {
		foreign := s.Environments[0]
		foreign.OrganizationID = "foreign"
		s.Environments = append(s.Environments, foreign)
	}
	w := f.do(req{method: "GET", path: "/v1/environment-metadata", user: userDev})
	if w.Code != 200 || bodyString(w) != `[{"id":"env-prod","slug":"prod","name":"Prod"}]` {
		t.Fatalf("ambiguous metadata disclosed: %s", bodyString(w))
	}
}

func TestConsoleContextWithBrowserSessions(t *testing.T) {
	t.Run("generic OIDC", func(t *testing.T) {
		f := newBrowserFixture(t, nil)
		f.login()
		for _, path := range []string{"/v1/me", "/v1/environment-metadata"} {
			resp, body := f.get(path)
			if resp.StatusCode != 200 {
				t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
			}
		}
	})
	t.Run("WorkOS", func(t *testing.T) {
		f := newSessionFixture(t)
		sealed := f.sealedSession(t, f.token(nil))
		for _, path := range []string{"/v1/me", "/v1/environment-metadata"} {
			w := f.browser("GET", path, "", []*http.Cookie{cookie(workOSSessionCookie, sealed)}, nil)
			if w.Code != 200 {
				t.Fatalf("%s: %d %s", path, w.Code, bodyString(w))
			}
		}
	})
}

func TestConsoleContextDoesNotAcceptTenantOrActorSelectors(t *testing.T) {
	f := newFixture(t)
	for _, path := range []string{"/v1/me", "/v1/environment-metadata"} {
		base := f.do(req{method: "GET", path: path, user: userDev})
		attempt := f.do(req{method: "GET", path: path + "?organization_id=foreign&user_id=u-admin", user: userDev,
			header: map[string]string{"X-Organization-ID": "foreign", "X-User-ID": "u-admin"}})
		if base.Code != 200 || attempt.Code != 200 || bodyString(base) != bodyString(attempt) {
			t.Fatal("caller selected actor or tenant")
		}
	}
}
