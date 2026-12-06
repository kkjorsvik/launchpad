package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type CatalogReadRepository interface {
	GetVisibleRelease(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, domain.ReleaseID) (domain.Release, error)
	ListVisibleReleasePage(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, domain.ReleaseListQuery) (domain.ReleasePage, error)
	ListVisibleCatalogMetadata(context.Context, domain.UserID, domain.OrganizationID) (domain.CatalogMetadata, error)
}

func (h *Handler) getService(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	snapshot, _, ok := h.consoleContext(w, r)
	if !ok {
		return
	}
	id := domain.ServiceID(r.PathValue("serviceID"))
	if domain.Authorize(snapshot, domain.AuthorizationRequest{Capability: domain.CapabilityViewService, ServiceID: id}) != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	for _, service := range snapshot.Services {
		if service.ID == id {
			writeJSON(w, http.StatusOK, formatService(snapshot, service))
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found")
}

func formatService(snapshot domain.AuthorizationContext, service domain.Service) serviceResponse {
	return formatServiceState(domain.ProjectServiceState(snapshot, service))
}

func formatServiceState(state domain.ServiceState) serviceResponse {
	service := state.Service
	return serviceResponse{ID: service.ID, Revision: service.Revision, Slug: service.Slug, Name: service.Name,
		OwningTeamID: service.OwningTeamID, ProjectID: service.ProjectID,
		Environments: state.EnvironmentIDs, RequestableEnvironmentIDs: state.RequestableEnvironmentIDs}
}

func (h *Handler) catalogReader(w http.ResponseWriter, r *http.Request) (CatalogReadRepository, Principal, bool) {
	p, ok := principalFromContext(r.Context())
	if !ok || p.UserID == "" {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return nil, Principal{}, false
	}
	repo, ok := h.repository.(CatalogReadRepository)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "catalog_read_unavailable")
		return nil, Principal{}, false
	}
	return repo, p, true
}

func (h *Handler) getServiceRelease(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	repo, p, ok := h.catalogReader(w, r)
	if !ok {
		return
	}
	service, id := domain.ServiceID(r.PathValue("serviceID")), domain.ReleaseID(r.PathValue("releaseID"))
	release, err := repo.GetVisibleRelease(r.Context(), p.UserID, h.organizationID, service, id)
	if err != nil {
		writeCatalogReadError(w, err, true)
		return
	}
	if release.ID != id || release.ServiceID != service {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	writeJSON(w, http.StatusOK, formatRelease(release))
}

// Only explicit pagination parameters opt into the new response envelope.
// Existing clients which do not request pagination retain the legacy array.
func parseReleasePage(raw string) (domain.ReleaseListQuery, bool, error) {
	q, err := url.ParseQuery(raw)
	out := domain.ReleaseListQuery{Limit: domain.DefaultReleasePageLimit}
	if err != nil {
		return out, false, domain.ErrInvalidReleasePage
	}
	paged := q.Has("limit") || q.Has("after")
	if !paged {
		return out, false, nil
	}
	if !validQuery(q, map[string]bool{"limit": true, "after": true}) {
		return out, true, domain.ErrInvalidReleasePage
	}
	if q.Has("limit") {
		out.Limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil {
			return out, true, domain.ErrInvalidReleasePage
		}
	}
	if q.Has("after") {
		out.After = domain.ReleaseID(q.Get("after"))
		if !identifierPattern.MatchString(string(out.After)) {
			return out, true, domain.ErrInvalidReleasePage
		}
	}
	return out, true, out.Validate()
}

func (h *Handler) listReleaseHistoryPage(w http.ResponseWriter, r *http.Request, q domain.ReleaseListQuery) {
	repo, p, ok := h.catalogReader(w, r)
	if !ok {
		return
	}
	service := domain.ServiceID(r.PathValue("serviceID"))
	page, err := repo.ListVisibleReleasePage(r.Context(), p.UserID, h.organizationID, service, q)
	if err != nil {
		writeCatalogReadError(w, err, false)
		return
	}
	items := make([]releaseResponse, 0, len(page.Items))
	for _, release := range page.Items {
		if release.ServiceID != service {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		items = append(items, formatRelease(release))
	}
	writeJSON(w, http.StatusOK, struct {
		Items     []releaseResponse `json:"items"`
		NextAfter *domain.ReleaseID `json:"next_after"`
	}{items, page.NextAfter})
}

func (h *Handler) listCatalogMetadata(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	repo, p, ok := h.catalogReader(w, r)
	if !ok {
		return
	}
	metadata, err := repo.ListVisibleCatalogMetadata(r.Context(), p.UserID, h.organizationID)
	if err != nil {
		writeCatalogReadError(w, err, false)
		return
	}
	teams := make([]teamResponse, 0, len(metadata.Teams))
	for _, team := range metadata.Teams {
		if team.OrganizationID != h.organizationID {
			continue
		}
		teams = append(teams, teamResponse{ID: team.ID, Slug: team.Slug, Name: team.Name})
	}
	projects := make([]projectResponse, 0, len(metadata.Projects))
	for _, project := range metadata.Projects {
		if project.OrganizationID != h.organizationID {
			continue
		}
		projects = append(projects, projectResponse{ID: project.ID, Slug: project.Slug, Name: project.Name})
	}
	writeJSON(w, http.StatusOK, struct {
		Teams    []teamResponse    `json:"teams"`
		Projects []projectResponse `json:"projects"`
	}{teams, projects})
}

func writeCatalogReadError(w http.ResponseWriter, err error, detail bool) {
	switch {
	case errors.Is(err, domain.ErrInvalidReleasePage):
		writeError(w, http.StatusBadRequest, "invalid_query")
	case errors.Is(err, domain.ErrNotFound) && !detail:
		writeError(w, http.StatusUnauthorized, "authentication_required")
	default:
		writeManagementError(w, err)
	}
}
