package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type deploymentRequestResponse struct {
	ID            domain.DeploymentRequestID `json:"id"`
	ServiceID     domain.ServiceID           `json:"service_id"`
	EnvironmentID domain.EnvironmentID       `json:"environment_id"`
	ReleaseID     domain.ReleaseID           `json:"release_id"`
	RequestedBy   domain.UserID              `json:"requested_by"`
	CreatedAt     string                     `json:"created_at"`
}

func (h *Handler) listDeploymentRequests(w http.ResponseWriter, r *http.Request) {
	serviceID := domain.ServiceID(r.PathValue("serviceID"))
	_, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{
		Capability: domain.CapabilityViewService,
		ServiceID:  serviceID,
	})
	if !ok {
		return
	}
	requests, err := h.management.ListDeploymentRequests(r.Context(), h.organizationID, serviceID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := make([]deploymentRequestResponse, 0, len(requests))
	for _, request := range requests {
		response = append(response, formatDeploymentRequest(request))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) createDeploymentRequest(w http.ResponseWriter, r *http.Request) {
	serviceID := domain.ServiceID(r.PathValue("serviceID"))
	var input struct {
		EnvironmentID domain.EnvironmentID `json:"environment_id"`
		ReleaseID     domain.ReleaseID     `json:"release_id"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if input.EnvironmentID == "" || input.ReleaseID == "" || len(idempotencyKey) == 0 || len(idempotencyKey) > 128 {
		writeError(w, http.StatusBadRequest, "invalid_deployment_request")
		return
	}
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{
		Capability:    domain.CapabilityRequestDeployment,
		ServiceID:     serviceID,
		EnvironmentID: input.EnvironmentID,
	})
	if !ok {
		return
	}
	request, created, err := h.management.CreateDeploymentRequest(r.Context(), principal.UserID, h.organizationID,
		serviceID, input.EnvironmentID, input.ReleaseID, idempotencyKey)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	status := http.StatusCreated
	if !created {
		status = http.StatusOK
		w.Header().Set("Idempotent-Replay", "true")
	}
	writeJSON(w, status, formatDeploymentRequest(request))
}

func formatDeploymentRequest(request domain.DeploymentRequest) deploymentRequestResponse {
	return deploymentRequestResponse{ID: request.ID, ServiceID: request.ServiceID, EnvironmentID: request.EnvironmentID,
		ReleaseID: request.ReleaseID, RequestedBy: request.RequestedBy,
		CreatedAt: request.CreatedAt.UTC().Format(time.RFC3339Nano)}
}
