package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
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
	ListEnvironmentGrants(context.Context, domain.UserID, domain.OrganizationID, domain.EnvironmentID) ([]domain.EnvironmentGrant, error)
	CreateEnvironmentGrant(context.Context, domain.UserID, domain.OrganizationID, domain.EnvironmentID, domain.GrantPrincipal, domain.Capability) (domain.EnvironmentGrant, error)
	RevokeEnvironmentGrant(context.Context, domain.UserID, domain.OrganizationID, domain.EnvironmentID, domain.EnvironmentGrantID) error
}

type identityIssuer interface {
	IdentityIssuer() string
}

type managedUserResponse struct {
	ID               domain.UserID           `json:"id"`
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

type teamMemberResponse struct {
	UserID           domain.UserID           `json:"user_id"`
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

func (h *Handler) registerManagementRoutes(mux *http.ServeMux, authenticator Authenticator) {
	mux.Handle("GET /v1/users", RequireAuthentication(authenticator, http.HandlerFunc(h.listUsers)))
	mux.Handle("POST /v1/users", RequireAuthentication(authenticator, http.HandlerFunc(h.provisionUser)))
	mux.Handle("PUT /v1/users/{userID}/membership", RequireAuthentication(authenticator, http.HandlerFunc(h.updateOrganizationMembership)))
	mux.Handle("PUT /v1/users/{userID}/status", RequireAuthentication(authenticator, http.HandlerFunc(h.updateUserStatus)))
	mux.Handle("GET /v1/teams", RequireAuthentication(authenticator, http.HandlerFunc(h.listTeams)))
	mux.Handle("POST /v1/teams", RequireAuthentication(authenticator, http.HandlerFunc(h.createTeam)))
	mux.Handle("GET /v1/teams/{teamID}/members", RequireAuthentication(authenticator, http.HandlerFunc(h.listTeamUsers)))
	mux.Handle("PUT /v1/teams/{teamID}/members/{userID}", RequireAuthentication(authenticator, http.HandlerFunc(h.updateTeamMembership)))
	mux.Handle("GET /v1/environments/{environmentID}/grants", RequireAuthentication(authenticator, http.HandlerFunc(h.listEnvironmentGrants)))
	mux.Handle("POST /v1/environments/{environmentID}/grants", RequireAuthentication(authenticator, http.HandlerFunc(h.createEnvironmentGrant)))
	mux.Handle("DELETE /v1/environments/{environmentID}/grants/{grantID}", RequireAuthentication(authenticator, http.HandlerFunc(h.revokeEnvironmentGrant)))
}

func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	users, err := h.management.ListUsers(r.Context(), principal.UserID, h.organizationID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := make([]managedUserResponse, 0, len(users))
	for _, item := range users {
		response = append(response, managedUserResponse{ID: item.User.ID, Status: item.User.Status,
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
	writeJSON(w, http.StatusCreated, managedUserResponse{ID: user.ID, Status: user.Status, OrganizationRole: role,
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
	teams, err := h.management.ListTeams(r.Context(), principal.UserID, h.organizationID)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	visible := make([]teamResponse, 0, len(teams))
	for _, team := range teams {
		if snapshot.OrganizationMemberships[0].Role != domain.OrganizationAdmin && !hasActiveTeamMembership(snapshot, team.ID) {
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
		response = append(response, teamMemberResponse{UserID: item.User.ID, Status: item.User.Status,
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

func hasActiveTeamMembership(snapshot domain.AuthorizationContext, teamID domain.TeamID) bool {
	for _, membership := range snapshot.TeamMemberships {
		if membership.TeamID == teamID && membership.Status == domain.MembershipActive {
			return true
		}
	}
	return false
}

func validEnvironmentCapability(capability domain.Capability) bool {
	return capability == domain.CapabilityRequestDeployment || capability == domain.CapabilityApproveDeployment ||
		capability == domain.CapabilityReadLogs || capability == domain.CapabilityUseSecrets
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, destination any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_body")
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_request_body")
		return false
	}
	return true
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
	default:
		writeError(w, http.StatusInternalServerError, "internal_error")
	}
}
