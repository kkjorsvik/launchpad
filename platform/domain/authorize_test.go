package domain

import (
	"testing"
	"time"
)

func TestAuthorize(t *testing.T) {
	tests := []struct {
		name      string
		request   AuthorizationRequest
		mutate    func(*AuthorizationContext)
		wantAllow bool
	}{
		{
			name:      "active organization administrator manages organization",
			request:   AuthorizationRequest{Capability: CapabilityManageOrganization},
			mutate:    setOrganizationRole(OrganizationAdmin),
			wantAllow: true,
		},
		{
			name:    "organization member cannot manage organization",
			request: AuthorizationRequest{Capability: CapabilityManageOrganization},
		},
		{
			name:    "suspended user is denied",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.User.Status = UserSuspended
			},
		},
		{
			name:    "deactivated user is denied",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.User.Status = UserDeactivated
			},
		},
		{
			name:    "suspended organization membership is denied",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.OrganizationMemberships[0].Status = MembershipSuspended
			},
		},
		{
			name:    "missing organization membership is denied",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.OrganizationMemberships = nil
			},
		},
		{
			name:    "membership for another user is denied",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.OrganizationMemberships[0].UserID = "someone-else"
			},
		},
		{
			name:    "membership for another organization is denied",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.OrganizationMemberships[0].OrganizationID = "other-org"
			},
		},
		{
			name:    "duplicate organization memberships are denied",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.OrganizationMemberships = append(snapshot.OrganizationMemberships, snapshot.OrganizationMemberships[0])
			},
		},
		{
			name:    "unknown organization role is denied",
			request: AuthorizationRequest{Capability: CapabilityManageOrganization},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.OrganizationMemberships[0].Role = OrganizationRole("owner")
			},
		},
		{
			name:    "inactive organization is denied",
			request: AuthorizationRequest{Capability: CapabilityManageOrganization},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.Organization.Status = OrganizationArchived
				snapshot.OrganizationMemberships[0].Role = OrganizationAdmin
			},
		},
		{
			name:    "missing user ID is denied",
			request: AuthorizationRequest{Capability: CapabilityManageOrganization},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.User.ID = ""
			},
		},
		{
			name:    "missing organization ID is denied",
			request: AuthorizationRequest{Capability: CapabilityManageOrganization},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.Organization.ID = ""
			},
		},
		{
			name:      "organization administrator manages a valid team",
			request:   AuthorizationRequest{Capability: CapabilityManageTeamMembers, TeamID: "team-a"},
			mutate:    setOrganizationRole(OrganizationAdmin),
			wantAllow: true,
		},
		{
			name:      "team owner manages own membership",
			request:   AuthorizationRequest{Capability: CapabilityManageTeamMembers, TeamID: "team-a"},
			mutate:    setTeamRole(TeamOwner),
			wantAllow: true,
		},
		{
			name:    "team developer cannot manage membership",
			request: AuthorizationRequest{Capability: CapabilityManageTeamMembers, TeamID: "team-a"},
		},
		{
			name:    "team viewer cannot manage membership",
			request: AuthorizationRequest{Capability: CapabilityManageTeamMembers, TeamID: "team-a"},
			mutate:  setTeamRole(TeamViewer),
		},
		{
			name:    "owner cannot manage another team membership",
			request: AuthorizationRequest{Capability: CapabilityManageTeamMembers, TeamID: "team-b"},
			mutate:  setTeamRole(TeamOwner),
		},
		{
			name:    "suspended team membership grants no team capability",
			request: AuthorizationRequest{Capability: CapabilityManageTeamMembers, TeamID: "team-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.TeamMemberships[0].Role = TeamOwner
				snapshot.TeamMemberships[0].Status = MembershipSuspended
			},
		},
		{
			name:    "team membership for another user grants no capability",
			request: AuthorizationRequest{Capability: CapabilityManageTeamMembers, TeamID: "team-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.TeamMemberships[0].Role = TeamOwner
				snapshot.TeamMemberships[0].UserID = "someone-else"
			},
		},
		{
			name:    "unknown team role is denied",
			request: AuthorizationRequest{Capability: CapabilityManageTeamMembers, TeamID: "team-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.TeamMemberships[0].Role = TeamRole("admin")
			},
		},
		{
			name:    "duplicate team memberships are denied",
			request: AuthorizationRequest{Capability: CapabilityManageTeamMembers, TeamID: "team-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.TeamMemberships[0].Role = TeamOwner
				snapshot.TeamMemberships = append(snapshot.TeamMemberships, snapshot.TeamMemberships[0])
			},
		},
		{
			name:      "owner registers a service for own team",
			request:   AuthorizationRequest{Capability: CapabilityRegisterService, TeamID: "team-a"},
			mutate:    setTeamRole(TeamOwner),
			wantAllow: true,
		},
		{
			name:      "developer registers a service for own team",
			request:   AuthorizationRequest{Capability: CapabilityRegisterService, TeamID: "team-a"},
			wantAllow: true,
		},
		{
			name:    "viewer cannot register a service",
			request: AuthorizationRequest{Capability: CapabilityRegisterService, TeamID: "team-a"},
			mutate:  setTeamRole(TeamViewer),
		},
		{
			name:      "administrator registers for a valid other team",
			request:   AuthorizationRequest{Capability: CapabilityRegisterService, TeamID: "team-b"},
			mutate:    setOrganizationRole(OrganizationAdmin),
			wantAllow: true,
		},
		{
			name:    "registration for missing team is denied",
			request: AuthorizationRequest{Capability: CapabilityRegisterService, TeamID: "missing"},
			mutate:  setOrganizationRole(OrganizationAdmin),
		},
		{
			name:      "team developer manages service owned by own team",
			request:   AuthorizationRequest{Capability: CapabilityManageService, ServiceID: "service-a"},
			wantAllow: true,
		},
		{
			name:      "team owner manages service owned by own team",
			request:   AuthorizationRequest{Capability: CapabilityManageService, ServiceID: "service-a"},
			mutate:    setTeamRole(TeamOwner),
			wantAllow: true,
		},
		{
			name:      "team member views service owned by own team",
			request:   AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			wantAllow: true,
		},
		{
			name:    "viewer cannot manage own team's service",
			request: AuthorizationRequest{Capability: CapabilityManageService, ServiceID: "service-a"},
			mutate:  setTeamRole(TeamViewer),
		},
		{
			name:    "team member cannot view another team's service",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-b"},
		},
		{
			name:      "administrator manages another team's service",
			request:   AuthorizationRequest{Capability: CapabilityManageService, ServiceID: "service-b"},
			mutate:    setOrganizationRole(OrganizationAdmin),
			wantAllow: true,
		},
		{
			name:    "service in another organization is denied",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.Services[0].OrganizationID = "other-org"
			},
		},
		{
			name:    "service with owner team in another organization is denied",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.Teams[0].OrganizationID = "other-org"
			},
		},
		{
			name:    "duplicate service records are denied",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.Services = append(snapshot.Services, snapshot.Services[0])
			},
		},
		{
			name:    "duplicate owning team records are denied",
			request: AuthorizationRequest{Capability: CapabilityViewService, ServiceID: "service-a"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.Teams = append(snapshot.Teams, snapshot.Teams[0])
			},
		},
		{
			name:      "administrator configures environments",
			request:   AuthorizationRequest{Capability: CapabilityConfigureEnv},
			mutate:    setOrganizationRole(OrganizationAdmin),
			wantAllow: true,
		},
		{
			name:      "administrator configures an existing environment",
			request:   AuthorizationRequest{Capability: CapabilityConfigureEnv, EnvironmentID: "dev"},
			mutate:    setOrganizationRole(OrganizationAdmin),
			wantAllow: true,
		},
		{
			name:    "administrator cannot configure an environment in another organization",
			request: AuthorizationRequest{Capability: CapabilityConfigureEnv, EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				setOrganizationRole(OrganizationAdmin)(snapshot)
				snapshot.Environments[0].OrganizationID = "other-org"
			},
		},
		{
			name:    "organization member cannot configure environments",
			request: AuthorizationRequest{Capability: CapabilityConfigureEnv},
		},
		{
			name:    "organization administrator has no implicit deployment request grant",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:  setOrganizationRole(OrganizationAdmin),
		},
		{
			name:    "organization administrator has no implicit approval grant",
			request: AuthorizationRequest{Capability: CapabilityApproveDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:  setOrganizationRole(OrganizationAdmin),
		},
		{
			name:      "direct request grant permits user on bound service",
			request:   AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:    appendGrant(userEnvironmentGrant(CapabilityRequestDeployment, "user-a")),
			wantAllow: true,
		},
		{
			name:      "direct approval grant permits user on bound service",
			request:   AuthorizationRequest{Capability: CapabilityApproveDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:    appendGrant(userEnvironmentGrant(CapabilityApproveDeployment, "user-a")),
			wantAllow: true,
		},
		{
			name:    "direct grant for another user is denied",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:  appendGrant(userEnvironmentGrant(CapabilityRequestDeployment, "someone-else")),
		},
		{
			name:    "request grant does not imply approval",
			request: AuthorizationRequest{Capability: CapabilityApproveDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:  appendGrant(userEnvironmentGrant(CapabilityRequestDeployment, "user-a")),
		},
		{
			name:    "approval grant does not imply request",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:  appendGrant(userEnvironmentGrant(CapabilityApproveDeployment, "user-a")),
		},
		{
			name:      "direct grant can authorize a viewer",
			request:   AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:    compose(setTeamRole(TeamViewer), appendGrant(userEnvironmentGrant(CapabilityRequestDeployment, "user-a"))),
			wantAllow: true,
		},
		{
			name:      "team owner grant authorizes owner",
			request:   AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:    appendGrant(teamEnvironmentGrant(CapabilityRequestDeployment, "team-a")),
			wantAllow: true,
		},
		{
			name:      "team owner approval grant authorizes owner",
			request:   AuthorizationRequest{Capability: CapabilityApproveDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:    compose(setTeamRole(TeamOwner), appendGrant(teamEnvironmentGrant(CapabilityApproveDeployment, "team-a"))),
			wantAllow: true,
		},
		{
			name:      "team developer grant authorizes developer",
			request:   AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:    setTeamRoleAndGrant(TeamDeveloper, CapabilityRequestDeployment),
			wantAllow: true,
		},
		{
			name:    "team viewer grant does not authorize deployment",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:  setTeamRoleAndGrant(TeamViewer, CapabilityRequestDeployment),
		},
		{
			name:    "team viewer grant does not authorize approval",
			request: AuthorizationRequest{Capability: CapabilityApproveDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:  setTeamRoleAndGrant(TeamViewer, CapabilityApproveDeployment),
		},
		{
			name:    "team grant is ineffective for a nonmember",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.TeamMemberships = nil
				snapshot.EnvironmentGrants = []EnvironmentGrant{teamEnvironmentGrant(CapabilityRequestDeployment, "team-a")}
			},
		},
		{
			name:    "grant cannot authorize an unbound service",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.ServiceEnvironments = nil
				snapshot.EnvironmentGrants = []EnvironmentGrant{userEnvironmentGrant(CapabilityRequestDeployment, "user-a")}
			},
		},
		{
			name:    "duplicate service environment bindings fail closed",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.EnvironmentGrants = []EnvironmentGrant{userEnvironmentGrant(CapabilityRequestDeployment, "user-a")}
				snapshot.ServiceEnvironments = append(snapshot.ServiceEnvironments, snapshot.ServiceEnvironments[0])
			},
		},
		{
			name:    "environment in another organization is denied",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.Environments[0].OrganizationID = "other-org"
				snapshot.EnvironmentGrants = []EnvironmentGrant{userEnvironmentGrant(CapabilityRequestDeployment, "user-a")}
			},
		},
		{
			name:    "duplicate environment records fail closed",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				snapshot.Environments = append(snapshot.Environments, snapshot.Environments[0])
				snapshot.EnvironmentGrants = []EnvironmentGrant{userEnvironmentGrant(CapabilityRequestDeployment, "user-a")}
			},
		},
		{
			name:    "grant for another organization is denied",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				grant := userEnvironmentGrant(CapabilityRequestDeployment, "user-a")
				grant.OrganizationID = "other-org"
				snapshot.EnvironmentGrants = []EnvironmentGrant{grant}
			},
		},
		{
			name:    "grant for another environment is denied",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				grant := userEnvironmentGrant(CapabilityRequestDeployment, "user-a")
				grant.EnvironmentID = "prod"
				snapshot.EnvironmentGrants = []EnvironmentGrant{grant}
			},
		},
		{
			name:    "revoked grant is denied",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				grant := userEnvironmentGrant(CapabilityRequestDeployment, "user-a")
				revokedAt := grant.GrantedAt.Add(time.Minute)
				grant.RevokedAt = &revokedAt
				snapshot.EnvironmentGrants = []EnvironmentGrant{grant}
			},
		},
		{
			name:    "malformed grant is denied",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				grant := userEnvironmentGrant(CapabilityRequestDeployment, "user-a")
				grant.ID = ""
				snapshot.EnvironmentGrants = []EnvironmentGrant{grant}
			},
		},
		{
			name:    "grant revoked before it was granted is malformed",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				grant := userEnvironmentGrant(CapabilityRequestDeployment, "user-a")
				revokedAt := grant.GrantedAt.Add(-time.Second)
				grant.RevokedAt = &revokedAt
				snapshot.EnvironmentGrants = []EnvironmentGrant{grant}
			},
		},
		{
			name:    "invalid grant principal is denied",
			request: AuthorizationRequest{Capability: CapabilityRequestDeployment, ServiceID: "service-a", EnvironmentID: "dev"},
			mutate: func(snapshot *AuthorizationContext) {
				grant := userEnvironmentGrant(CapabilityRequestDeployment, "user-a")
				grant.Principal.TeamID = "team-a"
				snapshot.EnvironmentGrants = []EnvironmentGrant{grant}
			},
		},
		{
			name:      "team viewer may use explicit log grant",
			request:   AuthorizationRequest{Capability: CapabilityReadLogs, EnvironmentID: "dev"},
			mutate:    compose(setTeamRole(TeamViewer), appendGrant(teamEnvironmentGrant(CapabilityReadLogs, "team-a"))),
			wantAllow: true,
		},
		{
			name:      "secret use requires explicit grant",
			request:   AuthorizationRequest{Capability: CapabilityUseSecrets, EnvironmentID: "dev"},
			mutate:    appendGrant(userEnvironmentGrant(CapabilityUseSecrets, "user-a")),
			wantAllow: true,
		},
		{
			name:    "log and secret grants are not implied by service access",
			request: AuthorizationRequest{Capability: CapabilityReadLogs, EnvironmentID: "dev"},
		},
		{
			name:    "unknown capability is denied",
			request: AuthorizationRequest{Capability: Capability("deployment.execute"), ServiceID: "service-a", EnvironmentID: "dev"},
			mutate:  setOrganizationRole(OrganizationAdmin),
		},
		{
			name:    "missing service identifier is denied",
			request: AuthorizationRequest{Capability: CapabilityViewService},
		},
		{
			name:    "missing environment identifier is denied",
			request: AuthorizationRequest{Capability: CapabilityUseSecrets},
			mutate:  appendGrant(userEnvironmentGrant(CapabilityUseSecrets, "user-a")),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			snapshot := authorizationTestSnapshot()
			if test.mutate != nil {
				test.mutate(&snapshot)
			}
			err := Authorize(snapshot, test.request)
			if gotAllow := err == nil; gotAllow != test.wantAllow {
				t.Fatalf("Authorize() error = %v, wantAllow %t", err, test.wantAllow)
			}
		})
	}
}

