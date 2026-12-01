package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type approvalResponse struct {
	ID        domain.ApprovalID          `json:"id"`
	RequestID domain.DeploymentRequestID `json:"request_id"`
	Decision  domain.ApprovalDecision    `json:"decision"`
	DecidedBy domain.UserID              `json:"decided_by"`
	DecidedAt string                     `json:"decided_at"`
}

func (h *Handler) createApproval(w http.ResponseWriter, r *http.Request) {
	requestID := domain.DeploymentRequestID(r.PathValue("requestID"))
	var input struct {
		Decision domain.ApprovalDecision `json:"decision"`
	}
	if requestID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	if input.Decision != domain.ApprovalApproved && input.Decision != domain.ApprovalRejected {
		writeError(w, http.StatusBadRequest, "invalid_approval")
		return
	}
	request, _, err := h.repository.LoadDeploymentRequest(r.Context(), requestID)
	if err != nil || request.ID != requestID {
		if errors.Is(err, domain.ErrNotFound) || err == nil {
			writeError(w, http.StatusNotFound, "not_found")
		} else {
			writeError(w, http.StatusInternalServerError, "internal_error")
		}
		return
	}
	principal, ok := principalFromContext(r.Context())
	if !ok || principal.UserID == "" {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return
	}
	snapshot, ok := h.loadAuthorizationContext(w, r)
	if !ok {
		return
	}
	if domain.Authorize(snapshot, domain.AuthorizationRequest{
		Capability:    domain.CapabilityApproveDeployment,
		ServiceID:     request.ServiceID,
		EnvironmentID: request.EnvironmentID,
	}) != nil {
		// Do not disclose whether an unauthorized request ID exists.
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	approval, err := h.management.CreateApproval(r.Context(), principal.UserID, h.organizationID, requestID, input.Decision)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, formatApproval(approval))
}

func formatApproval(approval domain.Approval) approvalResponse {
	return approvalResponse{ID: approval.ID, RequestID: approval.RequestID, Decision: approval.Decision,
		DecidedBy: approval.DecidedBy, DecidedAt: approval.DecidedAt.UTC().Format(time.RFC3339Nano)}
}
