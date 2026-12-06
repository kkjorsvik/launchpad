package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type ServiceDestinationRepository interface {
	ListVisibleServiceDestinations(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID) ([]domain.ServiceDestination, error)
	GetVisibleServiceDestinationRevision(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, domain.DestinationBindingID, int64) (domain.ServiceDestination, error)
}

type DestinationBindingPager interface {
	ListDestinationBindingPage(context.Context, domain.UserID, domain.OrganizationID, domain.DestinationBindingListQuery) (domain.DestinationBindingPage, error)
}

type DestinationRevisionPager interface {
	ListDestinationBindingRevisionPage(context.Context, domain.UserID, domain.OrganizationID, domain.DestinationBindingID, int64, int) (domain.DestinationRevisionPage, error)
}

type serviceDestinationResponse struct {
	ID                domain.DestinationBindingID `json:"id"`
	ServiceID         domain.ServiceID            `json:"service_id"`
	EnvironmentID     domain.EnvironmentID        `json:"environment_id"`
	Revision          int64                       `json:"revision"`
	DestinationType   domain.DestinationType      `json:"destination_type"`
	Enabled           bool                        `json:"enabled"`
	Display           map[string]string           `json:"display"`
	RevisionCreatedAt time.Time                   `json:"revision_created_at"`
}

// Project a closed response even if an adapter accidentally returns extra
// display keys. The full administrator DTO is never used for these routes.
func (h *Handler) serviceDestinationResponse(d domain.ServiceDestination, service domain.ServiceID) (serviceDestinationResponse, bool) {
	if d.OrganizationID != h.organizationID || d.ServiceID != service || !identifierPattern.MatchString(string(d.ID)) ||
		!identifierPattern.MatchString(string(d.EnvironmentID)) || d.Revision < 1 {
		return serviceDestinationResponse{}, false
	}
	display := domain.DestinationDisplay(d.DestinationType, d.Display)
	expected := 2
	switch d.DestinationType {
	case domain.DestinationKubernetes:
		expected = 3
	case domain.DestinationECS, domain.DestinationS3:
	default:
		return serviceDestinationResponse{}, false
	}
	if len(display) != expected {
		return serviceDestinationResponse{}, false
	}
	return serviceDestinationResponse{ID: d.ID, ServiceID: d.ServiceID, EnvironmentID: d.EnvironmentID, Revision: d.Revision,
		DestinationType: d.DestinationType, Enabled: d.Enabled, Display: display, RevisionCreatedAt: d.RevisionCreatedAt}, true
}

func (h *Handler) serviceDestinationReader(w http.ResponseWriter, r *http.Request) (ServiceDestinationRepository, Principal, domain.ServiceID, bool) {
	p, ok := principalFromContext(r.Context())
	if !ok || p.UserID == "" {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return nil, Principal{}, "", false
	}
	if r.URL.RawQuery != "" {
		writeError(w, http.StatusBadRequest, "invalid_filter")
		return nil, Principal{}, "", false
	}
	service := domain.ServiceID(r.PathValue("serviceID"))
	if !identifierPattern.MatchString(string(service)) {
		writeError(w, http.StatusNotFound, "not_found")
		return nil, Principal{}, "", false
	}
	repo, ok := h.repository.(ServiceDestinationRepository)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "destination_bindings_unavailable")
		return nil, Principal{}, "", false
	}
	return repo, p, service, true
}

