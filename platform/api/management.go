package api

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/operational"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

type ManagementRepository interface {
	ListUsers(context.Context, domain.UserID, domain.OrganizationID) ([]domain.OrganizationUser, error)
	ProvisionUser(context.Context, domain.UserID, domain.OrganizationID, string, string, domain.OrganizationRole) (domain.User, error)
	SetOrganizationMembership(context.Context, domain.UserID, domain.OrganizationID, domain.UserID, domain.OrganizationRole, domain.MembershipStatus) error
	SetUserStatus(context.Context, domain.UserID, domain.OrganizationID, domain.UserID, domain.UserStatus) error
	ListTeams(context.Context, domain.UserID, domain.OrganizationID) ([]domain.Team, error)
	CreateTeam(context.Context, domain.UserID, domain.OrganizationID, string, string) (domain.Team, error)
	ListTeamUsers(context.Context, domain.UserID, domain.OrganizationID, domain.TeamID) ([]domain.TeamUser, error)
	SetTeamMembership(context.Context, domain.UserID, domain.OrganizationID, domain.TeamID, domain.UserID, domain.TeamRole, domain.MembershipStatus) error
	ListProjects(context.Context, domain.UserID, domain.OrganizationID) ([]domain.Project, error)
	CreateProject(context.Context, domain.UserID, domain.OrganizationID, string, string) (domain.Project, error)
	CreateService(context.Context, domain.UserID, domain.OrganizationID, domain.TeamID, *domain.ProjectID, []domain.EnvironmentID, string, string) (domain.Service, error)
	ListServiceRepositories(context.Context, domain.OrganizationID, domain.ServiceID) ([]domain.ServiceRepository, error)
	LinkServiceRepository(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, string, string) (domain.ServiceRepository, error)
	UnlinkServiceRepository(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, domain.ServiceRepositoryID) error
	RecordServiceRepositoryVerification(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, domain.ServiceRepositoryID, sourcecontrol.RepositoryVerification) (domain.ServiceRepository, error)
	ListServiceReleases(context.Context, domain.OrganizationID, domain.ServiceID) ([]domain.Release, error)
	CreateRelease(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, string, []domain.ReleaseSourceRegistration, string) (domain.Release, error)
	ListDeploymentRequests(context.Context, domain.OrganizationID, domain.ServiceID) ([]domain.DeploymentRequestSummary, error)
	CreateDeploymentRequest(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, domain.EnvironmentID, domain.ReleaseID, string) (domain.DeploymentRequest, bool, error)
	CreateApproval(context.Context, domain.UserID, domain.OrganizationID, domain.DeploymentRequestID, domain.ApprovalDecision) (domain.Approval, error)
	ListEnvironments(context.Context, domain.UserID, domain.OrganizationID) ([]domain.Environment, error)
	CreateEnvironment(context.Context, domain.UserID, domain.OrganizationID, string, string, domain.DeploymentApprovalPolicy) (domain.Environment, error)
	ListEnvironmentGrants(context.Context, domain.UserID, domain.OrganizationID, domain.EnvironmentID) ([]domain.EnvironmentGrant, error)
	CreateEnvironmentGrant(context.Context, domain.UserID, domain.OrganizationID, domain.EnvironmentID, domain.GrantPrincipal, domain.Capability) (domain.EnvironmentGrant, error)
	RevokeEnvironmentGrant(context.Context, domain.UserID, domain.OrganizationID, domain.EnvironmentID, domain.EnvironmentGrantID) error
	ListInvitations(context.Context, domain.UserID, domain.OrganizationID) ([]domain.Invitation, error)
	CreateInvitation(context.Context, domain.UserID, domain.OrganizationID, string, domain.OrganizationRole, *domain.TeamID, *domain.TeamRole) (domain.Invitation, string, error)
	RevokeInvitation(context.Context, domain.UserID, domain.OrganizationID, domain.InvitationID) error
	AcceptInvitation(context.Context, domain.OrganizationID, domain.VerifiedExternalIdentity, string) (domain.User, error)
}

type identityIssuer interface {
	IdentityIssuer() string
}

type managedUserResponse struct {
	ID               domain.UserID           `json:"id"`
	Email            string                  `json:"email,omitempty"`
	Status           domain.UserStatus       `json:"status"`
	OrganizationRole domain.OrganizationRole `json:"organization_role"`
	MembershipStatus domain.MembershipStatus `json:"membership_status"`
	CreatedAt        string                  `json:"created_at"`
}

type teamResponse struct {
	ID   domain.TeamID `json:"id"`
	Slug string        `json:"slug"`
	Name string        `json:"name"`
}

type projectResponse struct {
	ID   domain.ProjectID `json:"id"`
	Slug string           `json:"slug"`
	Name string           `json:"name"`
}

type serviceResponse struct {
	Revision                  int64                  `json:"revision"`
	ID                        domain.ServiceID       `json:"id"`
	Slug                      string                 `json:"slug"`
	Name                      string                 `json:"name"`
	OwningTeamID              domain.TeamID          `json:"owning_team_id"`
	ProjectID                 *domain.ProjectID      `json:"project_id,omitempty"`
	Environments              []domain.EnvironmentID `json:"environment_ids"`
	RequestableEnvironmentIDs []domain.EnvironmentID `json:"requestable_environment_ids"`
}

type releaseResponse struct {
	ID           domain.ReleaseID        `json:"id"`
	ServiceID    domain.ServiceID        `json:"service_id"`
	SourceCommit string                  `json:"source_commit,omitempty"`
	Sources      []releaseSourceResponse `json:"sources"`
	// ImageDigest is the legacy compatibility projection: the digest of the
	// release's single OCI image, or "" for static-only and multi-artifact
	// releases. Typed clients should read Artifacts.
	ImageDigest           string                      `json:"image_digest"`
	Artifacts             []releaseArtifactResponse   `json:"artifacts"`
	CreatedBy             domain.UserID               `json:"created_by"`
	CreatedAt             string                      `json:"created_at"`
	CreatedByMachineID    *domain.MachineIdentityID   `json:"created_by_machine_id,omitempty"`
	CreatedByCredentialID *domain.MachineCredentialID `json:"created_by_credential_id,omitempty"`
}

