package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/machineidentity"
)

// MachineIdentityRepository is an optional management adapter. All writes
// independently enforce organization-admin authorization in persistence.
type MachineIdentityRepository interface {
	CreateMachineIdentity(context.Context, domain.UserID, domain.OrganizationID, string) (domain.MachineIdentity, error)
	ListMachineIdentities(context.Context, domain.UserID, domain.OrganizationID) ([]domain.MachineIdentity, error)
	GetMachineIdentity(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID) (domain.MachineIdentity, error)
	UpdateMachineIdentity(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID, string) (domain.MachineIdentity, error)
	DisableMachineIdentity(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID) (domain.MachineIdentity, error)
	RegisterMachineSource(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID, domain.MachineSource) (domain.MachineIdentity, error)
	CreateMachineGrant(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID, domain.MachineScope) (domain.MachineGrant, error)
	ListMachineGrants(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID) ([]domain.MachineGrant, error)
	RevokeMachineGrant(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID, domain.MachineGrantID) (domain.MachineGrant, error)
	IssueMachineCredential(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID, []domain.MachineGrantID, time.Time) (domain.MachineCredential, string, error)
	ListMachineCredentials(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID) ([]domain.MachineCredential, error)
	GetMachineCredential(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID, domain.MachineCredentialID) (domain.MachineCredential, error)
	RevokeMachineCredential(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID, domain.MachineCredentialID) (domain.MachineCredential, error)
	RotateMachineCredential(context.Context, domain.UserID, domain.OrganizationID, domain.MachineIdentityID, domain.MachineCredentialID, time.Time) (domain.MachineCredential, string, error)
}

type machineSourceResponse struct {
	System   string `json:"system"`
	Instance string `json:"instance"`
}
type machineIdentityResponse struct {
	ID             domain.MachineIdentityID     `json:"id"`
	OrganizationID domain.OrganizationID        `json:"organization_id"`
	Name           string                       `json:"name"`
	Status         domain.MachineIdentityStatus `json:"status"`
	Source         *machineSourceResponse       `json:"source"`
	CreatedBy      domain.UserID                `json:"created_by"`
	UpdatedBy      domain.UserID                `json:"updated_by"`
	CreatedAt      time.Time                    `json:"created_at"`
	UpdatedAt      time.Time                    `json:"updated_at"`
	LastUsedAt     *time.Time                   `json:"last_used_at"`
	LastReportedAt *time.Time                   `json:"last_reported_at"`
}
type machineGrantResponse struct {
	ID                domain.MachineGrantID    `json:"id"`
	OrganizationID    domain.OrganizationID    `json:"organization_id"`
	MachineIdentityID domain.MachineIdentityID `json:"machine_identity_id"`
	Capability        domain.MachineCapability `json:"capability"`
	ServiceID         domain.ServiceID         `json:"service_id"`
	EnvironmentID     *domain.EnvironmentID    `json:"environment_id"`
	GrantedBy         domain.UserID            `json:"granted_by"`
	GrantedAt         time.Time                `json:"granted_at"`
	RevokedBy         *domain.UserID           `json:"revoked_by"`
	RevokedAt         *time.Time               `json:"revoked_at"`
}
type machineCredentialResponse struct {
	ID                domain.MachineCredentialID  `json:"id"`
	OrganizationID    domain.OrganizationID       `json:"organization_id"`
	MachineIdentityID domain.MachineIdentityID    `json:"machine_identity_id"`
	GrantIDs          []domain.MachineGrantID     `json:"grant_ids"`
	CreatedBy         domain.UserID               `json:"created_by"`
	CreatedAt         time.Time                   `json:"created_at"`
	ExpiresAt         time.Time                   `json:"expires_at"`
	LastUsedAt        *time.Time                  `json:"last_used_at"`
	RevokedBy         *domain.UserID              `json:"revoked_by"`
	RevokedAt         *time.Time                  `json:"revoked_at"`
	RotatedFrom       *domain.MachineCredentialID `json:"rotated_from"`
}

// Only issue/rotate handlers may instantiate this explicitly secret-bearing DTO.
type issuedMachineCredentialResponse struct {
	Credential machineCredentialResponse `json:"credential"`
	Secret     string                    `json:"secret"`
}

