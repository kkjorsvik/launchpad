package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type ServiceLifecycleRepository interface {
	UpdateServiceMetadata(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, domain.ServiceMetadataUpdate) (domain.ServiceState, error)
	AddServiceEnvironment(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, domain.ServiceEnvironmentAddition) (domain.ServiceState, error)
}

func (h *Handler) serviceLifecycleScope(w http.ResponseWriter, r *http.Request, addEnvironment bool) (Principal, domain.ServiceID, ServiceLifecycleRepository, bool) {
	id := domain.ServiceID(r.PathValue("serviceID"))
	if !identifierPattern.MatchString(string(id)) {
		writeError(w, http.StatusNotFound, "not_found")
		return Principal{}, "", nil, false
	}
	p, snapshot, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageService, ServiceID: id})
	if !ok {
		return Principal{}, "", nil, false
	}
	if addEnvironment && domain.Authorize(snapshot, domain.AuthorizationRequest{Capability: domain.CapabilityConfigureEnv}) != nil {
		writeError(w, http.StatusForbidden, "access_denied")
		return Principal{}, "", nil, false
	}
	repo, ok := h.repository.(ServiceLifecycleRepository)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "service_lifecycle_unavailable")
		return Principal{}, "", nil, false
	}
	return p, id, repo, true
}

func (h *Handler) updateServiceMetadata(w http.ResponseWriter, r *http.Request) {
	p, id, repo, ok := h.serviceLifecycleScope(w, r, false)
	if !ok {
		return
	}
	var input struct {
		ExpectedRevision int64  `json:"expected_revision"`
		Name             string `json:"name"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	update := domain.ServiceMetadataUpdate{ExpectedRevision: input.ExpectedRevision, Name: strings.TrimSpace(input.Name)}
	if err := update.Validate(); err != nil {
		writeServiceLifecycleError(w, err)
		return
	}
	state, err := repo.UpdateServiceMetadata(r.Context(), p.UserID, h.organizationID, id, update)
	if err != nil {
		writeServiceLifecycleError(w, err)
		return
	}
	if !h.serviceMutationIsSound(state, id, update.ExpectedRevision) || state.Service.Name != update.Name {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, formatServiceState(state))
}

func (h *Handler) addServiceEnvironment(w http.ResponseWriter, r *http.Request) {
	p, id, repo, ok := h.serviceLifecycleScope(w, r, true)
	if !ok {
		return
	}
	var input struct {
		ExpectedRevision int64                `json:"expected_revision"`
		EnvironmentID    domain.EnvironmentID `json:"environment_id"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	addition := domain.ServiceEnvironmentAddition{ExpectedRevision: input.ExpectedRevision, EnvironmentID: input.EnvironmentID}
	if err := addition.Validate(); err != nil || !identifierPattern.MatchString(string(addition.EnvironmentID)) {
		writeServiceLifecycleError(w, domain.ErrInvalidServiceLifecycle)
		return
	}
	state, err := repo.AddServiceEnvironment(r.Context(), p.UserID, h.organizationID, id, addition)
	if err != nil {
		writeServiceLifecycleError(w, err)
		return
	}
	found := false
	for _, environment := range state.EnvironmentIDs {
		if environment == addition.EnvironmentID {
			found = true
			break
		}
	}
	if !h.serviceMutationIsSound(state, id, addition.ExpectedRevision) || !found {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, formatServiceState(state))
}

func (h *Handler) serviceMutationIsSound(s domain.ServiceState, id domain.ServiceID, expected int64) bool {
	return s.Service.ID == id && s.Service.OrganizationID == h.organizationID &&
		s.Service.Revision >= expected && s.Service.Revision-expected <= 1
}

func writeServiceLifecycleError(w http.ResponseWriter, err error) {
	if errors.Is(err, domain.ErrInvalidServiceLifecycle) {
		writeError(w, http.StatusBadRequest, "invalid_service_lifecycle")
		return
	}
	writeManagementError(w, err)
}
