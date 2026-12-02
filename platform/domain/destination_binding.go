package domain

import (
	"errors"
	"time"
)

type DestinationBindingID string
type DestinationType string

const (
	DestinationECS        DestinationType = "aws-ecs"
	DestinationKubernetes DestinationType = "kubernetes"
	DestinationS3         DestinationType = "aws-s3"
)

var ErrInvalidDestinationBinding = errors.New("invalid destination binding")
var ErrUnsupportedExecutionConnection = errors.New("connection does not support deployment execution")

// DestinationBindingSettings describes identity, not execution readiness.
type DestinationBindingSettings struct {
	DestinationType       DestinationType
	Locator               map[string]string
	ExecutionConnectionID *ProviderConnectionID
	Enabled               bool
}

// DestinationBindingRevision is immutable after creation. Its identity is
// (binding ID, revision number), independent of subsequent edits.
type DestinationBindingRevision struct {
	BindingID      DestinationBindingID
	OrganizationID OrganizationID
	Revision       int64
	DestinationBindingSettings
	CreatedBy UserID
	CreatedAt time.Time
}

type DestinationBinding struct {
	ID             DestinationBindingID
	OrganizationID OrganizationID
	ServiceID      ServiceID
	EnvironmentID  EnvironmentID
	CreatedBy      UserID
	CreatedAt      time.Time
	Current        DestinationBindingRevision
}