func authorizationTestSnapshot() AuthorizationContext {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return AuthorizationContext{
		User:         User{ID: "user-a", Status: UserActive},
		Organization: Organization{ID: "org-a", Status: OrganizationActive},
		OrganizationMemberships: []OrganizationMembership{{ID: "org-member-a", OrganizationID: "org-a", UserID: "user-a",
			Role: OrganizationMember, Status: MembershipActive, CreatedAt: now}},
		Teams: []Team{
			{ID: "team-a", OrganizationID: "org-a"},
			{ID: "team-b", OrganizationID: "org-a"},
		},
		TeamMemberships: []Membership{{ID: "team-member-a", TeamID: "team-a", UserID: "user-a",
			Role: TeamDeveloper, Status: MembershipActive, CreatedAt: now}},
		Services: []Service{
			{ID: "service-a", OrganizationID: "org-a", OwningTeamID: "team-a"},
			{ID: "service-b", OrganizationID: "org-a", OwningTeamID: "team-b"},
		},
		Environments:        []Environment{{ID: "dev", OrganizationID: "org-a", ApprovalPolicy: ApprovalRequired}},
		ServiceEnvironments: []ServiceEnvironment{{ID: "binding-a", ServiceID: "service-a", EnvironmentID: "dev", CreatedAt: now}},
	}
}

