package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/providers"
)

// Separate from other management operations so existing repository adapters can
// continue serving their current routes while adopting connection management.
type ProviderConnectionRepository interface {
	CreateProviderConnection(context.Context, domain.UserID, domain.OrganizationID, domain.ProviderConnectionSettings) (domain.ProviderConnection, error)
	ListProviderConnections(context.Context, domain.UserID, domain.OrganizationID) ([]domain.ProviderConnection, error)
	GetProviderConnection(context.Context, domain.UserID, domain.OrganizationID, domain.ProviderConnectionID) (domain.ProviderConnection, error)
	UpdateProviderConnection(context.Context, domain.UserID, domain.OrganizationID, domain.ProviderConnectionID, domain.ProviderConnectionSettings) (domain.ProviderConnection, error)
	DisableProviderConnection(context.Context, domain.UserID, domain.OrganizationID, domain.ProviderConnectionID) (domain.ProviderConnection, error)
}

type providerConnectionInput struct {
	Name                 string                                `json:"name"`
	ProviderType         domain.ProviderType                   `json:"provider_type"`
	Enabled              *bool                                 `json:"enabled"`
	Configuration        map[string]string                     `json:"configuration"`
	CredentialReferences map[string]domain.CredentialReference `json:"credential_references"`
}

type providerConnectionResponse struct {
	Revision             int64                                 `json:"revision"`
	ID                   domain.ProviderConnectionID           `json:"id"`
	OrganizationID       domain.OrganizationID                 `json:"organization_id"`
	Name                 string                                `json:"name"`
	ProviderType         domain.ProviderType                   `json:"provider_type"`
	Enabled              bool                                  `json:"enabled"`
	Configuration        map[string]string                     `json:"configuration"`
	CredentialReferences map[string]domain.CredentialReference `json:"credential_references"`
	Capabilities         []domain.ProviderCapability           `json:"capabilities"`
	CreatedBy            domain.UserID                         `json:"created_by"`
	UpdatedBy            domain.UserID                         `json:"updated_by"`
	CreatedAt            time.Time                             `json:"created_at"`
	UpdatedAt            time.Time                             `json:"updated_at"`
}

func connectionResponse(c domain.ProviderConnection) providerConnectionResponse {
	return providerConnectionResponse{Revision: c.Revision, ID: c.ID, OrganizationID: c.OrganizationID, Name: c.Name, ProviderType: c.ProviderType, Enabled: c.Enabled,
		Configuration: c.Configuration, CredentialReferences: c.CredentialReferences, Capabilities: providers.Capabilities(c.ProviderType),
		CreatedBy: c.CreatedBy, UpdatedBy: c.UpdatedBy, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
}

func (h *Handler) registerProviderConnectionRoutes(mux *http.ServeMux, authenticator Authenticator) {
	for _, route := range []string{"POST /v1/provider-connections", "GET /v1/provider-connections", "GET /v1/provider-connections/{connectionID}", "PUT /v1/provider-connections/{connectionID}", "POST /v1/provider-connections/{connectionID}/disable"} {
		mux.Handle(route, RequireAuthentication(authenticator, http.HandlerFunc(h.providerConnections)))
	}
}

func (h *Handler) providerConnections(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	repository, ok := h.repository.(ProviderConnectionRepository)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "provider_connections_unavailable")
		return
	}
	id := domain.ProviderConnectionID(r.PathValue("connectionID"))
	var c domain.ProviderConnection
	var err error
	status := http.StatusOK
	switch {
	case r.Method == http.MethodGet && id == "":
		var connections []domain.ProviderConnection
		connections, err = repository.ListProviderConnections(r.Context(), principal.UserID, h.organizationID)
		if err == nil {
			response := make([]providerConnectionResponse, 0, len(connections))
			for _, item := range connections {
				if item.OrganizationID != h.organizationID || providers.Validate(item.ProviderConnectionSettings) != nil {
					writeError(w, http.StatusInternalServerError, "internal_error")
					return
				}
				response = append(response, connectionResponse(item))
			}
			writeJSON(w, status, response)
			return
		}
	case r.Method == http.MethodGet:
		c, err = repository.GetProviderConnection(r.Context(), principal.UserID, h.organizationID, id)
	case r.Method == http.MethodPost && id != "":
		c, err = repository.DisableProviderConnection(r.Context(), principal.UserID, h.organizationID, id)
	default:
		var input providerConnectionInput
		if !decodeJSONBody(w, r, &input) {
			return
		}
		if input.Enabled == nil {
			writeError(w, http.StatusBadRequest, "invalid_provider_connection")
			return
		}
		settings := domain.ProviderConnectionSettings{Name: input.Name, ProviderType: input.ProviderType, Enabled: *input.Enabled, Configuration: input.Configuration, CredentialReferences: input.CredentialReferences}
		if err = providers.Validate(settings); err != nil {
			break
		}
		if r.Method == http.MethodPost {
			status = http.StatusCreated
			c, err = repository.CreateProviderConnection(r.Context(), principal.UserID, h.organizationID, settings)
		} else {
			c, err = repository.UpdateProviderConnection(r.Context(), principal.UserID, h.organizationID, id, settings)
		}
	}
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidProviderConnection):
			writeError(w, http.StatusBadRequest, "invalid_provider_connection")
		case errors.Is(err, domain.ErrUnsupportedProviderType):
			writeError(w, http.StatusBadRequest, "unsupported_provider_type")
		default:
			writeManagementError(w, err)
		}
		return
	}
	// Defense in depth: do not serialize malformed data from a repository adapter.
	if c.OrganizationID != h.organizationID || providers.Validate(c.ProviderConnectionSettings) != nil {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, status, connectionResponse(c))
}
