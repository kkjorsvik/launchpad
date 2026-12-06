package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/kkjorsvik/launchpad/platform/destinations"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// DestinationBindingRepository is the persistence contract for trusted
// destination bindings. It is separate from ManagementRepository so existing
// adapters keep serving their current routes. Every method authorizes the
// actor as an active organization administrator itself; the HTTP layer checks
// the same capability first and never relaxes it.
type DestinationBindingRepository interface {
	CreateDestinationBinding(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, domain.EnvironmentID, domain.DestinationBindingSettings) (domain.DestinationBinding, error)
	ListDestinationBindings(context.Context, domain.UserID, domain.OrganizationID) ([]domain.DestinationBinding, error)
	GetDestinationBinding(context.Context, domain.UserID, domain.OrganizationID, domain.DestinationBindingID) (domain.DestinationBinding, error)
	GetDestinationBindingRevision(context.Context, domain.UserID, domain.OrganizationID, domain.DestinationBindingID, int64) (domain.DestinationBindingRevision, error)
	ReviseDestinationBinding(context.Context, domain.UserID, domain.OrganizationID, domain.DestinationBindingID, int64, domain.DestinationBindingSettings) (domain.DestinationBinding, error)
	DisableDestinationBinding(context.Context, domain.UserID, domain.OrganizationID, domain.DestinationBindingID, int64) (domain.DestinationBinding, error)
}

const (
	revisionPageDefault = 50
	revisionPageMax     = 200
)

var identifierPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,200}$`)

// destinationSettingsInput is the closed, client-supplied part of a binding
// revision. Fields the server owns (IDs of the binding, organization, actors,
// timestamps, revision numbers) cannot be supplied: unknown fields are rejected.
type destinationSettingsInput struct {
	DestinationType       domain.DestinationType       `json:"destination_type"`
	Locator               map[string]string            `json:"locator"`
	ExecutionConnectionID *domain.ProviderConnectionID `json:"execution_connection_id"`
	Enabled               *bool                        `json:"enabled"`
}

type createDestinationBindingInput struct {
	ServiceID     domain.ServiceID     `json:"service_id"`
	EnvironmentID domain.EnvironmentID `json:"environment_id"`
	destinationSettingsInput
}

type reviseDestinationBindingInput struct {
	ExpectedRevision *int64 `json:"expected_revision"`
	destinationSettingsInput
}

type disableDestinationBindingInput struct {
	ExpectedRevision *int64 `json:"expected_revision"`
}

type destinationBindingResponse struct {
	ID                    domain.DestinationBindingID  `json:"id"`
	OrganizationID        domain.OrganizationID        `json:"organization_id"`
	ServiceID             domain.ServiceID             `json:"service_id"`
	EnvironmentID         domain.EnvironmentID         `json:"environment_id"`
	Revision              int64                        `json:"revision"`
	DestinationType       domain.DestinationType       `json:"destination_type"`
	Locator               map[string]string            `json:"locator"`
	ExecutionConnectionID *domain.ProviderConnectionID `json:"execution_connection_id"`
	Enabled               bool                         `json:"enabled"`
	CreatedBy             domain.UserID                `json:"created_by"`
	CreatedAt             time.Time                    `json:"created_at"`
	UpdatedBy             domain.UserID                `json:"updated_by"`
	UpdatedAt             time.Time                    `json:"updated_at"`
}

type destinationBindingRevisionResponse struct {
	BindingID             domain.DestinationBindingID  `json:"binding_id"`
	OrganizationID        domain.OrganizationID        `json:"organization_id"`
	Revision              int64                        `json:"revision"`
	DestinationType       domain.DestinationType       `json:"destination_type"`
	Locator               map[string]string            `json:"locator"`
	ExecutionConnectionID *domain.ProviderConnectionID `json:"execution_connection_id"`
	Enabled               bool                         `json:"enabled"`
	CreatedBy             domain.UserID                `json:"created_by"`
	CreatedAt             time.Time                    `json:"created_at"`
}

type destinationBindingRevisionPage struct {
	Revisions         []destinationBindingRevisionResponse `json:"revisions"`
	NextAfterRevision *int64                               `json:"next_after_revision"`
}

func bindingResponse(b domain.DestinationBinding) destinationBindingResponse {
	return destinationBindingResponse{ID: b.ID, OrganizationID: b.OrganizationID, ServiceID: b.ServiceID, EnvironmentID: b.EnvironmentID,
		Revision: b.Current.Revision, DestinationType: b.Current.DestinationType, Locator: b.Current.Locator,
		ExecutionConnectionID: b.Current.ExecutionConnectionID, Enabled: b.Current.Enabled,
		CreatedBy: b.CreatedBy, CreatedAt: b.CreatedAt, UpdatedBy: b.Current.CreatedBy, UpdatedAt: b.Current.CreatedAt}
}

func revisionResponse(r domain.DestinationBindingRevision) destinationBindingRevisionResponse {
	return destinationBindingRevisionResponse{BindingID: r.BindingID, OrganizationID: r.OrganizationID, Revision: r.Revision,
		DestinationType: r.DestinationType, Locator: r.Locator, ExecutionConnectionID: r.ExecutionConnectionID,
		Enabled: r.Enabled, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt}
}

// bindingIsSound is defense in depth: a repository adapter bug must never leak
// another organization's data or serialize a malformed destination.
func (h *Handler) bindingIsSound(b domain.DestinationBinding) bool {
	return b.OrganizationID == h.organizationID && b.ID != "" && b.ServiceID != "" && b.EnvironmentID != "" &&
		b.Current.BindingID == b.ID && b.Current.OrganizationID == h.organizationID && b.Current.Revision >= 1 &&
		destinations.Validate(b.Current.DestinationBindingSettings) == nil
}

func (h *Handler) revisionIsSound(r domain.DestinationBindingRevision, id domain.DestinationBindingID, revision int64) bool {
	return r.BindingID == id && r.OrganizationID == h.organizationID && r.Revision == revision &&
		destinations.Validate(r.DestinationBindingSettings) == nil
}

func (h *Handler) registerDestinationBindingRoutes(mux *http.ServeMux, authenticator Authenticator) {
	for route, handler := range map[string]http.HandlerFunc{
		"GET /v1/services/{serviceID}/destination-bindings":                                  h.listServiceDestinations,
		"GET /v1/services/{serviceID}/destination-bindings/{bindingID}/revisions/{revision}": h.getServiceDestinationRevision,
		"POST /v1/destination-bindings":                                                      h.createDestinationBinding,
		"GET /v1/destination-bindings":                                                       h.listDestinationBindings,
		"GET /v1/destination-bindings/{bindingID}":                                           h.getDestinationBinding,
		"PUT /v1/destination-bindings/{bindingID}":                                           h.reviseDestinationBinding,
		"POST /v1/destination-bindings/{bindingID}/disable":                                  h.disableDestinationBinding,
		"GET /v1/destination-bindings/{bindingID}/revisions":                                 h.listDestinationBindingRevisions,
		"GET /v1/destination-bindings/{bindingID}/revisions/{revision}":                      h.getDestinationBindingRevision,
	} {
		mux.Handle(route, RequireAuthentication(authenticator, handler))
	}
}

// bindingScope authorizes the caller as an organization administrator (the
// same capability that guards provider connections) and resolves the optional
// repository. Non-administrators never reach persistence.
func (h *Handler) bindingScope(w http.ResponseWriter, r *http.Request) (domain.UserID, DestinationBindingRepository, bool) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return "", nil, false
	}
	repository, ok := h.repository.(DestinationBindingRepository)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "destination_bindings_unavailable")
		return "", nil, false
	}
	return principal.UserID, repository, true
}

func writeBindingError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidDestinationPagination):
		writeError(w, http.StatusBadRequest, "invalid_pagination")
	case errors.Is(err, domain.ErrInvalidDestinationBinding):
		writeError(w, http.StatusBadRequest, "invalid_destination_binding")
	case errors.Is(err, domain.ErrUnsupportedExecutionConnection):
		writeError(w, http.StatusUnprocessableEntity, "unsupported_execution_connection")
	default:
		writeManagementError(w, err)
	}
}

func bindingIDFromPath(r *http.Request) (domain.DestinationBindingID, bool) {
	id := r.PathValue("bindingID")
	return domain.DestinationBindingID(id), identifierPattern.MatchString(id)
}

// settingsFrom validates a client settings document with the domain's own
// rules before anything reaches persistence.
func settingsFrom(input destinationSettingsInput) (domain.DestinationBindingSettings, bool) {
	if input.Enabled == nil || (input.ExecutionConnectionID != nil && !identifierPattern.MatchString(string(*input.ExecutionConnectionID))) {
		return domain.DestinationBindingSettings{}, false
	}
	settings := domain.DestinationBindingSettings{DestinationType: input.DestinationType, Locator: input.Locator,
		ExecutionConnectionID: input.ExecutionConnectionID, Enabled: *input.Enabled}
	return settings, destinations.Validate(settings) == nil
}

func (h *Handler) createDestinationBinding(w http.ResponseWriter, r *http.Request) {
	actor, repository, ok := h.bindingScope(w, r)
	if !ok {
		return
	}
	var input createDestinationBindingInput
	if !decodeJSONBody(w, r, &input) {
		return
	}
	settings, valid := settingsFrom(input.destinationSettingsInput)
	if !valid || !identifierPattern.MatchString(string(input.ServiceID)) || !identifierPattern.MatchString(string(input.EnvironmentID)) {
		writeError(w, http.StatusBadRequest, "invalid_destination_binding")
		return
	}
	b, err := repository.CreateDestinationBinding(r.Context(), actor, h.organizationID, input.ServiceID, input.EnvironmentID, settings)
	if err != nil {
		writeBindingError(w, err)
		return
	}
	if !h.bindingIsSound(b) || b.ServiceID != input.ServiceID || b.EnvironmentID != input.EnvironmentID {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusCreated, bindingResponse(b))
}

func (h *Handler) listDestinationBindings(w http.ResponseWriter, r *http.Request) {
	actor, repository, ok := h.bindingScope(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	service, environment, enabled := query.Get("service_id"), query.Get("environment_id"), query.Get("enabled")
	if (service != "" && !identifierPattern.MatchString(service)) || (environment != "" && !identifierPattern.MatchString(environment)) ||
		(enabled != "" && enabled != "true" && enabled != "false") {
		writeError(w, http.StatusBadRequest, "invalid_filter")
		return
	}
	pageQuery, paged, err := parseDestinationListPage(r.URL.RawQuery)
	if err != nil {
		writeBindingError(w, err)
		return
	}
	if paged {
		h.listDestinationBindingPage(w, r, actor, repository, pageQuery)
		return
	}
	bindings, err := repository.ListDestinationBindings(r.Context(), actor, h.organizationID)
	if err != nil {
		writeBindingError(w, err)
		return
	}
	response := make([]destinationBindingResponse, 0, len(bindings))
	for _, b := range bindings {
		if !h.bindingIsSound(b) {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		// Disabled bindings stay listed (history); the filter lets clients ask
		// only for the ones usable for new work.
		if (service != "" && string(b.ServiceID) != service) || (environment != "" && string(b.EnvironmentID) != environment) ||
			(enabled != "" && strconv.FormatBool(b.Current.Enabled) != enabled) {
			continue
		}
		response = append(response, bindingResponse(b))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) getDestinationBinding(w http.ResponseWriter, r *http.Request) {
	actor, repository, ok := h.bindingScope(w, r)
	if !ok {
		return
	}
	id, valid := bindingIDFromPath(r)
	if !valid {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	b, err := repository.GetDestinationBinding(r.Context(), actor, h.organizationID, id)
	if err != nil {
		writeBindingError(w, err)
		return
	}
	if !h.bindingIsSound(b) || b.ID != id {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, bindingResponse(b))
}

func (h *Handler) reviseDestinationBinding(w http.ResponseWriter, r *http.Request) {
	actor, repository, ok := h.bindingScope(w, r)
	if !ok {
		return
	}
	id, validID := bindingIDFromPath(r)
	if !validID {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var input reviseDestinationBindingInput
	if !decodeJSONBody(w, r, &input) {
		return
	}
	settings, valid := settingsFrom(input.destinationSettingsInput)
	if !valid || input.ExpectedRevision == nil || *input.ExpectedRevision < 1 {
		writeError(w, http.StatusBadRequest, "invalid_destination_binding")
		return
	}
	b, err := repository.ReviseDestinationBinding(r.Context(), actor, h.organizationID, id, *input.ExpectedRevision, settings)
	if err != nil {
		writeBindingError(w, err)
		return
	}
	if !h.bindingIsSound(b) || b.ID != id {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, bindingResponse(b))
}

func (h *Handler) disableDestinationBinding(w http.ResponseWriter, r *http.Request) {
	actor, repository, ok := h.bindingScope(w, r)
	if !ok {
		return
	}
	id, validID := bindingIDFromPath(r)
	if !validID {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var input disableDestinationBindingInput
	if !decodeJSONBody(w, r, &input) {
		return
	}
	if input.ExpectedRevision == nil || *input.ExpectedRevision < 1 {
		writeError(w, http.StatusBadRequest, "invalid_destination_binding")
		return
	}
	b, err := repository.DisableDestinationBinding(r.Context(), actor, h.organizationID, id, *input.ExpectedRevision)
	if err != nil {
		writeBindingError(w, err)
		return
	}
	if !h.bindingIsSound(b) || b.ID != id || b.Current.Enabled {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, bindingResponse(b))
}

func (h *Handler) getDestinationBindingRevision(w http.ResponseWriter, r *http.Request) {
	actor, repository, ok := h.bindingScope(w, r)
	if !ok {
		return
	}
	id, validID := bindingIDFromPath(r)
	if !validID {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	revision, err := strconv.ParseInt(r.PathValue("revision"), 10, 64)
	if err != nil || revision < 1 {
		writeError(w, http.StatusBadRequest, "invalid_revision")
		return
	}
	item, err := repository.GetDestinationBindingRevision(r.Context(), actor, h.organizationID, id, revision)
	if err != nil {
		writeBindingError(w, err)
		return
	}
	if !h.revisionIsSound(item, id, revision) {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, revisionResponse(item))
}

// listDestinationBindingRevisions returns the immutable history oldest first.
// PostgreSQL fetches the contiguous range in one transaction. Retain the
// bounded per-revision fallback for adapters without the optional pager.
func (h *Handler) listDestinationBindingRevisions(w http.ResponseWriter, r *http.Request) {
	actor, repository, ok := h.bindingScope(w, r)
	if !ok {
		return
	}
	id, validID := bindingIDFromPath(r)
	if !validID {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	limit, after := int64(revisionPageDefault), int64(0)
	for name, target := range map[string]*int64{"limit": &limit, "after_revision": &after} {
		if raw := r.URL.Query().Get(name); raw != "" {
			value, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || value < 0 {
				writeError(w, http.StatusBadRequest, "invalid_pagination")
				return
			}
			*target = value
		}
	}
	if limit < 1 || limit > revisionPageMax {
		writeError(w, http.StatusBadRequest, "invalid_pagination")
		return
	}
	if pager, ok := repository.(DestinationRevisionPager); ok {
		page, err := pager.ListDestinationBindingRevisionPage(r.Context(), actor, h.organizationID, id, after, int(limit))
		if err != nil {
			writeBindingError(w, err)
			return
		}
		h.writeRevisionPage(w, id, after, limit, page)
		return
	}
	current, err := repository.GetDestinationBinding(r.Context(), actor, h.organizationID, id)
	if err != nil {
		writeBindingError(w, err)
		return
	}
	if !h.bindingIsSound(current) || current.ID != id {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	last := current.Current.Revision
	page := destinationBindingRevisionPage{Revisions: make([]destinationBindingRevisionResponse, 0)}
	if after >= last {
		writeJSON(w, http.StatusOK, page)
		return
	}
	for number := after + 1; number <= last && int64(len(page.Revisions)) < limit; number++ {
		item, err := repository.GetDestinationBindingRevision(r.Context(), actor, h.organizationID, id, number)
		if err != nil {
			writeBindingError(w, err)
			return
		}
		if !h.revisionIsSound(item, id, number) {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		page.Revisions = append(page.Revisions, revisionResponse(item))
		if number == last {
			break
		}
	}
	if n := int64(len(page.Revisions)); n > 0 && page.Revisions[n-1].Revision < last {
		next := page.Revisions[n-1].Revision
		page.NextAfterRevision = &next
	}
	writeJSON(w, http.StatusOK, page)
}
