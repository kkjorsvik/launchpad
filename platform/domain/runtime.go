package domain

import "time"

// RuntimeCheck is a point-in-time read of one named application container.
type RuntimeCheck struct {
	Cluster     string           `json:"cluster"`
	Namespace   string           `json:"namespace"`
	Deployment  string           `json:"deployment"`
	Container   string           `json:"container"`
	Expected    string           `json:"expected_digest"`
	Declared    string           `json:"declared_image"`
	Desired     int              `json:"desired"`
	Active      int              `json:"active"`
	Running     int              `json:"running"`
	Terminating int              `json:"terminating"`
	Replicas    []RuntimeReplica `json:"replicas,omitempty"`
	Result      string           `json:"result"`
	Reason      string           `json:"reason"`
	CheckedAt   time.Time        `json:"checked_at"`
}

type RuntimeReplica struct {
	Pod     string `json:"pod"`
	ImageID string `json:"image_id"`
}
