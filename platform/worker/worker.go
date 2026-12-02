package worker

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"
)

var (
	commitPattern = regexp.MustCompile(`^(?:[a-fA-F0-9]{40}|[a-fA-F0-9]{64})$`)
	digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	idPattern     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

type Result struct {
	JobID       string
	Status      string
	Outcome     string
	OutcomeCode string
}

// RunOnce claims at most one job. It validates the immutable release identity,
// then records a failure because this worker deliberately has no deployer.
func RunOnce(ctx context.Context, client *Client) (Result, error) {
	job, err := client.Claim(ctx)
	if err != nil {
		return Result{}, err
	}
	if job == nil {
		return Result{Status: "queue_empty"}, nil
	}
	if err := validateClaim(*job); err != nil {
		return failClaim(ctx, client, *job, "invalid_release_metadata", err)
	}
	if _, err := time.Parse(time.RFC3339Nano, job.LeaseExpiresAt); err != nil {
		return failClaim(ctx, client, *job, "invalid_job_lease", fmt.Errorf("lease expiry is invalid"))
	}
	return failClaim(ctx, client, *job, "cloud_execution_disabled", nil)
}

func failClaim(ctx context.Context, client *Client, job ClaimedJob, code string, validationErr error) (Result, error) {
	if !idPattern.MatchString(job.ID) {
		return Result{}, errors.New("claimed job has an invalid ID; refusing to complete it")
	}
	if _, err := hex.DecodeString(job.LeaseToken); err != nil || len(job.LeaseToken) != 64 {
		return Result{}, errors.New("claimed job has an invalid lease token; refusing to complete it")
	}
	status, err := client.CompleteFailed(ctx, job, code)
	if err != nil {
		return Result{}, err
	}
	result := Result{JobID: job.ID, Status: status, Outcome: "failed", OutcomeCode: code}
	if validationErr != nil {
		return result, fmt.Errorf("job %s failed local release validation: %w", job.ID, validationErr)
	}
	return result, nil
}

func validateClaim(job ClaimedJob) error {
	if job.ID == "" || job.RequestID == "" || job.ServiceID == "" || job.EnvironmentID == "" || job.ReleaseID == "" || job.Attempt == 0 {
		return errors.New("job is missing required identity fields")
	}
	if !idPattern.MatchString(job.ID) {
		return errors.New("job ID contains unsupported characters")
	}
	if len(job.Sources) == 0 {
		if !commitPattern.MatchString(job.SourceCommit) {
			return errors.New("source commit must be a full 40- or 64-character hexadecimal hash")
		}
	} else {
		if !commitPattern.MatchString(job.SourceCommit) {
			return errors.New("compatibility source commit must be a full 40- or 64-character hexadecimal hash")
		}
		for _, source := range job.Sources {
			if source.ServiceRepositoryID == "" || source.RepositoryID == "" || source.RepositoryURL == "" || source.SourcePath == "" || !commitPattern.MatchString(source.Commit) {
				return errors.New("release source metadata is incomplete or has an invalid commit")
			}
		}
	}
	if !digestPattern.MatchString(job.ImageDigest) {
		return errors.New("image digest must be sha256 followed by 64 lowercase hexadecimal characters")
	}
	return nil
}