func (h *Handler) listServiceDestinations(w http.ResponseWriter, r *http.Request) {
	repo, p, service, ok := h.serviceDestinationReader(w, r)
	if !ok {
		return
	}
	bindings, err := repo.ListVisibleServiceDestinations(r.Context(), p.UserID, h.organizationID, service)
	if err != nil {
		writeBindingError(w, err)
		return
	}
	out := make([]serviceDestinationResponse, 0, len(bindings))
	for _, b := range bindings {
		item, ok := h.serviceDestinationResponse(b, service)
		if !ok {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) getServiceDestinationRevision(w http.ResponseWriter, r *http.Request) {
	repo, p, service, ok := h.serviceDestinationReader(w, r)
	if !ok {
		return
	}
	id, valid := bindingIDFromPath(r)
	if !valid {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	revision, err := strconv.ParseInt(r.PathValue("revision"), 10, 64)
	if err != nil || revision < 1 {
		writeError(w, http.StatusBadRequest, "invalid_revision")
		return
	}
	d, err := repo.GetVisibleServiceDestinationRevision(r.Context(), p.UserID, h.organizationID, service, id, revision)
	if err != nil {
		writeBindingError(w, err)
		return
	}
	out, ok := h.serviceDestinationResponse(d, service)
	if !ok || d.ID != id || d.Revision != revision {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func parseDestinationListPage(raw string) (domain.DestinationBindingListQuery, bool, error) {
	out := domain.DestinationBindingListQuery{Limit: domain.DefaultDestinationPageLimit}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return out, false, domain.ErrInvalidDestinationPagination
	}
	paged := q.Has("limit") || q.Has("after")
	if !paged {
		return out, false, nil
	}
	if !validQuery(q, map[string]bool{"service_id": true, "environment_id": true, "enabled": true, "limit": true, "after": true}) {
		return out, true, domain.ErrInvalidDestinationPagination
	}
	for _, key := range []string{"service_id", "environment_id", "after"} {
		if v := q.Get(key); v != "" && !identifierPattern.MatchString(v) {
			return out, true, domain.ErrInvalidDestinationPagination
		}
	}
	out.ServiceID = domain.ServiceID(q.Get("service_id"))
	out.EnvironmentID = domain.EnvironmentID(q.Get("environment_id"))
	out.After = domain.DestinationBindingID(q.Get("after"))
	if enabled := q.Get("enabled"); enabled != "" {
		if enabled != "true" && enabled != "false" {
			return out, true, domain.ErrInvalidDestinationPagination
		}
		value := enabled == "true"
		out.Enabled = &value
	}
	if q.Has("limit") {
		out.Limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil {
			return out, true, domain.ErrInvalidDestinationPagination
		}
	}
	return out, true, out.Validate()
}

func (h *Handler) listDestinationBindingPage(w http.ResponseWriter, r *http.Request, actor domain.UserID, repository DestinationBindingRepository, q domain.DestinationBindingListQuery) {
	pager, ok := repository.(DestinationBindingPager)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "destination_bindings_unavailable")
		return
	}
	page, err := pager.ListDestinationBindingPage(r.Context(), actor, h.organizationID, q)
	if err != nil {
		writeBindingError(w, err)
		return
	}
	out := make([]destinationBindingResponse, 0, len(page.Items))
	if len(page.Items) > q.Limit || page.NextAfter != nil && (len(page.Items) != q.Limit || *page.NextAfter != page.Items[len(page.Items)-1].ID) {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	for _, b := range page.Items {
		if !h.bindingIsSound(b) || (q.ServiceID != "" && b.ServiceID != q.ServiceID) || (q.EnvironmentID != "" && b.EnvironmentID != q.EnvironmentID) || (q.Enabled != nil && b.Current.Enabled != *q.Enabled) {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		out = append(out, bindingResponse(b))
	}
	writeJSON(w, http.StatusOK, struct {
		Items     []destinationBindingResponse `json:"items"`
		NextAfter *domain.DestinationBindingID `json:"next_after"`
	}{out, page.NextAfter})
}

func (h *Handler) writeRevisionPage(w http.ResponseWriter, id domain.DestinationBindingID, after int64, limit int64, page domain.DestinationRevisionPage) {
	out := destinationBindingRevisionPage{Revisions: make([]destinationBindingRevisionResponse, 0, len(page.Revisions)), NextAfterRevision: page.NextAfterRevision}
	if int64(len(page.Revisions)) > limit || page.NextAfterRevision != nil && (int64(len(page.Revisions)) != limit || *page.NextAfterRevision != page.Revisions[len(page.Revisions)-1].Revision) {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	for i, item := range page.Revisions {
		if item.Revision <= after || !h.revisionIsSound(item, id, after+int64(i)+1) {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		out.Revisions = append(out.Revisions, revisionResponse(item))
	}
	writeJSON(w, http.StatusOK, out)
}
