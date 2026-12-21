package domain

import "time"

// ArgoCheck describes one independent read, never a pipeline outcome.
type ArgoCheck struct {
	Provider    string    `json:"provider"`
	Application string    `json:"application"`
	Expected    string    `json:"expected_revision"`
	Observed    string    `json:"observed_revision"`
	Sync        string    `json:"sync"`
	Health      string    `json:"health"`
	Result      string    `json:"result"`
	CheckedAt   time.Time `json:"checked_at"`
}
