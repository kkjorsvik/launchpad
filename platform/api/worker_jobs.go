package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type WorkerRepository interface {
	ClaimDeploymentJob(context.Context, domain.OrganizationID, string) (domain.JobLease, error)
	HeartbeatDeploymentJob(context.Context, domain.OrganizationID, domain.JobID, string, string) (time.Time, error)
	CompleteDeploymentJob(context.Context, domain.OrganizationID, domain.JobID, string, string, domain.JobOutcome, string) (domain.Job, error)
}

type claimedJobResponse struct {
	ID             domain.JobID               `json:"id"`
	RequestID      domain.DeploymentRequestID `json:"request_id"`
	Attempt        uint32                     `json:"attempt"`
	LeaseToken     string                     `json:"lease_token"`
	LeaseExpiresAt string                     `json:"lease_expires_at"`
	ServiceID      domain.ServiceID           `json:"service_id"`
	EnvironmentID  domain.EnvironmentID       `json:"environment_id"`
	ReleaseID      domain.ReleaseID           `json:"release_id"`
	SourceCommit   string                     `json:"source_commit"`
	Sources        []releaseSourceResponse    `json:"sources"`
	ImageDigest    string                     `json:"image_digest"`
}

type jobLeaseResponse struct {
	JobID          domain.JobID `json:"job_id"`
	LeaseExpiresAt string       `json:"lease_expires_at"`
}

type completedJobResponse struct {
	JobID  domain.JobID     `json:"job_id"`
	Status domain.JobStatus `json:"status"`
}

func (h *Handler) registerWorkerRoutes(mux *http.ServeMux, authenticator WorkerAuthenticator) {
	mux.Handle("POST /internal/v1/jobs/claim", RequireWorkerAuthentication(authenticator, http.HandlerFunc(h.claimDeploymentJob)))
	mux.Handle("POST /internal/v1/jobs/{jobID}/heartbeat", RequireWorkerAuthentication(authenticator, http.HandlerFunc(h.heartbeatDeploymentJob)))
	mux.Handle("POST /internal/v1/jobs/{jobID}/complete", RequireWorkerAuthentication(authenticator, http.HandlerFunc(h.completeDeploymentJob)))
}

func (h *Handler) claimDeploymentJob(w http.ResponseWriter, r *http.Request) {
	var input struct {
		WorkerID string `json:"worker_id"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	lease, err := h.workerJobs.ClaimDeploymentJob(r.Context(), h.organizationID, input.WorkerID)
	if errors.Is(err, domain.ErrNotFound) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		writeWorkerError(w, err)
		return
	}
	sources := make([]releaseSourceResponse, 0, len(lease.Release.Sources))
	for _, source := range lease.Release.Sources {
		sources = append(sources, releaseSourceResponse{ServiceRepositoryID: source.ServiceRepositoryID,
			RepositoryID: source.RepositoryID, RepositoryURL: source.RepositoryURL, SourcePath: source.SourcePath, Commit: source.Commit})
	}
	writeJSON(w, http.StatusOK, claimedJobResponse{ID: lease.Job.ID, RequestID: lease.Request.ID,
		Attempt: lease.Job.AttemptCount, LeaseToken: lease.LeaseToken,
		LeaseExpiresAt: lease.LeaseExpiresAt.UTC().Format(time.RFC3339Nano), ServiceID: lease.Request.ServiceID,
		EnvironmentID: lease.Request.EnvironmentID, ReleaseID: lease.Request.ReleaseID,
		SourceCommit: lease.Release.SourceCommit, Sources: sources, ImageDigest: lease.Release.ImageDigest})
}

func (h *Handler) heartbeatDeploymentJob(w http.ResponseWriter, r *http.Request) {
	jobID := domain.JobID(r.PathValue("jobID"))
	var input struct {
		WorkerID   string `json:"worker_id"`
		LeaseToken string `json:"lease_token"`
	}
	if jobID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	expiresAt, err := h.workerJobs.HeartbeatDeploymentJob(r.Context(), h.organizationID, jobID, input.WorkerID, input.LeaseToken)
	if err != nil {
		writeWorkerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, jobLeaseResponse{JobID: jobID, LeaseExpiresAt: expiresAt.UTC().Format(time.RFC3339Nano)})
}

func (h *Handler) completeDeploymentJob(w http.ResponseWriter, r *http.Request) {
	jobID := domain.JobID(r.PathValue("jobID"))
	var input struct {
		WorkerID    string            `json:"worker_id"`
		LeaseToken  string            `json:"lease_token"`
		Outcome     domain.JobOutcome `json:"outcome"`
		OutcomeCode string            `json:"outcome_code"`
	}
	if jobID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	// Reject unsupported outcomes before storage, using the same response the
	// storage layer's own rejection produces.
	if input.Outcome != domain.JobOutcomeSucceeded && input.Outcome != domain.JobOutcomeRetry && input.Outcome != domain.JobOutcomeFailed {
		writeError(w, http.StatusBadRequest, "invalid_worker_request")
		return
	}
	job, err := h.workerJobs.CompleteDeploymentJob(r.Context(), h.organizationID, jobID,
		input.WorkerID, input.LeaseToken, input.Outcome, input.OutcomeCode)
	if err != nil {
		writeWorkerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, completedJobResponse{JobID: job.ID, Status: job.Status})
}

func writeWorkerError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, domain.ErrJobLeaseLost):
		writeError(w, http.StatusConflict, "job_lease_lost")
	case errors.Is(err, domain.ErrInvalidWorkerID), errors.Is(err, domain.ErrInvalidJobOutcome):
		writeError(w, http.StatusBadRequest, "invalid_worker_request")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error")
	}
}
