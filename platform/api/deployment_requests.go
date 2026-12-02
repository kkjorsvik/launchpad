package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type deploymentRequestResponse struct {
	ID                domain.DeploymentRequestID      `json:"id"`
	ServiceID         domain.ServiceID                `json:"service_id"`
	EnvironmentID     domain.EnvironmentID            `json:"environment_id"`
	ReleaseID         domain.ReleaseID                `json:"release_id"`
	RequestedBy       domain.UserID                   `json:"requested_by"`
	ApprovalPolicy    domain.DeploymentApprovalPolicy `json:"approval_policy"`
	ApprovalDecision  *domain.ApprovalDecision        `json:"approval_decision,omitempty"`
	DecidedBy         *domain.UserID                  `json:"decided_by,omitempty"`
	DecidedAt         *string                         `json:"decided_at,omitempty"`
	ApprovalSatisfied bool                            `json:"approval_satisfied"`
	CanApprove        bool                            `json:"can_approve"`
	JobID             *domain.JobID                   `json:"job_id,omitempty"`
	JobStatus         *domain.JobStatus               `json:"job_status,omitempty"`
	Attempts          []deploymentAttemptResponse     `json:"attempts"`
	Status            string                          `json:"status"`
	CreatedAt         string                          `json:"created_at"`
}

type deploymentAttemptResponse struct {
	Attempt     uint32                  `json:"attempt"`
	Status      domain.DeploymentStatus `json:"status"`
	StartedAt   string                  `json:"started_at"`
	FinishedAt  *string                 `json:"finished_at,omitempty"`
	OutcomeCode string                  `json:"outcome_code,omitempty"`
}

func (h *Handler) listDeploymentRequests(w http.ResponseWriter, r *http.Request) {
	serviceID := domain.ServiceID(r.PathValue("serviceID"))
	principal, snapshot, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{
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
		response = append(response, formatDeploymentRequest(request, principal.UserID, snapshot))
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
	principal, snapshot, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{
		Capability:    domain.CapabilityRequestDeployment,
		ServiceID:     serviceID,
		EnvironmentID: input.EnvironmentID,
	})
	if !ok {
		return
	}
	// Typed releases without a single OCI image (static-only or several
	// artifacts) are catalog records: nothing can execute them, and the
	// validate-only worker would reject the job. Say so now, clearly, instead of
	// queueing work that can only fail. Unknown releases fall through to storage.
	releases, err := h.management.ListServiceReleases(r.Context(), h.organizationID, serviceID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	for _, release := range releases {
		if release.ID == input.ReleaseID && !releaseExecutable(release) {
			writeError(w, http.StatusUnprocessableEntity, "release_not_deployable")
			return
		}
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
	requests, err := h.management.ListDeploymentRequests(r.Context(), h.organizationID, serviceID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	for _, summary := range requests {
		if summary.Request.ID == request.ID {
			writeJSON(w, status, formatDeploymentRequest(summary, principal.UserID, snapshot))
			return
		}
	}
	writeError(w, http.StatusInternalServerError, "internal_error")
}

func formatDeploymentRequest(summary domain.DeploymentRequestSummary, viewerID domain.UserID, snapshot domain.AuthorizationContext) deploymentRequestResponse {
	request := summary.Request
	response := deploymentRequestResponse{ID: request.ID, ServiceID: request.ServiceID, EnvironmentID: request.EnvironmentID,
		ReleaseID: request.ReleaseID, RequestedBy: request.RequestedBy, ApprovalPolicy: summary.Environment.ApprovalPolicy,
		ApprovalSatisfied: domain.HasRequiredApproval(summary.Environment, request, approvalList(summary.Approval)),
		Status:            "awaiting_approval", CreatedAt: request.CreatedAt.UTC().Format(time.RFC3339Nano)}
	response.Attempts = make([]deploymentAttemptResponse, 0, len(summary.Attempts))
	for _, attempt := range summary.Attempts {
		formatted := deploymentAttemptResponse{Attempt: attempt.Attempt, Status: attempt.Status,
			StartedAt: attempt.StartedAt.UTC().Format(time.RFC3339Nano), OutcomeCode: attempt.OutcomeCode}
		if attempt.FinishedAt != nil {
			finishedAt := attempt.FinishedAt.UTC().Format(time.RFC3339Nano)
			formatted.FinishedAt = &finishedAt
		}
		response.Attempts = append(response.Attempts, formatted)
	}
	if summary.Environment.ApprovalPolicy == domain.ApprovalNotRequired {
		response.Status = "recorded"
	}
	if summary.Approval != nil {
		decision, decidedBy, decidedAt := summary.Approval.Decision, summary.Approval.DecidedBy, summary.Approval.DecidedAt.UTC().Format(time.RFC3339Nano)
		response.ApprovalDecision, response.DecidedBy, response.DecidedAt = &decision, &decidedBy, &decidedAt
		if decision == domain.ApprovalApproved {
			response.Status = "approved"
		} else {
			response.Status = "rejected"
		}
	}
	if summary.Job != nil {
		jobID, jobStatus := summary.Job.ID, summary.Job.Status
		response.JobID, response.JobStatus, response.Status = &jobID, &jobStatus, string(jobStatus)
	}
	response.CanApprove = summary.Approval == nil && response.ApprovalPolicy != domain.ApprovalNotRequired &&
		domain.Authorize(snapshot, domain.AuthorizationRequest{Capability: domain.CapabilityApproveDeployment,
			ServiceID: request.ServiceID, EnvironmentID: request.EnvironmentID}) == nil &&
		!(response.ApprovalPolicy == domain.ApprovalRequiredByDifferentUser && request.RequestedBy == viewerID)
	return response
}

func approvalList(approval *domain.Approval) []domain.Approval {
	if approval == nil {
		return nil
	}
	return []domain.Approval{*approval}
}
