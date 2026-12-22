package domain

import (
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type MachineIdentityID string
type MachineGrantID string
type MachineIdentityStatus string
type MachineCapability string

const (
	MachineIdentityActive               MachineIdentityStatus = "active"
	MachineIdentityDisabled             MachineIdentityStatus = "disabled"
	MachineCapabilityRegisterRelease    MachineCapability     = "release.register"
	MachineCapabilityReportDeployment   MachineCapability     = "deployment.observation.report"
	MachineCapabilityReadPolicyDecision MachineCapability     = "policy.decision.read"
)

var ErrInvalidMachineIdentity = errors.New("invalid machine identity")
var ErrInvalidMachineGrant = errors.New("invalid machine grant")

// MachineIdentity is an organization-owned non-human principal. It has no
// human role, team membership, credential, or provider connection.
type MachineIdentity struct {
	Source         *MachineSource
	LastUsedAt     *time.Time
	LastReportedAt *time.Time
	ID             MachineIdentityID
	OrganizationID OrganizationID
	Name           string
	Status         MachineIdentityStatus
	CreatedBy      UserID
	UpdatedBy      UserID
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func ValidateMachineIdentityName(name string) error {
	if name == "" || len(name) > 120 || strings.TrimSpace(name) != name || !utf8.ValidString(name) {
		return ErrInvalidMachineIdentity
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return ErrInvalidMachineIdentity
		}
	}
	return nil
}

// MachineScope is exact, never wildcarded. Release registration is service
// scoped. Reporting and policy lookup require a particular service/environment pair.
type MachineScope struct {
	Capability    MachineCapability
	ServiceID     ServiceID
	EnvironmentID *EnvironmentID
}

func (s MachineScope) Validate() error {
	if s.ServiceID == "" {
		return ErrInvalidMachineGrant
	}
	switch s.Capability {
	case MachineCapabilityRegisterRelease:
		if s.EnvironmentID == nil {
			return nil
		}
	case MachineCapabilityReportDeployment, MachineCapabilityReadPolicyDecision:
		if s.EnvironmentID != nil && *s.EnvironmentID != "" {
			return nil
		}
	}
	return ErrInvalidMachineGrant
}

type MachineGrant struct {
	ID                MachineGrantID
	OrganizationID    OrganizationID
	MachineIdentityID MachineIdentityID
	MachineScope
	GrantedBy UserID
	GrantedAt time.Time
	RevokedBy *UserID
	RevokedAt *time.Time
}
