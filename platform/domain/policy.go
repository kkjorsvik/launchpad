package domain

import "time"

type PolicyRule struct {
	EvidenceID int64      `json:"evidence_id,omitempty"`
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
	Sample     string     `json:"sample,omitempty"`
	Outcome    string     `json:"outcome"`
	Reason     string     `json:"reason"`
}

type PolicyEvaluation struct {
	ConfigurationRevision *int64        `json:"configuration_revision,omitempty"`
	ID                    int64         `json:"id"`
	Policy                string        `json:"policy_id"`
	Revision              int           `json:"revision"`
	EvaluatedAt           time.Time     `json:"evaluated_at"`
	Baseline              int64         `json:"baseline_id"`
	Observation           ObservationID `json:"observation_id"`
	Destination           string        `json:"destination_status"`
	Argo                  PolicyRule    `json:"argo_revision"`
	Kubernetes            PolicyRule    `json:"kubernetes_digest"`
	Verdict               string        `json:"verdict"`
}

type PolicyConfiguration struct {
	Revision          int64     `json:"revision"`
	Enabled           bool      `json:"enabled"`
	ArgoSeconds       int       `json:"argo_seconds"`
	KubernetesSeconds int       `json:"kubernetes_seconds"`
	CreatedAt         time.Time `json:"created_at"`
}

type PolicyQuery struct {
	Service     ServiceID
	Environment EnvironmentID
	Observation ObservationID
	Limit       int
	After       int64
}

type RecordedDecision struct {
	PolicyEvaluation
	ArgoSeconds       int `json:"argo_seconds"`
	KubernetesSeconds int `json:"kubernetes_seconds"`
}

type PolicyPage struct {
	Baseline      *int64               `json:"baseline_id"`
	Configuration *PolicyConfiguration `json:"configuration"`
	Items         []RecordedDecision   `json:"items"`
	Next          *string              `json:"next_after"`
}
