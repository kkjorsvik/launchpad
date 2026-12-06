//go:build integration

package postgres

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestConsoleContextHTTP(t *testing.T) {
	f := newLifecycleFixture(t)
	s, ctx, org := f.store, f.ctx, f.organization
	if err := s.SetTeamMembership(ctx, f.admin.ID, org, f.team.ID, f.requester.ID, domain.TeamViewer, domain.MembershipActive); err != nil {
		t.Fatal(err)
	}
	otherTeam, err := s.CreateTeam(ctx, f.admin.ID, org, "other-team", "Other Team")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateService(ctx, f.admin.ID, org, otherTeam.ID, nil, []domain.EnvironmentID{f.unbound.ID}, "other-site", "Other Site"); err != nil {
		t.Fatal(err)
	}
	// Production bootstrap is single-org; seed only a foreign org for the
	// fixture. The human principal has no membership there.
	const foreign domain.OrganizationID = "org_foreign_console"
	if _, err := s.pool.Exec(ctx, `INSERT INTO organizations(id,slug,name,status,created_at) VALUES ($1,'foreign','Foreign','active',now())`, foreign); err != nil {
		t.Fatal(err)
	}
	// An administrator with membership in both still sees only the
	// configured tenant. An ordinary member cannot access the foreign one.
	if _, err := s.pool.Exec(ctx, `INSERT INTO organization_memberships(id,organization_id,user_id,role,status,created_at)
		VALUES ('foreign-console-admin',$1,$2,'admin','active',now())`, foreign, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	foreignEnv, err := s.CreateEnvironment(ctx, f.admin.ID, foreign, "foreign-env", "Foreign Environment", domain.ApprovalNotRequired)
	if err != nil {
		t.Fatal(err)
	}
	auth := machineHTTPHumanAuth{admin: f.admin.ID, member: f.requester.ID}
	handler, err := api.NewHandler(org, s, auth)
	if err != nil {
		t.Fatal(err)
	}
	foreignHandler, err := api.NewHandler(foreign, s, auth)
	if err != nil {
		t.Fatal(err)
	}
	request := func(h http.Handler, path, bearer string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s HTTP %d want %d: %s", path, w.Code, want, w.Body.String())
		}
		return w
	}
	for _, tc := range []struct {
		credential string
		id         domain.UserID
		role       string
	}{
		{"synthetic-admin", f.admin.ID, "admin"}, {"synthetic-member", f.requester.ID, "member"},
	} {
		w := request(handler, "/v1/me", tc.credential, 200)
		var got struct {
			UserID       domain.UserID `json:"user_id"`
			Role         string        `json:"organization_role"`
			Organization struct {
				ID         domain.OrganizationID
				Slug, Name string
			} `json:"organization"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.UserID != tc.id || got.Role != tc.role ||
			got.Organization.ID != org || got.Organization.Slug != "lifecycle" || got.Organization.Name != "Lifecycle Tests" {
			t.Fatalf("unexpected current-user context: %s", w.Body.String())
		}
	}
	envs := func(h http.Handler, credential string) map[domain.EnvironmentID]string {
		t.Helper()
		w := request(h, "/v1/environment-metadata", credential, 200)
		var got []struct {
			ID   domain.EnvironmentID
			Name string
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got == nil {
			t.Fatalf("invalid metadata: %s", w.Body.String())
		}
		result := make(map[domain.EnvironmentID]string)
		for _, e := range got {
			result[e.ID] = e.Name
		}
		return result
	}
	if got := envs(handler, "synthetic-admin"); len(got) != 4 || got[f.unbound.ID] != f.unbound.Name {
		t.Fatalf("admin metadata: %v", got)
	}
	if got := envs(handler, "synthetic-member"); len(got) != 3 || got[f.required.ID] != f.required.Name || got[f.independent.ID] != f.independent.Name || got[f.notRequired.ID] != f.notRequired.Name {
		t.Fatalf("member metadata: %v", got)
	}
	if got := envs(foreignHandler, "synthetic-admin"); len(got) != 1 || got[foreignEnv.ID] != foreignEnv.Name {
		t.Fatalf("foreign admin metadata: %v", got)
	}
	request(handler, "/v1/environments", "synthetic-member", 403)
	for _, path := range []string{"/v1/me", "/v1/environment-metadata"} {
		request(handler, path, "", 401)
		request(foreignHandler, path, "synthetic-member", 401)
	}
	// A member with environment grants but no service membership sees no
	// display names. Removing team membership takes effect on the next read.
	if err := s.SetTeamMembership(ctx, f.admin.ID, org, f.team.ID, f.requester.ID, domain.TeamViewer, domain.MembershipSuspended); err != nil {
		t.Fatal(err)
	}
	if got := envs(handler, "synthetic-member"); len(got) != 0 {
		t.Fatalf("suspended team membership leaked: %v", got)
	}
	request(handler, "/v1/me", "synthetic-member", 200)
	if err := s.SetOrganizationMembership(ctx, f.admin.ID, org, f.requester.ID, domain.OrganizationMember, domain.MembershipSuspended); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/me", "/v1/environment-metadata"} {
		request(handler, path, "synthetic-member", 401)
	}
}