func formatMachineIdentity(m domain.MachineIdentity) machineIdentityResponse {
	out := machineIdentityResponse{ID: m.ID, OrganizationID: m.OrganizationID, Name: m.Name, Status: m.Status, CreatedBy: m.CreatedBy, UpdatedBy: m.UpdatedBy, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt, LastUsedAt: m.LastUsedAt, LastReportedAt: m.LastReportedAt}
	if m.Source != nil {
		out.Source = &machineSourceResponse{System: m.Source.System, Instance: m.Source.Instance}
	}
	return out
}
func formatMachineGrant(g domain.MachineGrant) machineGrantResponse {
	return machineGrantResponse{ID: g.ID, OrganizationID: g.OrganizationID, MachineIdentityID: g.MachineIdentityID, Capability: g.Capability, ServiceID: g.ServiceID, EnvironmentID: g.EnvironmentID, GrantedBy: g.GrantedBy, GrantedAt: g.GrantedAt, RevokedBy: g.RevokedBy, RevokedAt: g.RevokedAt}
}
func formatMachineCredential(c domain.MachineCredential) machineCredentialResponse {
	return machineCredentialResponse{ID: c.ID, OrganizationID: c.OrganizationID, MachineIdentityID: c.MachineIdentityID, GrantIDs: append([]domain.MachineGrantID{}, c.GrantIDs...), CreatedBy: c.CreatedBy, CreatedAt: c.CreatedAt, ExpiresAt: c.ExpiresAt, LastUsedAt: c.LastUsedAt, RevokedBy: c.RevokedBy, RevokedAt: c.RevokedAt, RotatedFrom: c.RotatedFrom}
}

type machineAdminOperation func(http.ResponseWriter, *http.Request, MachineIdentityRepository, domain.UserID, domain.MachineIdentityID)

func (h *Handler) machineAdmin(operation machineAdminOperation) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
		if !ok {
			return
		}
		repo, ok := h.repository.(MachineIdentityRepository)
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "machine_identities_unavailable")
			return
		}
		for _, field := range []string{"machineID", "grantID", "credentialID"} {
			if value := r.PathValue(field); value != "" && !identifierPattern.MatchString(value) {
				writeError(w, http.StatusBadRequest, "invalid_machine_identifier")
				return
			}
		}
		operation(w, r, repo, p.UserID, domain.MachineIdentityID(r.PathValue("machineID")))
	}
}
func (h *Handler) registerMachineIdentityRoutes(mux *http.ServeMux, auth Authenticator) {
	for pattern, operation := range map[string]machineAdminOperation{
		"GET /v1/machine-identities":                                                h.listMachines,
		"POST /v1/machine-identities":                                               h.createMachine,
		"GET /v1/machine-identities/{machineID}":                                    h.getMachine,
		"PUT /v1/machine-identities/{machineID}":                                    h.updateMachine,
		"POST /v1/machine-identities/{machineID}/disable":                           h.disableMachine,
		"PUT /v1/machine-identities/{machineID}/source":                             h.registerMachineSource,
		"GET /v1/machine-identities/{machineID}/grants":                             h.listMachineGrants,
		"POST /v1/machine-identities/{machineID}/grants":                            h.createMachineGrant,
		"POST /v1/machine-identities/{machineID}/grants/{grantID}/revoke":           h.revokeMachineGrant,
		"GET /v1/machine-identities/{machineID}/credentials":                        h.listMachineCredentials,
		"POST /v1/machine-identities/{machineID}/credentials":                       h.issueMachineCredential,
		"GET /v1/machine-identities/{machineID}/credentials/{credentialID}":         h.getMachineCredential,
		"POST /v1/machine-identities/{machineID}/credentials/{credentialID}/revoke": h.revokeMachineCredential,
		"POST /v1/machine-identities/{machineID}/credentials/{credentialID}/rotate": h.rotateMachineCredential,
	} {
		mux.Handle(pattern, RequireAuthentication(auth, h.machineAdmin(operation)))
	}
	mux.Handle("GET /v1/machine-identities/{machineID}/reporting-diagnostics", RequireAuthentication(auth, http.HandlerFunc(h.reportingDiagnostics)))
	verifier, _ := h.repository.(MachineCredentialAuthenticator)
	mux.Handle("GET /v1/machine/self", RequireMachineAuthentication(h.organizationID, verifier, http.HandlerFunc(machineSelf)))
}