type releaseSourceResponse struct {
	ID                  domain.ReleaseSourceID     `json:"id"`
	ServiceRepositoryID domain.ServiceRepositoryID `json:"service_repository_id"`
	RepositoryID        domain.RepositoryID        `json:"repository_id"`
	RepositoryURL       string                     `json:"repository_url"`
	SourcePath          string                     `json:"source_path"`
	Commit              string                     `json:"commit"`
}

type serviceRepositoryResponse struct {
	ProviderConnectionID domain.ProviderConnectionID `json:"provider_connection_id,omitempty"`
	RoutingRevision      int64                       `json:"routing_revision"`
	ID                   domain.ServiceRepositoryID  `json:"id"`
	RepositoryID         domain.RepositoryID         `json:"repository_id"`
	RepositoryURL        string                      `json:"repository_url"`
	Provider             string                      `json:"provider,omitempty"`
	ProviderID           string                      `json:"provider_repository_id,omitempty"`
	DefaultBranch        string                      `json:"default_branch,omitempty"`
	VerifiedAt           *string                     `json:"verified_at,omitempty"`
	ServiceID            domain.ServiceID            `json:"service_id"`
	SourcePath           string                      `json:"source_path"`
	LinkedBy             domain.UserID               `json:"linked_by"`
	LinkedAt             string                      `json:"linked_at"`
}

type environmentResponse struct {
	ID             domain.EnvironmentID            `json:"id"`
	Slug           string                          `json:"slug"`
	Name           string                          `json:"name"`
	ApprovalPolicy domain.DeploymentApprovalPolicy `json:"approval_policy"`
}

type teamMemberResponse struct {
	UserID           domain.UserID           `json:"user_id"`
	Email            string                  `json:"email,omitempty"`
	Status           domain.UserStatus       `json:"user_status"`
	Role             domain.TeamRole         `json:"role"`
	MembershipStatus domain.MembershipStatus `json:"membership_status"`
}

type environmentGrantResponse struct {
	ID            domain.EnvironmentGrantID `json:"id"`
	EnvironmentID domain.EnvironmentID      `json:"environment_id"`
	Principal     grantPrincipalResponse    `json:"principal"`
	Capability    domain.Capability         `json:"capability"`
	GrantedBy     domain.UserID             `json:"granted_by"`
	GrantedAt     string                    `json:"granted_at"`
	RevokedAt     *string                   `json:"revoked_at,omitempty"`
}

type grantPrincipalResponse struct {
	Kind   domain.GrantPrincipalKind `json:"kind"`
	UserID domain.UserID             `json:"user_id,omitempty"`
	TeamID domain.TeamID             `json:"team_id,omitempty"`
}

type invitationResponse struct {
	ID               domain.InvitationID     `json:"id"`
	Email            string                  `json:"email"`
	OrganizationRole domain.OrganizationRole `json:"organization_role"`
	TeamID           *domain.TeamID          `json:"team_id,omitempty"`
	TeamRole         *domain.TeamRole        `json:"team_role,omitempty"`
	CreatedBy        domain.UserID           `json:"created_by"`
	CreatedAt        string                  `json:"created_at"`
	ExpiresAt        string                  `json:"expires_at"`
	AcceptedAt       *string                 `json:"accepted_at,omitempty"`
	RevokedAt        *string                 `json:"revoked_at,omitempty"`
	Status           string                  `json:"status"`
}

