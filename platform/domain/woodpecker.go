package domain

import "time"

// WoodpeckerCheck records one observation of CI, independent of the reporter.
type WoodpeckerCheck struct {
	CheckedAt    time.Time `json:"checked_at"`
	Provider     string    `json:"provider"`
	Repository   string    `json:"repository"`
	RepositoryID int64     `json:"repository_id"`
	Number       string    `json:"number"`
	PipelineID   int64     `json:"pipeline_id,omitempty"`
	Expected     string    `json:"expected_commit"`
	Commit       string    `json:"commit"`
	Reruns       *int64    `json:"rerun_count,omitempty"`
	Result       string    `json:"result"`
	Status       string    `json:"status"`
	Reason       string    `json:"reason"`
}