func writeMachineError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidMachineIdentity):
		writeError(w, http.StatusBadRequest, "invalid_machine_identity")
	case errors.Is(err, domain.ErrInvalidMachineGrant):
		writeError(w, http.StatusBadRequest, "invalid_machine_grant")
	case errors.Is(err, domain.ErrInvalidMachineCredential):
		writeError(w, http.StatusBadRequest, "invalid_machine_credential")
	default:
		writeManagementError(w, err)
	}
}
func validMachineResponse(m domain.MachineIdentity, org domain.OrganizationID, id domain.MachineIdentityID) bool {
	return m.OrganizationID == org && m.ID != "" && (id == "" || m.ID == id) && domain.ValidateMachineIdentityName(m.Name) == nil && (m.Status == domain.MachineIdentityActive || m.Status == domain.MachineIdentityDisabled) && (m.Source == nil || m.Source.Validate() == nil)
}
func validGrantResponse(g domain.MachineGrant, org domain.OrganizationID, id domain.MachineIdentityID, grantID domain.MachineGrantID) bool {
	return g.OrganizationID == org && g.MachineIdentityID == id && g.ID != "" && (grantID == "" || g.ID == grantID) && g.MachineScope.Validate() == nil
}
func validCredentialResponse(c domain.MachineCredential, org domain.OrganizationID, id domain.MachineIdentityID, credentialID domain.MachineCredentialID) bool {
	return c.OrganizationID == org && c.MachineIdentityID == id && c.ID != "" && (credentialID == "" || c.ID == credentialID)
}

// Bodyless operations accept an empty body (or whitespace) only, bounded.
func emptyMachineBody(w http.ResponseWriter, r *http.Request) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16*1024))
	if err != nil || strings.TrimSpace(string(body)) != "" {
		writeError(w, http.StatusBadRequest, "invalid_request_body")
		return false
	}
	return true
}