func (h *Handler) registerManagementRoutes(mux *http.ServeMux, authenticator Authenticator) {
	mux.Handle("GET /v1/users", RequireAuthentication(authenticator, http.HandlerFunc(h.listUsers)))
	mux.Handle("POST /v1/users", RequireAuthentication(authenticator, http.HandlerFunc(h.provisionUser)))
	mux.Handle("PUT /v1/users/{userID}/membership", RequireAuthentication(authenticator, http.HandlerFunc(h.updateOrganizationMembership)))
	mux.Handle("PUT /v1/users/{userID}/status", RequireAuthentication(authenticator, http.HandlerFunc(h.updateUserStatus)))
	mux.Handle("GET /v1/teams", RequireAuthentication(authenticator, http.HandlerFunc(h.listTeams)))
	mux.Handle("POST /v1/teams", RequireAuthentication(authenticator, http.HandlerFunc(h.createTeam)))
	mux.Handle("GET /v1/teams/{teamID}/members", RequireAuthentication(authenticator, http.HandlerFunc(h.listTeamUsers)))
	mux.Handle("PUT /v1/teams/{teamID}/members/{userID}", RequireAuthentication(authenticator, http.HandlerFunc(h.updateTeamMembership)))
	mux.Handle("POST /v1/services", RequireAuthentication(authenticator, http.HandlerFunc(h.createService)))
	mux.Handle("PUT /v1/services/{serviceID}", RequireAuthentication(authenticator, http.HandlerFunc(h.updateServiceMetadata)))
	mux.Handle("POST /v1/services/{serviceID}/environments", RequireAuthentication(authenticator, http.HandlerFunc(h.addServiceEnvironment)))
	mux.Handle("GET /v1/services/{serviceID}/repositories", RequireAuthentication(authenticator, http.HandlerFunc(h.listServiceRepositories)))
	mux.Handle("POST /v1/services/{serviceID}/repositories", RequireAuthentication(authenticator, http.HandlerFunc(h.linkServiceRepository)))
	mux.Handle("DELETE /v1/services/{serviceID}/repositories/{linkID}", RequireAuthentication(authenticator, http.HandlerFunc(h.unlinkServiceRepository)))
	mux.Handle("POST /v1/services/{serviceID}/repositories/{linkID}/verify", RequireAuthentication(authenticator, http.HandlerFunc(h.verifyServiceRepository)))
	mux.Handle("GET /v1/services/{serviceID}/releases", RequireAuthentication(authenticator, http.HandlerFunc(h.listServiceReleases)))
	mux.Handle("POST /v1/services/{serviceID}/releases", RequireAuthentication(authenticator, http.HandlerFunc(h.createRelease)))
	mux.Handle("GET /v1/services/{serviceID}/deployment-requests", RequireAuthentication(authenticator, http.HandlerFunc(h.listDeploymentRequests)))
	mux.Handle("POST /v1/services/{serviceID}/deployment-requests", RequireAuthentication(authenticator, http.HandlerFunc(h.createDeploymentRequest)))
	mux.Handle("POST /v1/deployment-requests/{requestID}/approval", RequireAuthentication(authenticator, http.HandlerFunc(h.createApproval)))
	mux.Handle("GET /v1/environments", RequireAuthentication(authenticator, http.HandlerFunc(h.listEnvironments)))
	mux.Handle("POST /v1/environments", RequireAuthentication(authenticator, http.HandlerFunc(h.createEnvironment)))
	mux.Handle("GET /v1/projects", RequireAuthentication(authenticator, http.HandlerFunc(h.listProjects)))
	mux.Handle("POST /v1/projects", RequireAuthentication(authenticator, http.HandlerFunc(h.createProject)))
	mux.Handle("GET /v1/environments/{environmentID}/grants", RequireAuthentication(authenticator, http.HandlerFunc(h.listEnvironmentGrants)))
	mux.Handle("POST /v1/environments/{environmentID}/grants", RequireAuthentication(authenticator, http.HandlerFunc(h.createEnvironmentGrant)))
	mux.Handle("DELETE /v1/environments/{environmentID}/grants/{grantID}", RequireAuthentication(authenticator, http.HandlerFunc(h.revokeEnvironmentGrant)))
	mux.Handle("GET /v1/invitations", RequireAuthentication(authenticator, http.HandlerFunc(h.listInvitations)))
	mux.Handle("POST /v1/invitations", RequireAuthentication(authenticator, http.HandlerFunc(h.createInvitation)))
	mux.Handle("DELETE /v1/invitations/{invitationID}", RequireAuthentication(authenticator, http.HandlerFunc(h.revokeInvitation)))
	if externalAuthenticator, ok := authenticator.(ExternalAuthenticator); ok {
		mux.Handle("POST /v1/invitations/accept", RequireExternalAuthentication(externalAuthenticator, http.HandlerFunc(h.acceptInvitation)))
	} else {
		mux.HandleFunc("POST /v1/invitations/accept", func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusServiceUnavailable, "authentication_unavailable")
		})
	}
}

