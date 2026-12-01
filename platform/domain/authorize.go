package domain

import "errors"

var ErrAccessDenied = errors.New("access denied")

// AuthorizationContext is a trusted snapshot loaded by the API or worker from
// authoritative records. Never populate it from request-supplied role or owner
// claims. Missing, inconsistent, or ambiguous records cause authorization to
// fail closed.
type AuthorizationContext struct {
	User                    User
	Organization            Organization
	OrganizationMemberships []OrganizationMembership
	Teams                   []Team
	TeamMemberships         []Membership
	Services                []Service
	Environments            []Environment
	ServiceEnvironments     []ServiceEnvironment
	EnvironmentGrants       []EnvironmentGrant
}

// AuthorizationRequest identifies one capability check and its target. Use
// TeamID for team membership management or service registration, ServiceID for
// service operations, and EnvironmentID for environment-scoped operations.
type AuthorizationRequest struct {
	Capability    Capability
	TeamID        TeamID
	ServiceID     ServiceID
	EnvironmentID EnvironmentID
}

// Authorize returns nil only when the trusted snapshot proves the requested
// capability. It evaluates roles and grants but does not authenticate a user,
// load records, or enforce deployment approval policy.
func Authorize(snapshot AuthorizationContext, request AuthorizationRequest) error {
	if snapshot.User.ID == "" || snapshot.User.Status != UserActive ||
		snapshot.Organization.ID == "" || snapshot.Organization.Status != OrganizationActive {
		return ErrAccessDenied
	}

	orgRole, ok := activeOrganizationRole(snapshot)
	if !ok {
		return ErrAccessDenied
	}
	isAdmin := orgRole == OrganizationAdmin

	switch request.Capability {
	case CapabilityManageOrganization:
		if isAdmin {
			return nil
		}
	case CapabilityManageTeamMembers:
		if !teamExistsInOrganization(snapshot, request.TeamID) {
			break
		}
		if isAdmin {
			return nil
		}
		if role, ok := activeTeamRole(snapshot, request.TeamID); ok && role == TeamOwner {
			return nil
		}
	case CapabilityRegisterService:
		if !teamExistsInOrganization(snapshot, request.TeamID) {
			break
		}
		if isAdmin {
			return nil
		}
		if role, ok := activeTeamRole(snapshot, request.TeamID); ok && canManageService(role) {
			return nil
		}
	case CapabilityManageService, CapabilityViewService:
		service, ok := serviceInOrganization(snapshot, request.ServiceID)
		if !ok {
			break
		}
		if isAdmin {
			return nil
		}
		if role, ok := activeTeamRole(snapshot, service.OwningTeamID); ok {
			if request.Capability == CapabilityViewService || canManageService(role) {
				return nil
			}
		}
	case CapabilityConfigureEnv:
		if isAdmin && (request.EnvironmentID == "" || environmentInOrganization(snapshot, request.EnvironmentID)) {
			return nil
		}
	case CapabilityRequestDeployment, CapabilityApproveDeployment:
		if !serviceEnvironmentIsBound(snapshot, request.ServiceID, request.EnvironmentID) {
			break
		}
		if hasEnvironmentGrant(snapshot, request.EnvironmentID, request.Capability) {
			return nil
		}
	case CapabilityReadLogs, CapabilityUseSecrets:
		if environmentInOrganization(snapshot, request.EnvironmentID) &&
			hasEnvironmentGrant(snapshot, request.EnvironmentID, request.Capability) {
			return nil
		}
	}

	return ErrAccessDenied
}

func activeOrganizationRole(snapshot AuthorizationContext) (OrganizationRole, bool) {
	var found *OrganizationMembership
	for index := range snapshot.OrganizationMemberships {
		membership := &snapshot.OrganizationMemberships[index]
		if membership.OrganizationID != snapshot.Organization.ID || membership.UserID != snapshot.User.ID {
			continue
		}
		if found != nil {
			return "", false
		}
		found = membership
	}
	if found == nil || found.Status != MembershipActive {
		return "", false
	}
	switch found.Role {
	case OrganizationAdmin, OrganizationMember:
		return found.Role, true
	default:
		return "", false
	}
}