func (h *Handler) writeMachine(w http.ResponseWriter, m domain.MachineIdentity, id domain.MachineIdentityID, err error, status int) {
	if err != nil {
		writeMachineError(w, err)
		return
	}
	if !validMachineResponse(m, h.organizationID, id) {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, status, formatMachineIdentity(m))
}
func (h *Handler) listMachines(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, _ domain.MachineIdentityID) {
	list, err := repo.ListMachineIdentities(r.Context(), actor, h.organizationID)
	if err != nil {
		writeMachineError(w, err)
		return
	}
	out := make([]machineIdentityResponse, 0, len(list))
	for _, m := range list {
		if !validMachineResponse(m, h.organizationID, "") {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		out = append(out, formatMachineIdentity(m))
	}
	writeJSON(w, http.StatusOK, out)
}
func (h *Handler) createMachine(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, _ domain.MachineIdentityID) {
	var input struct {
		Name string `json:"name"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	if err := domain.ValidateMachineIdentityName(input.Name); err != nil {
		writeMachineError(w, err)
		return
	}
	m, err := repo.CreateMachineIdentity(r.Context(), actor, h.organizationID, input.Name)
	h.writeMachine(w, m, "", err, http.StatusCreated)
}
func (h *Handler) getMachine(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	m, err := repo.GetMachineIdentity(r.Context(), actor, h.organizationID, id)
	h.writeMachine(w, m, id, err, http.StatusOK)
}
func (h *Handler) updateMachine(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	var input struct {
		Name string `json:"name"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	if err := domain.ValidateMachineIdentityName(input.Name); err != nil {
		writeMachineError(w, err)
		return
	}
	m, err := repo.UpdateMachineIdentity(r.Context(), actor, h.organizationID, id, input.Name)
	h.writeMachine(w, m, id, err, http.StatusOK)
}
func (h *Handler) disableMachine(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	if !emptyMachineBody(w, r) {
		return
	}
	m, err := repo.DisableMachineIdentity(r.Context(), actor, h.organizationID, id)
	h.writeMachine(w, m, id, err, http.StatusOK)
}
func (h *Handler) registerMachineSource(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	var input machineSourceResponse
	if !decodeJSONBody(w, r, &input) {
		return
	}
	source := domain.MachineSource{System: input.System, Instance: input.Instance}
	if err := source.Validate(); err != nil {
		writeMachineError(w, err)
		return
	}
	m, err := repo.RegisterMachineSource(r.Context(), actor, h.organizationID, id, source)
	h.writeMachine(w, m, id, err, http.StatusOK)
}
func (h *Handler) listMachineGrants(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	list, err := repo.ListMachineGrants(r.Context(), actor, h.organizationID, id)
	if err != nil {
		writeMachineError(w, err)
		return
	}
	out := make([]machineGrantResponse, 0, len(list))
	for _, g := range list {
		if !validGrantResponse(g, h.organizationID, id, "") {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		out = append(out, formatMachineGrant(g))
	}
	writeJSON(w, http.StatusOK, out)
}
func (h *Handler) createMachineGrant(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	var input struct {
		Capability    domain.MachineCapability `json:"capability"`
		ServiceID     domain.ServiceID         `json:"service_id"`
		EnvironmentID *domain.EnvironmentID    `json:"environment_id"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	scope := domain.MachineScope{Capability: input.Capability, ServiceID: input.ServiceID, EnvironmentID: input.EnvironmentID}
	if scope.Validate() != nil || !identifierPattern.MatchString(string(scope.ServiceID)) || (scope.EnvironmentID != nil && !identifierPattern.MatchString(string(*scope.EnvironmentID))) {
		writeMachineError(w, domain.ErrInvalidMachineGrant)
		return
	}
	g, err := repo.CreateMachineGrant(r.Context(), actor, h.organizationID, id, scope)
	if err != nil {
		writeMachineError(w, err)
		return
	}
	if !validGrantResponse(g, h.organizationID, id, "") {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusCreated, formatMachineGrant(g))
}
func (h *Handler) revokeMachineGrant(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	if !emptyMachineBody(w, r) {
		return
	}
	grantID := domain.MachineGrantID(r.PathValue("grantID"))
	g, err := repo.RevokeMachineGrant(r.Context(), actor, h.organizationID, id, grantID)
	if err != nil {
		writeMachineError(w, err)
		return
	}
	if !validGrantResponse(g, h.organizationID, id, grantID) {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, formatMachineGrant(g))
}
func (h *Handler) listMachineCredentials(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	list, err := repo.ListMachineCredentials(r.Context(), actor, h.organizationID, id)
	if err != nil {
		writeMachineError(w, err)
		return
	}
	out := make([]machineCredentialResponse, 0, len(list))
	for _, c := range list {
		if !validCredentialResponse(c, h.organizationID, id, "") {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		out = append(out, formatMachineCredential(c))
	}
	writeJSON(w, http.StatusOK, out)
}
func (h *Handler) getMachineCredential(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	cid := domain.MachineCredentialID(r.PathValue("credentialID"))
	c, err := repo.GetMachineCredential(r.Context(), actor, h.organizationID, id, cid)
	if err != nil {
		writeMachineError(w, err)
		return
	}
	if !validCredentialResponse(c, h.organizationID, id, cid) {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, formatMachineCredential(c))
}
func (h *Handler) revokeMachineCredential(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	if !emptyMachineBody(w, r) {
		return
	}
	cid := domain.MachineCredentialID(r.PathValue("credentialID"))
	c, err := repo.RevokeMachineCredential(r.Context(), actor, h.organizationID, id, cid)
	if err != nil {
		writeMachineError(w, err)
		return
	}
	if !validCredentialResponse(c, h.organizationID, id, cid) {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, formatMachineCredential(c))
}
func (h *Handler) writeIssuedCredential(w http.ResponseWriter, c domain.MachineCredential, id domain.MachineIdentityID, secret string, err error) {
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		writeMachineError(w, err)
		return
	}
	parsedID, _, parseErr := machineidentity.ParseVerifier(secret)
	if !validCredentialResponse(c, h.organizationID, id, "") || parseErr != nil || parsedID != c.ID {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, http.StatusCreated, issuedMachineCredentialResponse{Credential: formatMachineCredential(c), Secret: secret})
}
func (h *Handler) issueMachineCredential(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	var input struct {
		GrantIDs  []domain.MachineGrantID `json:"grant_ids"`
		ExpiresAt time.Time               `json:"expires_at"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	if err := domain.ValidateMachineCredentialSettings(input.GrantIDs, time.Now(), input.ExpiresAt); err != nil {
		writeMachineError(w, err)
		return
	}
	for _, grantID := range input.GrantIDs {
		if !identifierPattern.MatchString(string(grantID)) {
			writeMachineError(w, domain.ErrInvalidMachineCredential)
			return
		}
	}
	c, secret, err := repo.IssueMachineCredential(r.Context(), actor, h.organizationID, id, input.GrantIDs, input.ExpiresAt)
	h.writeIssuedCredential(w, c, id, secret, err)
}
func (h *Handler) rotateMachineCredential(w http.ResponseWriter, r *http.Request, repo MachineIdentityRepository, actor domain.UserID, id domain.MachineIdentityID) {
	var input struct {
		ExpiresAt time.Time `json:"expires_at"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	now := time.Now()
	if !input.ExpiresAt.After(now) || input.ExpiresAt.After(now.Add(domain.MaxMachineCredentialLifetime)) {
		writeMachineError(w, domain.ErrInvalidMachineCredential)
		return
	}
	cid := domain.MachineCredentialID(r.PathValue("credentialID"))
	c, secret, err := repo.RotateMachineCredential(r.Context(), actor, h.organizationID, id, cid, input.ExpiresAt)
	h.writeIssuedCredential(w, c, id, secret, err)
}