func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	users, err := h.management.ListUsers(r.Context(), principal.UserID, h.organizationID)
	if err != nil {
		operational.Event(r.Context(), "organization_user_list_error")
		writeManagementError(w, err)
		return
	}
	response := make([]managedUserResponse, 0, len(users))
	for _, item := range users {
		response = append(response, managedUserResponse{ID: item.User.ID, Email: item.User.Email, Status: item.User.Status,
			OrganizationRole: item.Membership.Role, MembershipStatus: item.Membership.Status,
			CreatedAt: item.User.CreatedAt.UTC().Format(time.RFC3339Nano)})
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) provisionUser(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	issuer, ok := h.authenticator.(identityIssuer)
	if !ok || strings.TrimSpace(issuer.IdentityIssuer()) == "" {
		writeError(w, http.StatusServiceUnavailable, "identity_provisioning_unavailable")
		return
	}
	var input struct {
		Subject string `json:"subject"`
		Role    string `json:"organization_role"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	role := domain.OrganizationRole(input.Role)
	if strings.TrimSpace(input.Subject) == "" || (role != domain.OrganizationAdmin && role != domain.OrganizationMember) {
		writeError(w, http.StatusBadRequest, "invalid_user")
		return
	}
	user, err := h.management.ProvisionUser(r.Context(), principal.UserID, h.organizationID, issuer.IdentityIssuer(), strings.TrimSpace(input.Subject), role)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, managedUserResponse{ID: user.ID, Email: user.Email, Status: user.Status, OrganizationRole: role,
		MembershipStatus: domain.MembershipActive, CreatedAt: user.CreatedAt.UTC().Format(time.RFC3339Nano)})
}

func (h *Handler) updateOrganizationMembership(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	targetID := domain.UserID(r.PathValue("userID"))
	if targetID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var input struct {
		Role   string `json:"role"`
		Status string `json:"status"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	role, status := domain.OrganizationRole(input.Role), domain.MembershipStatus(input.Status)
	if (role != domain.OrganizationAdmin && role != domain.OrganizationMember) || (status != domain.MembershipActive && status != domain.MembershipSuspended) {
		writeError(w, http.StatusBadRequest, "invalid_membership")
		return
	}
	if err := h.management.SetOrganizationMembership(r.Context(), principal.UserID, h.organizationID, targetID, role, status); err != nil {
		writeManagementError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) updateUserStatus(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	targetID := domain.UserID(r.PathValue("userID"))
	if targetID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var input struct {
		Status string `json:"status"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	status := domain.UserStatus(input.Status)
	if status != domain.UserActive && status != domain.UserSuspended && status != domain.UserDeactivated {
		writeError(w, http.StatusBadRequest, "invalid_user_status")
		return
	}
	if err := h.management.SetUserStatus(r.Context(), principal.UserID, h.organizationID, targetID, status); err != nil {
		writeManagementError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listTeams(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFromContext(r.Context())
	snapshot, ok := h.loadAuthorizationContext(w, r)
	if !ok {
		return
	}
	// Only an active user with exactly one active membership in the active
	// organization may list teams; anyone else sees nothing.
	role, active := activeOrganizationRole(snapshot)
	if !active {
		writeJSON(w, http.StatusOK, []teamResponse{})
		return
	}
	teams, err := h.management.ListTeams(r.Context(), principal.UserID, h.organizationID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	visible := make([]teamResponse, 0, len(teams))
	for _, team := range teams {
		if role != domain.OrganizationAdmin && !hasActiveTeamMembership(snapshot, team.ID) {
			continue
		}
		visible = append(visible, teamResponse{ID: team.ID, Slug: team.Slug, Name: team.Name})
	}
	writeJSON(w, http.StatusOK, visible)
}

func (h *Handler) createTeam(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	var input struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	// A JSON null or empty object decodes to empty fields; do not hand those to storage.
	if input.Slug == "" || strings.TrimSpace(input.Name) == "" {
		writeError(w, http.StatusBadRequest, "invalid_team")
		return
	}
	team, err := h.management.CreateTeam(r.Context(), principal.UserID, h.organizationID, input.Slug, input.Name)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, teamResponse{ID: team.ID, Slug: team.Slug, Name: team.Name})
}

func (h *Handler) listTeamUsers(w http.ResponseWriter, r *http.Request) {
	teamID := domain.TeamID(r.PathValue("teamID"))
	if teamID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageTeamMembers, TeamID: teamID})
	if !ok {
		return
	}
	users, err := h.management.ListTeamUsers(r.Context(), principal.UserID, h.organizationID, teamID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := make([]teamMemberResponse, 0, len(users))
	for _, item := range users {
		response = append(response, teamMemberResponse{UserID: item.User.ID, Email: item.User.Email, Status: item.User.Status,
			Role: item.Membership.Role, MembershipStatus: item.Membership.Status})
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) updateTeamMembership(w http.ResponseWriter, r *http.Request) {
	teamID, targetID := domain.TeamID(r.PathValue("teamID")), domain.UserID(r.PathValue("userID"))
	if teamID == "" || targetID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageTeamMembers, TeamID: teamID})
	if !ok {
		return
	}
	var input struct {
		Role   string `json:"role"`
		Status string `json:"status"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	role, status := domain.TeamRole(input.Role), domain.MembershipStatus(input.Status)
	if (role != domain.TeamOwner && role != domain.TeamDeveloper && role != domain.TeamViewer) ||
		(status != domain.MembershipActive && status != domain.MembershipSuspended) {
		writeError(w, http.StatusBadRequest, "invalid_team_membership")
		return
	}
	if err := h.management.SetTeamMembership(r.Context(), principal.UserID, h.organizationID, teamID, targetID, role, status); err != nil {
		writeManagementError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listProjects(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	projects, err := h.management.ListProjects(r.Context(), principal.UserID, h.organizationID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := make([]projectResponse, 0, len(projects))
	for _, project := range projects {
		response = append(response, projectResponse{ID: project.ID, Slug: project.Slug, Name: project.Name})
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) createService(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Slug           string                 `json:"slug"`
		Name           string                 `json:"name"`
		OwningTeamID   domain.TeamID          `json:"owning_team_id"`
		ProjectID      domain.ProjectID       `json:"project_id"`
		EnvironmentIDs []domain.EnvironmentID `json:"environment_ids"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	input.Slug, input.Name = strings.TrimSpace(input.Slug), strings.TrimSpace(input.Name)
	if input.OwningTeamID == "" || !validResourceSlug(input.Slug) || input.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_service")
		return
	}
	if !validServiceEnvironmentIDs(input.EnvironmentIDs) {
		writeError(w, http.StatusBadRequest, "invalid_service_environments")
		return
	}
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{
		Capability: domain.CapabilityRegisterService,
		TeamID:     input.OwningTeamID,
	})
	if !ok {
		return
	}
	var projectID *domain.ProjectID
	if input.ProjectID != "" {
		projectID = &input.ProjectID
	}
	service, err := h.management.CreateService(r.Context(), principal.UserID, h.organizationID,
		input.OwningTeamID, projectID, input.EnvironmentIDs, input.Slug, input.Name)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, serviceResponse{
		ID: service.ID, Revision: service.Revision, Slug: service.Slug, Name: service.Name,
		OwningTeamID: service.OwningTeamID, ProjectID: service.ProjectID, Environments: input.EnvironmentIDs,
	})
}

func (h *Handler) listServiceRepositories(w http.ResponseWriter, r *http.Request) {
	serviceID := domain.ServiceID(r.PathValue("serviceID"))
	_, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityViewService, ServiceID: serviceID})
	if !ok {
		return
	}
	links, err := h.management.ListServiceRepositories(r.Context(), h.organizationID, serviceID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := make([]serviceRepositoryResponse, 0, len(links))
	for _, link := range links {
		response = append(response, formatServiceRepository(link))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) linkServiceRepository(w http.ResponseWriter, r *http.Request) {
	serviceID := domain.ServiceID(r.PathValue("serviceID"))
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageService, ServiceID: serviceID})
	if !ok {
		return
	}
	var input struct {
		RepositoryURL string `json:"repository_url"`
		SourcePath    string `json:"source_path"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	canonicalURL, valid := canonicalRepositoryURL(input.RepositoryURL)
	sourcePath, validPath := normalizeRepositoryPath(input.SourcePath)
	if !valid || !validPath {
		writeError(w, http.StatusBadRequest, "invalid_repository")
		return
	}
	link, err := h.management.LinkServiceRepository(r.Context(), principal.UserID, h.organizationID, serviceID, canonicalURL, sourcePath)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, formatServiceRepository(link))
}

func (h *Handler) unlinkServiceRepository(w http.ResponseWriter, r *http.Request) {
	serviceID := domain.ServiceID(r.PathValue("serviceID"))
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageService, ServiceID: serviceID})
	if !ok {
		return
	}
	linkID := domain.ServiceRepositoryID(r.PathValue("linkID"))
	if linkID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err := h.management.UnlinkServiceRepository(r.Context(), principal.UserID, h.organizationID, serviceID, linkID); err != nil {
		writeManagementError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) verifyServiceRepository(w http.ResponseWriter, r *http.Request) {
	serviceID := domain.ServiceID(r.PathValue("serviceID"))
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageService, ServiceID: serviceID})
	if !ok {
		return
	}
	linkID := domain.ServiceRepositoryID(r.PathValue("linkID"))
	if linkID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if h.sourceControl == nil && h.sourceRouter == nil {
		writeError(w, http.StatusServiceUnavailable, "source_control_not_configured")
		return
	}
	links, err := h.management.ListServiceRepositories(r.Context(), h.organizationID, serviceID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	var selected *domain.ServiceRepository
	for index := range links {
		if links[index].ID == linkID {
			selected = &links[index]
			break
		}
	}
	if selected == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	verifier, state, err := h.sourceVerifier(r.Context(), *selected)
	if err != nil {
		writeSourceControlError(w, err)
		return
	}
	verification, err := verifier.VerifyRepository(r.Context(), selected.Repository.CanonicalURL, selected.SourcePath)
	if err != nil {
		writeSourceControlError(w, err)
		return
	}
	verification.VerificationState = &state
	updated, err := h.management.RecordServiceRepositoryVerification(r.Context(), principal.UserID, h.organizationID, serviceID, linkID, verification)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, formatServiceRepository(updated))
}

func formatServiceRepository(link domain.ServiceRepository) serviceRepositoryResponse {
	response := serviceRepositoryResponse{ProviderConnectionID: link.ProviderConnectionID, RoutingRevision: link.RoutingRevision, ID: link.ID, RepositoryID: link.Repository.ID, RepositoryURL: link.Repository.CanonicalURL,
		Provider: link.Repository.Provider, ProviderID: link.Repository.ExternalID, DefaultBranch: link.Repository.DefaultBranch,
		ServiceID: link.ServiceID, SourcePath: link.SourcePath, LinkedBy: link.LinkedBy, LinkedAt: link.LinkedAt.UTC().Format(time.RFC3339Nano)}
	if link.VerifiedAt != nil {
		verifiedAt := link.VerifiedAt.UTC().Format(time.RFC3339Nano)
		response.VerifiedAt = &verifiedAt
	}
	return response
}

func canonicalRepositoryURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	parsed, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || strings.ContainsAny(raw, "?#") {
		return "", false
	}
	if port := parsed.Port(); port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port || (strings.EqualFold(parsed.Hostname(), "github.com") && port != "443") {
			return "", false
		}
	}
	host := strings.ToLower(parsed.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if parsed.Port() != "" {
		host += ":" + parsed.Port()
	}
	repositoryPath := strings.TrimSuffix(strings.TrimSuffix(parsed.EscapedPath(), "/"), ".git")
	if strings.EqualFold(host, "github.com") {
		repositoryPath = strings.ToLower(repositoryPath)
	}
	segments := strings.Split(strings.Trim(repositoryPath, "/"), "/")
	if len(segments) < 2 || segments[0] == "" || segments[len(segments)-1] == "" {
		return "", false
	}
	return "https://" + host + "/" + strings.Trim(repositoryPath, "/"), true
}

func normalizeRepositoryPath(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return ".", true
	}
	if len(value) > 512 || strings.Contains(value, "\\") || strings.HasPrefix(value, "/") {
		return "", false
	}
	clean := path.Clean(value)
	if clean == "." {
		return ".", true
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

func (h *Handler) listServiceReleases(w http.ResponseWriter, r *http.Request) {
	query, paged, err := parseReleasePage(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_query")
		return
	}
	if paged {
		h.listReleaseHistoryPage(w, r, query)
		return
	}
	serviceID := domain.ServiceID(r.PathValue("serviceID"))
	_, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{
		Capability: domain.CapabilityViewService,
		ServiceID:  serviceID,
	})
	if !ok {
		return
	}
	releases, err := h.management.ListServiceReleases(r.Context(), h.organizationID, serviceID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := make([]releaseResponse, 0, len(releases))
	for _, release := range releases {
		response = append(response, formatRelease(release))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) createRelease(w http.ResponseWriter, r *http.Request) {
	serviceID := domain.ServiceID(r.PathValue("serviceID"))
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{
		Capability: domain.CapabilityManageService,
		ServiceID:  serviceID,
	})
	if !ok {
		return
	}
	h.registerRelease(w, r, serviceID, principal.UserID, nil)
}

func (h *Handler) registerRelease(w http.ResponseWriter, r *http.Request, serviceID domain.ServiceID, actor domain.UserID, machine *domain.MachinePrincipal) {
	var input createReleaseInput
	size, ok := decodeJSONBodyMeasured(w, r, &input, releaseBodyLimit)
	if !ok {
		return
	}
	if input.Artifacts == nil && size > releaseLegacyBodyLimit {
		writeError(w, http.StatusBadRequest, "invalid_request_body")
		return
	}
	input.SourceCommit = strings.ToLower(strings.TrimSpace(input.SourceCommit))
	// Exactly one artifact form per request. Supplying both is ambiguous even if
	// the two agree, so it is refused instead of reconciled.
	legacy, typed := input.ImageDigest != nil, input.Artifacts != nil
	if legacy && typed {
		writeError(w, http.StatusBadRequest, "ambiguous_release_artifacts")
		return
	}
	if !legacy && !typed {
		writeError(w, http.StatusBadRequest, "invalid_release")
		return
	}
	var imageDigest string
	var specs []domain.ArtifactSpec
	var typedRepository TypedReleaseRepository
	if legacy {
		imageDigest = strings.TrimSpace(*input.ImageDigest)
		if domain.ValidateImageDigest(imageDigest) != nil {
			writeError(w, http.StatusBadRequest, "invalid_release")
			return
		}
	} else {
		var code string
		if specs, code = artifactSpecs(*input.Artifacts); code != "" {
			writeError(w, http.StatusBadRequest, code)
			return
		}
		if typedRepository, ok = h.management.(TypedReleaseRepository); machine == nil && !ok {
			writeError(w, http.StatusServiceUnavailable, "typed_releases_unavailable")
			return
		}
	}
	if machine != nil && len(input.Sources) > domain.MaxMachineReleaseSources {
		writeError(w, http.StatusBadRequest, "invalid_release_sources")
		return
	}
	registrations := make([]domain.ReleaseSourceRegistration, 0, len(input.Sources))
	if len(input.Sources) == 0 {
		var invalid error
		if legacy {
			invalid = domain.ValidateReleaseArtifact(input.SourceCommit, imageDigest)
		} else if domain.ValidateReleaseSource(input.SourceCommit) != nil {
			invalid = domain.ErrInvalidReleaseArtifact
		}
		if invalid != nil {
			writeError(w, http.StatusBadRequest, "invalid_release")
			return
		}
	} else {
		if input.SourceCommit != "" {
			writeError(w, http.StatusBadRequest, "invalid_release")
			return
		}
		seen := make(map[domain.ServiceRepositoryID]struct{}, len(input.Sources))
		for _, source := range input.Sources {
			source.Commit = strings.ToLower(strings.TrimSpace(source.Commit))
			if source.ServiceRepositoryID == "" || domain.ValidateReleaseSource(source.Commit) != nil {
				writeError(w, http.StatusBadRequest, "invalid_release_sources")
				return
			}
			if _, exists := seen[source.ServiceRepositoryID]; exists {
				writeError(w, http.StatusBadRequest, "invalid_release_sources")
				return
			}
			seen[source.ServiceRepositoryID] = struct{}{}
			registrations = append(registrations, domain.ReleaseSourceRegistration{ServiceRepositoryID: source.ServiceRepositoryID, Commit: source.Commit})
		}
	}
	if len(registrations) > 0 {
		if h.sourceControl == nil && h.sourceRouter == nil {
			writeError(w, http.StatusServiceUnavailable, "source_control_not_configured")
			return
		}
		links, err := h.management.ListServiceRepositories(r.Context(), h.organizationID, serviceID)
		if err != nil {
			writeManagementError(w, err)
			return
		}
		if machine != nil && len(links) != len(registrations) {
			writeError(w, http.StatusBadRequest, "invalid_release_sources")
			return
		}
		linksByID := make(map[domain.ServiceRepositoryID]domain.ServiceRepository, len(links))
		for _, link := range links {
			linksByID[link.ID] = link
		}
		for index, registration := range registrations {
			link, exists := linksByID[registration.ServiceRepositoryID]
			if !exists {
				writeError(w, http.StatusBadRequest, "invalid_release_sources")
				return
			}
			verifier, state, err := h.sourceVerifier(r.Context(), link)
			if err != nil {
				writeSourceControlError(w, err)
				return
			}
			if err := verifier.VerifyCommit(r.Context(), link.Repository.CanonicalURL, registration.Commit); err != nil {
				writeSourceControlError(w, err)
				return
			}
			registrations[index].VerificationState = &state
		}
	}
	var release domain.Release
	var err error
	if machine != nil {
		release, err = h.repository.(MachineReleaseRepository).CreateMachineRelease(r.Context(), *machine, serviceID, input.SourceCommit, registrations, imageDigest, specs)
	} else if legacy {
		release, err = h.management.CreateRelease(r.Context(), actor, h.organizationID,
			serviceID, input.SourceCommit, registrations, imageDigest)
	} else {
		release, err = typedRepository.CreateReleaseWithArtifacts(r.Context(), actor, h.organizationID,
			serviceID, input.SourceCommit, registrations, specs)
	}
	if err != nil {
		writeManagementError(w, err)
		return
	}
	if typed && !releaseMatchesSpecs(release, serviceID, specs) {
		writeError(w, 500, "internal_error")
		return
	}
	if machine != nil && (release.ID == "" || release.ServiceID != serviceID || release.CreatedBy != "" || release.CreatedByMachineID == nil || *release.CreatedByMachineID != machine.MachineIdentityID || release.CreatedByCredentialID == nil || *release.CreatedByCredentialID != machine.CredentialID) {
		writeError(w, 500, "internal_error")
		return
	}
	writeJSON(w, http.StatusCreated, formatRelease(release))
}

func (h *Handler) listEnvironments(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	environments, err := h.management.ListEnvironments(r.Context(), principal.UserID, h.organizationID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := make([]environmentResponse, 0, len(environments))
	for _, environment := range environments {
		response = append(response, environmentResponse{ID: environment.ID, Slug: environment.Slug, Name: environment.Name, ApprovalPolicy: environment.ApprovalPolicy})
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) createEnvironment(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	var input struct {
		Slug           string `json:"slug"`
		Name           string `json:"name"`
		ApprovalPolicy string `json:"approval_policy"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	input.Slug, input.Name = strings.TrimSpace(input.Slug), strings.TrimSpace(input.Name)
	policy := domain.DeploymentApprovalPolicy(input.ApprovalPolicy)
	if !validResourceSlug(input.Slug) || input.Name == "" || !validEnvironmentApprovalPolicy(policy) {
		writeError(w, http.StatusBadRequest, "invalid_environment")
		return
	}
	environment, err := h.management.CreateEnvironment(r.Context(), principal.UserID, h.organizationID,
		input.Slug, input.Name, policy)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, environmentResponse{ID: environment.ID, Slug: environment.Slug,
		Name: environment.Name, ApprovalPolicy: environment.ApprovalPolicy})
}

func (h *Handler) createProject(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	var input struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	if input.Slug == "" || strings.TrimSpace(input.Name) == "" {
		writeError(w, http.StatusBadRequest, "invalid_project")
		return
	}
	project, err := h.management.CreateProject(r.Context(), principal.UserID, h.organizationID, input.Slug, input.Name)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, projectResponse{ID: project.ID, Slug: project.Slug, Name: project.Name})
}

func (h *Handler) listEnvironmentGrants(w http.ResponseWriter, r *http.Request) {
	environmentID := domain.EnvironmentID(r.PathValue("environmentID"))
	if environmentID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityConfigureEnv, EnvironmentID: environmentID})
	if !ok {
		return
	}
	grants, err := h.management.ListEnvironmentGrants(r.Context(), principal.UserID, h.organizationID, environmentID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := make([]environmentGrantResponse, 0, len(grants))
	for _, grant := range grants {
		response = append(response, formatEnvironmentGrant(grant))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) createEnvironmentGrant(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityConfigureEnv, EnvironmentID: domain.EnvironmentID(r.PathValue("environmentID"))})
	if !ok {
		return
	}
	var input struct {
		UserID     domain.UserID     `json:"user_id"`
		TeamID     domain.TeamID     `json:"team_id"`
		Capability domain.Capability `json:"capability"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	grantPrincipal := domain.GrantPrincipal{}
	if input.UserID != "" && input.TeamID == "" {
		grantPrincipal = domain.GrantPrincipal{Kind: domain.GrantPrincipalUser, UserID: input.UserID}
	} else if input.TeamID != "" && input.UserID == "" {
		grantPrincipal = domain.GrantPrincipal{Kind: domain.GrantPrincipalTeam, TeamID: input.TeamID}
	}
	if grantPrincipal.Validate() != nil || !validEnvironmentCapability(input.Capability) {
		writeError(w, http.StatusBadRequest, "invalid_grant_principal")
		return
	}
	grant, err := h.management.CreateEnvironmentGrant(r.Context(), principal.UserID, h.organizationID,
		domain.EnvironmentID(r.PathValue("environmentID")), grantPrincipal, input.Capability)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, formatEnvironmentGrant(grant))
}

func (h *Handler) revokeEnvironmentGrant(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityConfigureEnv, EnvironmentID: domain.EnvironmentID(r.PathValue("environmentID"))})
	if !ok {
		return
	}
	if err := h.management.RevokeEnvironmentGrant(r.Context(), principal.UserID, h.organizationID,
		domain.EnvironmentID(r.PathValue("environmentID")), domain.EnvironmentGrantID(r.PathValue("grantID"))); err != nil {
		writeManagementError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listInvitations(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	invitations, err := h.management.ListInvitations(r.Context(), principal.UserID, h.organizationID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := make([]invitationResponse, 0, len(invitations))
	for _, invitation := range invitations {
		response = append(response, formatInvitation(invitation))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) createInvitation(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	var input struct {
		Email            string          `json:"email"`
		OrganizationRole string          `json:"organization_role"`
		TeamID           domain.TeamID   `json:"team_id"`
		TeamRole         domain.TeamRole `json:"team_role"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	email := strings.TrimSpace(input.Email)
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 320 {
		writeError(w, http.StatusBadRequest, "invalid_invitation")
		return
	}
	role := domain.OrganizationRole(input.OrganizationRole)
	if role == "" {
		role = domain.OrganizationMember
	}
	if role != domain.OrganizationAdmin && role != domain.OrganizationMember {
		writeError(w, http.StatusBadRequest, "invalid_invitation")
		return
	}
	var teamID *domain.TeamID
	var teamRole *domain.TeamRole
	if input.TeamID != "" && input.TeamRole != "" {
		if input.TeamRole != domain.TeamOwner && input.TeamRole != domain.TeamDeveloper && input.TeamRole != domain.TeamViewer {
			writeError(w, http.StatusBadRequest, "invalid_invitation")
			return
		}
		teamID, teamRole = &input.TeamID, &input.TeamRole
	} else if input.TeamID != "" || input.TeamRole != "" {
		writeError(w, http.StatusBadRequest, "invalid_invitation")
		return
	}
	invitation, token, err := h.management.CreateInvitation(r.Context(), principal.UserID, h.organizationID, email, role, teamID, teamRole)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := formatInvitation(invitation)
	writeJSON(w, http.StatusCreated, map[string]any{"invitation": response, "acceptance_token": token})
}

func (h *Handler) revokeInvitation(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	invitationID := domain.InvitationID(r.PathValue("invitationID"))
	if invitationID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err := h.management.RevokeInvitation(r.Context(), principal.UserID, h.organizationID, invitationID); err != nil {
		writeManagementError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	identity, ok := externalIdentityFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return
	}
	var input struct {
		Token string `json:"token"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	if input.Token == "" {
		writeError(w, http.StatusBadRequest, "invalid_invitation")
		return
	}
	user, err := h.management.AcceptInvitation(r.Context(), h.organizationID, identity, input.Token)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user_id": user.ID, "status": user.Status, "organization_id": h.organizationID})
}

func formatEnvironmentGrant(grant domain.EnvironmentGrant) environmentGrantResponse {
	response := environmentGrantResponse{ID: grant.ID, EnvironmentID: grant.EnvironmentID,
		Principal:  grantPrincipalResponse{Kind: grant.Principal.Kind, UserID: grant.Principal.UserID, TeamID: grant.Principal.TeamID},
		Capability: grant.Capability, GrantedBy: grant.GrantedBy, GrantedAt: grant.GrantedAt.UTC().Format(time.RFC3339Nano)}
	if grant.RevokedAt != nil {
		revokedAt := grant.RevokedAt.UTC().Format(time.RFC3339Nano)
		response.RevokedAt = &revokedAt
	}
	return response
}

func formatRelease(release domain.Release) releaseResponse {
	sources := make([]releaseSourceResponse, 0, len(release.Sources))
	for _, source := range release.Sources {
		sources = append(sources, releaseSourceResponse{ID: source.ID, ServiceRepositoryID: source.ServiceRepositoryID,
			RepositoryID: source.RepositoryID, RepositoryURL: source.RepositoryURL, SourcePath: source.SourcePath, Commit: source.Commit})
	}
	return releaseResponse{ID: release.ID, ServiceID: release.ServiceID, SourceCommit: release.SourceCommit, Sources: sources,
		ImageDigest: release.ImageDigest, Artifacts: formatReleaseArtifacts(release), CreatedBy: release.CreatedBy, CreatedByMachineID: release.CreatedByMachineID, CreatedByCredentialID: release.CreatedByCredentialID,
		CreatedAt: release.CreatedAt.UTC().Format(time.RFC3339Nano)}
}

func formatInvitation(invitation domain.Invitation) invitationResponse {
	response := invitationResponse{ID: invitation.ID, Email: invitation.Email, OrganizationRole: invitation.OrganizationRole,
		TeamID: invitation.TeamID, TeamRole: invitation.TeamRole, CreatedBy: invitation.CreatedBy,
		CreatedAt: invitation.CreatedAt.UTC().Format(time.RFC3339Nano), ExpiresAt: invitation.ExpiresAt.UTC().Format(time.RFC3339Nano)}
	switch {
	case invitation.AcceptedAt != nil:
		acceptedAt := invitation.AcceptedAt.UTC().Format(time.RFC3339Nano)
		response.AcceptedAt, response.Status = &acceptedAt, "accepted"
	case invitation.RevokedAt != nil:
		revokedAt := invitation.RevokedAt.UTC().Format(time.RFC3339Nano)
		response.RevokedAt, response.Status = &revokedAt, "revoked"
	case time.Now().After(invitation.ExpiresAt):
		response.Status = "expired"
	default:
		response.Status = "pending"
	}
	return response
}

func (h *Handler) authorizedSnapshot(w http.ResponseWriter, r *http.Request, request domain.AuthorizationRequest) (Principal, domain.AuthorizationContext, bool) {
	principal, ok := principalFromContext(r.Context())
	if !ok || principal.UserID == "" {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return Principal{}, domain.AuthorizationContext{}, false
	}
	snapshot, ok := h.loadAuthorizationContext(w, r)
	if !ok {
		return Principal{}, domain.AuthorizationContext{}, false
	}
	if domain.Authorize(snapshot, request) != nil {
		writeError(w, http.StatusForbidden, "access_denied")
		return Principal{}, domain.AuthorizationContext{}, false
	}
	return principal, snapshot, true
}

// activeOrganizationRole mirrors the fail-closed membership rules of
// domain.Authorize: the user and organization must be active and the snapshot
// must contain exactly one matching, active membership.
func activeOrganizationRole(snapshot domain.AuthorizationContext) (domain.OrganizationRole, bool) {
	if snapshot.User.ID == "" || snapshot.User.Status != domain.UserActive ||
		snapshot.Organization.ID == "" || snapshot.Organization.Status != domain.OrganizationActive {
		return "", false
	}
	var found *domain.OrganizationMembership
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
	if found == nil || found.Status != domain.MembershipActive ||
		(found.Role != domain.OrganizationAdmin && found.Role != domain.OrganizationMember) {
		return "", false
	}
	return found.Role, true
}

func hasActiveTeamMembership(snapshot domain.AuthorizationContext, teamID domain.TeamID) bool {
	for _, membership := range snapshot.TeamMemberships {
		if membership.TeamID == teamID && membership.UserID == snapshot.User.ID && membership.Status == domain.MembershipActive {
			return true
		}
	}
	return false
}

func validEnvironmentCapability(capability domain.Capability) bool {
	return capability == domain.CapabilityRequestDeployment || capability == domain.CapabilityApproveDeployment ||
		capability == domain.CapabilityReadLogs || capability == domain.CapabilityUseSecrets
}

func validResourceSlug(value string) bool {
	if len(value) == 0 || len(value) > 63 || value[len(value)-1] == '-' {
		return false
	}
	for index, character := range value {
		if character >= 'a' && character <= 'z' || character >= '0' && character <= '9' || character == '-' && index > 0 {
			continue
		}
		return false
	}
	return value[0] >= 'a' && value[0] <= 'z' || value[0] >= '0' && value[0] <= '9'
}

func validEnvironmentApprovalPolicy(policy domain.DeploymentApprovalPolicy) bool {
	return policy == domain.ApprovalNotRequired || policy == domain.ApprovalRequired ||
		policy == domain.ApprovalRequiredByDifferentUser
}

func validServiceEnvironmentIDs(environmentIDs []domain.EnvironmentID) bool {
	seen := make(map[domain.EnvironmentID]struct{}, len(environmentIDs))
	for _, environmentID := range environmentIDs {
		if environmentID == "" {
			return false
		}
		if _, exists := seen[environmentID]; exists {
			return false
		}
		seen[environmentID] = struct{}{}
	}
	return true
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, destination any) bool {
	return decodeJSONBodyLimit(w, r, destination, 16*1024)
}

func writeManagementError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, domain.ErrAccessDenied):
		writeError(w, http.StatusForbidden, "access_denied")
	case errors.Is(err, domain.ErrLastAdmin):
		writeError(w, http.StatusConflict, "last_active_administrator")
	case errors.Is(err, domain.ErrLastTeamOwner):
		writeError(w, http.StatusConflict, "last_active_team_owner")
	case errors.Is(err, domain.ErrConflict):
		writeError(w, http.StatusConflict, "conflict")
	case errors.Is(err, domain.ErrInvalidInvitation):
		writeError(w, http.StatusBadRequest, "invalid_invitation")
	case errors.Is(err, domain.ErrInvalidReleaseSources):
		writeError(w, http.StatusBadRequest, "invalid_release_sources")
	case errors.Is(err, domain.ErrInvalidReleaseArtifact):
		writeError(w, http.StatusBadRequest, "invalid_release")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error")
	}
}

func writeSourceControlError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sourcecontrol.ErrNotConfigured):
		writeError(w, http.StatusServiceUnavailable, "source_control_not_configured")
	case errors.Is(err, sourcecontrol.ErrUnsupportedRepository):
		writeError(w, http.StatusUnprocessableEntity, "unsupported_repository_host")
	case errors.Is(err, sourcecontrol.ErrRepositoryUnavailable):
		writeError(w, http.StatusUnprocessableEntity, "repository_unavailable")
	case errors.Is(err, sourcecontrol.ErrSourcePathUnavailable):
		writeError(w, http.StatusUnprocessableEntity, "repository_source_path_unavailable")
	case errors.Is(err, sourcecontrol.ErrCommitUnavailable):
		writeError(w, http.StatusUnprocessableEntity, "repository_commit_unavailable")
	default:
		writeError(w, http.StatusBadGateway, "source_control_provider_unavailable")
	}
}
