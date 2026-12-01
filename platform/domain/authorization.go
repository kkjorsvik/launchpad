package domain

import (
	"errors"
	"time"
)

// Capability identifies one operation. Team roles imply only organization and
// service-management capabilities; environment capabilities require grants.
type Capability string

const (
	CapabilityManageOrganization Capability = "organization.manage"
	CapabilityManageTeamMembers  Capability = "team.members.manage"
	CapabilityRegisterService    Capability = "service.register"
	CapabilityManageService      Capability = "service.manage"
	CapabilityViewService        Capability = "service.view"
	CapabilityConfigureEnv       Capability = "environment.configure"
	CapabilityRequestDeployment  Capability = "deployment.request"
	CapabilityApproveDeployment  Capability = "deployment.approve"
	CapabilityReadLogs           Capability = "logs.read"
	CapabilityUseSecrets         Capability = "secrets.use"
)

type GrantPrincipalKind string

const (
	GrantPrincipalUser GrantPrincipalKind = "user"
	GrantPrincipalTeam GrantPrincipalKind = "team"
)

// GrantPrincipal selects exactly one user or team. Environment grants may be
// assigned directly or to a team; organization and project grants are not part
// of this model.
type GrantPrincipal struct {
	Kind   GrantPrincipalKind
	UserID UserID
	TeamID TeamID
}

type EnvironmentGrant struct {
	ID             EnvironmentGrantID
	OrganizationID OrganizationID
	EnvironmentID  EnvironmentID
	Principal      GrantPrincipal
	Capability     Capability
	GrantedBy      UserID
	GrantedAt      time.Time
	RevokedAt      *time.Time
}

var (
	ErrInvalidGrantPrincipal   = errors.New("environment grant must target exactly one user or team")
	ErrInvalidEnvironmentGrant = errors.New("invalid environment grant fields")
)

// Validate checks the shape of a grant record. It does not check that referenced
// records exist, belong to the same organization, or that the grantor is allowed
// to issue grants; a repository/service must enforce those conditions.
func (grant EnvironmentGrant) Validate() error {
	if grant.ID == "" || grant.OrganizationID == "" || grant.EnvironmentID == "" || grant.GrantedBy == "" || grant.GrantedAt.IsZero() {
		return ErrInvalidEnvironmentGrant
	}
	if !isEnvironmentCapability(grant.Capability) {
		return ErrInvalidEnvironmentGrant
	}
	if err := grant.Principal.Validate(); err != nil {
		return err
	}
	if grant.RevokedAt != nil && (grant.RevokedAt.IsZero() || grant.RevokedAt.Before(grant.GrantedAt)) {
		return ErrInvalidEnvironmentGrant
	}
	return nil
}

// Validate checks that a principal has exactly one supported identifier.
func (principal GrantPrincipal) Validate() error {
	switch principal.Kind {
	case GrantPrincipalUser:
		if principal.UserID != "" && principal.TeamID == "" {
			return nil
		}
	case GrantPrincipalTeam:
		if principal.TeamID != "" && principal.UserID == "" {
			return nil
		}
	}
	return ErrInvalidGrantPrincipal
}

func isEnvironmentCapability(capability Capability) bool {
	switch capability {
	case CapabilityRequestDeployment, CapabilityApproveDeployment, CapabilityReadLogs, CapabilityUseSecrets:
		return true
	default:
		return false
	}
}