func activeTeamRole(snapshot AuthorizationContext, teamID TeamID) (TeamRole, bool) {
	if !teamExistsInOrganization(snapshot, teamID) {
		return "", false
	}
	var found *Membership
	for index := range snapshot.TeamMemberships {
		membership := &snapshot.TeamMemberships[index]
		if membership.TeamID != teamID || membership.UserID != snapshot.User.ID {
			continue
		}
		if found != nil {
			return "", false
		}
		found = membership
	}
	if found == nil || found.Status != MembershipActive {
		return "", false
	}
	switch found.Role {
	case TeamOwner, TeamDeveloper, TeamViewer:
		return found.Role, true
	default:
		return "", false
	}
}

func canManageService(role TeamRole) bool {
	return role == TeamOwner || role == TeamDeveloper
}

func teamExistsInOrganization(snapshot AuthorizationContext, teamID TeamID) bool {
	if teamID == "" {
		return false
	}
	var found *Team
	for index := range snapshot.Teams {
		team := &snapshot.Teams[index]
		if team.ID != teamID {
			continue
		}
		if found != nil {
			return false
		}
		found = team
	}
	return found != nil && found.OrganizationID == snapshot.Organization.ID
}

func serviceInOrganization(snapshot AuthorizationContext, serviceID ServiceID) (Service, bool) {
	if serviceID == "" {
		return Service{}, false
	}
	var found *Service
	for index := range snapshot.Services {
		service := &snapshot.Services[index]
		if service.ID != serviceID {
			continue
		}
		if found != nil {
			return Service{}, false
		}
		found = service
	}
	if found == nil || found.OrganizationID != snapshot.Organization.ID ||
		!teamExistsInOrganization(snapshot, found.OwningTeamID) {
		return Service{}, false
	}
	return *found, true
}

func environmentInOrganization(snapshot AuthorizationContext, environmentID EnvironmentID) bool {
	if environmentID == "" {
		return false
	}
	var found *Environment
	for index := range snapshot.Environments {
		environment := &snapshot.Environments[index]
		if environment.ID != environmentID {
			continue
		}
		if found != nil {
			return false
		}
		found = environment
	}
	return found != nil && found.OrganizationID == snapshot.Organization.ID
}

func serviceEnvironmentIsBound(snapshot AuthorizationContext, serviceID ServiceID, environmentID EnvironmentID) bool {
	if _, ok := serviceInOrganization(snapshot, serviceID); !ok ||
		!environmentInOrganization(snapshot, environmentID) {
		return false
	}
	count := 0
	for _, binding := range snapshot.ServiceEnvironments {
		if binding.ServiceID == serviceID && binding.EnvironmentID == environmentID {
			count++
		}
	}
	return count == 1
}

func hasEnvironmentGrant(snapshot AuthorizationContext, environmentID EnvironmentID, capability Capability) bool {
	for _, grant := range snapshot.EnvironmentGrants {
		if grant.Validate() != nil || grant.OrganizationID != snapshot.Organization.ID ||
			grant.EnvironmentID != environmentID || grant.Capability != capability || grant.RevokedAt != nil {
			continue
		}
		switch grant.Principal.Kind {
		case GrantPrincipalUser:
			if grant.Principal.UserID == snapshot.User.ID {
				return true
			}
		case GrantPrincipalTeam:
			role, ok := activeTeamRole(snapshot, grant.Principal.TeamID)
			if !ok {
				continue
			}
			if (capability == CapabilityRequestDeployment || capability == CapabilityApproveDeployment) &&
				role == TeamViewer {
				continue
			}
			return true
		}
	}
	return false
}
