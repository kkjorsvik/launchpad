package api

import (
	"net/http"
	"sort"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

// currentUserResponse is intentionally a display projection of the
// authoritative snapshot, not the external identity or any session/token.
type currentUserResponse struct {
	UserID           domain.UserID           `json:"user_id"`
	Organization     organizationDisplay     `json:"organization"`
	OrganizationRole domain.OrganizationRole `json:"organization_role"`
}

type organizationDisplay struct {
	ID   domain.OrganizationID `json:"id"`
	Slug string                `json:"slug"`
	Name string                `json:"name"`
}

type environmentDisplay struct {
	ID   domain.EnvironmentID `json:"id"`
	Slug string               `json:"slug"`
	Name string               `json:"name"`
}

// consoleContext requires an active, unambiguous organization membership.
// loadAuthorizationContext also checks that the returned user and organization
// match the authenticated principal and the server-configured tenant.
func (h *Handler) consoleContext(w http.ResponseWriter, r *http.Request) (domain.AuthorizationContext, domain.OrganizationRole, bool) {
	snapshot, ok := h.loadAuthorizationContext(w, r)
	if !ok {
		return domain.AuthorizationContext{}, "", false
	}
	role, ok := activeOrganizationRole(snapshot)
	if !ok {
		writeError(w, http.StatusForbidden, "access_denied")
		return domain.AuthorizationContext{}, "", false
	}
	return snapshot, role, true
}

func (h *Handler) currentUser(w http.ResponseWriter, r *http.Request) {
	snapshot, role, ok := h.consoleContext(w, r)
	if !ok {
		return
	}
	org := snapshot.Organization
	writeJSON(w, http.StatusOK, currentUserResponse{
		UserID: snapshot.User.ID, OrganizationRole: role,
		Organization: organizationDisplay{ID: org.ID, Slug: org.Slug, Name: org.Name},
	})
}

// listEnvironmentMetadata projects only display names. Members may resolve
// environments of visible services, not environments granted to them through
// unrelated deployment/approval/log grants. The admin management endpoint
// and all environment capabilities remain unchanged.
func (h *Handler) listEnvironmentMetadata(w http.ResponseWriter, r *http.Request) {
	snapshot, role, ok := h.consoleContext(w, r)
	if !ok {
		return
	}
	visible := make(map[domain.EnvironmentID]bool)
	if role == domain.OrganizationAdmin {
		for _, environment := range snapshot.Environments {
			if environment.ID != "" && environment.OrganizationID == snapshot.Organization.ID {
				visible[environment.ID] = true
			}
		}
	} else {
		services := make(map[domain.ServiceID]bool)
		for _, service := range snapshot.Services {
			if domain.Authorize(snapshot, domain.AuthorizationRequest{
				Capability: domain.CapabilityViewService, ServiceID: service.ID,
			}) == nil {
				services[service.ID] = true
			}
		}
		for _, binding := range snapshot.ServiceEnvironments {
			if services[binding.ServiceID] && binding.EnvironmentID != "" {
				visible[binding.EnvironmentID] = true
			}
		}
	}

	// A duplicated ID (including a conflicting record from another
	// organization) is ambiguous and must not resolve to a display name.
	counts := make(map[domain.EnvironmentID]int)
	for _, environment := range snapshot.Environments {
		counts[environment.ID]++
	}
	environments := make([]environmentDisplay, 0, len(visible))
	for _, environment := range snapshot.Environments {
		if visible[environment.ID] && counts[environment.ID] == 1 && environment.OrganizationID == snapshot.Organization.ID {
			environments = append(environments, environmentDisplay{ID: environment.ID, Slug: environment.Slug, Name: environment.Name})
		}
	}
	sort.Slice(environments, func(i, j int) bool { return environments[i].ID < environments[j].ID })
	writeJSON(w, http.StatusOK, environments)
}
