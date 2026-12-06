package domain

import (
	"errors"
	"strings"
)

var ErrInvalidServiceLifecycle = errors.New("invalid service lifecycle mutation")

type ServiceMetadataUpdate struct {
	ExpectedRevision int64
	Name             string
}

func (u ServiceMetadataUpdate) Validate() error {
	if u.ExpectedRevision < 1 || strings.TrimSpace(u.Name) == "" {
		return ErrInvalidServiceLifecycle
	}
	return nil
}

type ServiceEnvironmentAddition struct {
	ExpectedRevision int64
	EnvironmentID    EnvironmentID
}

func (a ServiceEnvironmentAddition) Validate() error {
	if a.ExpectedRevision < 1 || a.EnvironmentID == "" {
		return ErrInvalidServiceLifecycle
	}
	return nil
}

// ServiceState is the existing service projection and its lifecycle revision.
// EnvironmentIDs are associations, RequestableEnvironmentIDs authority
// derived from the existing evaluator for this caller.
type ServiceState struct {
	Service                   Service
	EnvironmentIDs            []EnvironmentID
	RequestableEnvironmentIDs []EnvironmentID
}

func ProjectServiceState(snapshot AuthorizationContext, service Service) ServiceState {
	result := ServiceState{Service: service, EnvironmentIDs: make([]EnvironmentID, 0), RequestableEnvironmentIDs: make([]EnvironmentID, 0)}
	for _, binding := range snapshot.ServiceEnvironments {
		if binding.ServiceID != service.ID {
			continue
		}
		result.EnvironmentIDs = append(result.EnvironmentIDs, binding.EnvironmentID)
		if Authorize(snapshot, AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: service.ID, EnvironmentID: binding.EnvironmentID}) == nil {
			result.RequestableEnvironmentIDs = append(result.RequestableEnvironmentIDs, binding.EnvironmentID)
		}
	}
	return result
}