func setOrganizationRole(role OrganizationRole) func(*AuthorizationContext) {
	return func(snapshot *AuthorizationContext) {
		snapshot.OrganizationMemberships[0].Role = role
	}
}

func setTeamRole(role TeamRole) func(*AuthorizationContext) {
	return func(snapshot *AuthorizationContext) {
		snapshot.TeamMemberships[0].Role = role
	}
}

func setTeamRoleAndGrant(role TeamRole, capability Capability) func(*AuthorizationContext) {
	return compose(setTeamRole(role), appendGrant(teamEnvironmentGrant(capability, "team-a")))
}

func appendGrant(grant EnvironmentGrant) func(*AuthorizationContext) {
	return func(snapshot *AuthorizationContext) {
		snapshot.EnvironmentGrants = append(snapshot.EnvironmentGrants, grant)
	}
}

func compose(mutations ...func(*AuthorizationContext)) func(*AuthorizationContext) {
	return func(snapshot *AuthorizationContext) {
		for _, mutate := range mutations {
			mutate(snapshot)
		}
	}
}

func userEnvironmentGrant(capability Capability, userID UserID) EnvironmentGrant {
	return EnvironmentGrant{
		ID: "grant-a", OrganizationID: "org-a", EnvironmentID: "dev",
		Principal: GrantPrincipal{Kind: GrantPrincipalUser, UserID: userID}, Capability: capability,
		GrantedBy: "admin-a", GrantedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
}

func teamEnvironmentGrant(capability Capability, teamID TeamID) EnvironmentGrant {
	grant := userEnvironmentGrant(capability, "")
	grant.Principal = GrantPrincipal{Kind: GrantPrincipalTeam, TeamID: teamID}
	return grant
}
