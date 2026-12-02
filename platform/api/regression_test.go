package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

// GET /v1/teams must not trust the first organization membership in the
// snapshot, nor list teams for a caller whose account or membership is not active.
func TestListTeamsRequiresAnActiveMember(t *testing.T) {
	cases := map[string]func(*domain.AuthorizationContext){
		"no organization membership":         func(s *domain.AuthorizationContext) { s.OrganizationMemberships = nil },
		"suspended administrator membership": func(s *domain.AuthorizationContext) { s.OrganizationMemberships[0].Status = domain.MembershipSuspended },
		"suspended user":                     func(s *domain.AuthorizationContext) { s.User.Status = domain.UserSuspended },
		"deactivated user":                   func(s *domain.AuthorizationContext) { s.User.Status = domain.UserDeactivated },
		"archived organization":              func(s *domain.AuthorizationContext) { s.Organization.Status = domain.OrganizationArchived },
		"duplicate organization membership": func(s *domain.AuthorizationContext) {
			s.OrganizationMemberships = append(s.OrganizationMemberships, s.OrganizationMemberships[0])
		},
	}
	for name, mutate := range cases {
		for _, user := range []domain.UserID{userAdmin, userDev} {
			f := newFixture(t)
			f.repo.mutateSnapshot = mutate
			response := f.do(req{method: "GET", path: "/v1/teams", user: user})
			body := bodyString(response)
			if strings.Contains(body, "team-") {
				t.Errorf("%s as %s: team listing leaked to an inactive caller: %d %s", name, user, response.Code, body)
			}
			if response.Code == http.StatusOK && body != "[]" {
				t.Errorf("%s as %s: %d %s", name, user, response.Code, body)
			}
		}
	}
}

// A JSON null or empty object decodes to zero values; team and project creation
// must reject them before storage.
func TestTeamAndProjectCreationRejectEmptyFields(t *testing.T) {
	for _, path := range []string{"/v1/teams", "/v1/projects"} {
		for _, body := range []string{`null`, `{}`, `{"slug":"","name":"x"}`, `{"slug":"x","name":""}`, `{"slug":"x","name":"   "}`} {
			f := newFixture(t)
			response := f.do(req{method: "POST", path: path, body: body, user: userAdmin})
			if response.Code != http.StatusBadRequest || len(f.repo.mutations()) != 0 {
				t.Errorf("%s %s: status %d, mutations %+v", path, body, response.Code, f.repo.mutations())
			}
		}
	}
}

// Another user's membership listed first must not grant the caller their role.
func TestListTeamsIgnoresOtherUsersMemberships(t *testing.T) {
	f := newFixture(t)
	f.repo.mutateSnapshot = func(s *domain.AuthorizationContext) {
		s.OrganizationMemberships = append([]domain.OrganizationMembership{{ID: "x", OrganizationID: testOrg, UserID: "someone-else",
			Role: domain.OrganizationAdmin, Status: domain.MembershipActive}}, s.OrganizationMemberships...)
		s.TeamMemberships = append(s.TeamMemberships, domain.Membership{ID: "tm-x", TeamID: "team-b", UserID: "someone-else",
			Role: domain.TeamOwner, Status: domain.MembershipActive})
	}
	body := bodyString(f.do(req{method: "GET", path: "/v1/teams", user: userDev}))
	if strings.Contains(body, "team-b") || !strings.Contains(body, "team-a") {
		t.Errorf("developer saw %s", body)
	}
}
