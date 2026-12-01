package domain

import (
	"errors"
	"time"
)

const (
	JobQueued          JobStatus = "queued"
	JobRunning         JobStatus = "running"
	JobRetryWait       JobStatus = "retry_wait"
	JobCancelRequested JobStatus = "cancel_requested"
	JobSucceeded       JobStatus = "succeeded"
	JobFailed          JobStatus = "failed"
	JobCancelled       JobStatus = "cancelled"
)

var (
	ErrNilJob                 = errors.New("job is nil")
	ErrInvalidJobTransition   = errors.New("invalid job status transition")
	ErrInvalidJobTransitionAt = errors.New("job transition time must be nonzero and not earlier than the job timestamps")
	ErrJobAttemptOverflow     = errors.New("job attempt count overflow")
	ErrJobLeaseLost           = errors.New("job lease is missing, expired, or owned by another worker")
	ErrInvalidJobOutcome      = errors.New("job outcome is invalid")
	ErrInvalidWorkerID        = errors.New("worker ID is invalid")
)

// CanTransitionJob reports whether a job may move directly between two states.
// A retry is represented by running -> retry_wait -> running, which counts a
// new attempt when the job re-enters running.
func CanTransitionJob(from, to JobStatus) bool {
	switch from {
	case JobQueued:
		return to == JobRunning || to == JobCancelled
	case JobRunning:
		return to == JobRetryWait || to == JobSucceeded || to == JobFailed || to == JobCancelRequested
	case JobRetryWait:
		return to == JobRunning || to == JobCancelRequested || to == JobCancelled
	case JobCancelRequested:
		// The worker may finish at the same time cancellation is requested.
		return to == JobCancelled || to == JobSucceeded || to == JobFailed
	default:
		return false
	}
}

// TransitionJob applies one valid state change and its timestamp. Attempts are
// counted when execution starts or resumes. The caller must persist this change
// atomically (compare-and-swap/version check) when multiple workers can access a
// job; this function alone provides no concurrency or durability guarantees.
func TransitionJob(job *Job, to JobStatus, at time.Time) error {
	if job == nil {
		return ErrNilJob
	}
	if at.IsZero() || job.CreatedAt.IsZero() || job.UpdatedAt.IsZero() || at.Before(job.CreatedAt) || at.Before(job.UpdatedAt) {
		return ErrInvalidJobTransitionAt
	}
	if !CanTransitionJob(job.Status, to) {
		return ErrInvalidJobTransition
	}
	if to == JobRunning && job.AttemptCount == ^uint32(0) {
		return ErrJobAttemptOverflow
	}

	job.Status = to
	if to == JobRunning {
		job.AttemptCount++
	}
	job.UpdatedAt = at
	return nil
}
