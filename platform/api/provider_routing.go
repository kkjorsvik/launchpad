package api

import (
	"context"
	"net/http"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

type SourceVerifierRouter interface {
	SourceVerifier(context.Context, domain.OrganizationID, domain.ServiceRepository) (sourcecontrol.Verifier, domain.SourceVerificationState, error)
}

type RepositoryConnectionManager interface {
	SetServiceRepositoryConnection(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, domain.ServiceRepositoryID, domain.ProviderConnectionID) error
}

// NewHandlerWithProviderRouting supports both explicitly routed connections and
// the runtime router's legacy verifier. A nil worker authenticator omits workers.
func NewHandlerWithProviderRouting(org domain.OrganizationID, repo Repository, auth Authenticator, worker WorkerAuthenticator, router SourceVerifierRouter) (http.Handler, error) {
	if router == nil {
		return nil, ErrInvalidHandlerConfig
	}
	return newHandler(org, repo, auth, worker, nil, router)
}

func (h *Handler) sourceVerifier(ctx context.Context, link domain.ServiceRepository) (sourcecontrol.Verifier, domain.SourceVerificationState, error) {
	if h.sourceRouter != nil {
		return h.sourceRouter.SourceVerifier(ctx, h.organizationID, link)
	}
	state := domain.SourceVerificationState{RoutingRevision: link.RoutingRevision}
	if link.ProviderConnectionID != "" || h.sourceControl == nil {
		return nil, state, sourcecontrol.ErrNotConfigured
	}
	return h.sourceControl, state, nil
}

func (h *Handler) setRepositoryConnection(w http.ResponseWriter, r *http.Request) {
	principal, _, ok := h.authorizedSnapshot(w, r, domain.AuthorizationRequest{Capability: domain.CapabilityManageOrganization})
	if !ok {
		return
	}
	repository, ok := h.repository.(RepositoryConnectionManager)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "provider_connections_unavailable")
		return
	}
	var input struct {
		ConnectionID *domain.ProviderConnectionID `json:"provider_connection_id"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	if input.ConnectionID == nil {
		writeError(w, http.StatusBadRequest, "invalid_provider_connection")
		return
	}
	if err := repository.SetServiceRepositoryConnection(r.Context(), principal.UserID, h.organizationID, domain.ServiceID(r.PathValue("serviceID")), domain.ServiceRepositoryID(r.PathValue("linkID")), *input.ConnectionID); err != nil {
		writeManagementError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
