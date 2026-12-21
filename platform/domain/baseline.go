package domain

import "time"

// VerificationBaseline is the selected deployment for this service and
// environment. Its results cover only checks run against this selection.
type VerificationBaseline struct {
	Observation       ObservationID  `json:"observation_id"`
	SelectedAt        time.Time      `json:"selected_at"`
	Application       string         `json:"application"`
	Workload          string         `json:"workload"`
	DestinationStatus string         `json:"destination_status"`
	NewerReport       bool           `json:"newer_report"`
	Argo              BaselineResult `json:"argo"`
	Kubernetes        BaselineResult `json:"kubernetes"`
}

type BaselineResult struct {
	Result      string     `json:"result"`
	CheckedAt   *time.Time `json:"checked_at,omitempty"`
	ConfirmedAt *time.Time `json:"confirmed_at,omitempty"`
}
