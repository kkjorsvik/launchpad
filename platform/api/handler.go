// Package api provides authenticated HTTP handlers over trusted platform records.
// It does not start a network listener.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/operational"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

var (
	ErrNotFound             = domain.ErrNotFound
	ErrInvalidHandlerConfig = errors.New("API organization, repository, and authenticator are required")
)

// Repository loads authoritative records for one API request. Implementations
// must enforce the supplied organization scope and return immutable snapshots
// from trusted storage; request parameters must not be used as role claims.
// Returned approvals must have been recorded only after a separate approver
// authorization check.
type Repository interface {
	LoadAuthorizationContext(context.Context, domain.UserID, domain.OrganizationID) (domain.AuthorizationContext, error)
	LoadDeploymentRequest(context.Context, domain.DeploymentRequestID) (domain.DeploymentRequest, []domain.Approval, error)
	LoadRelease(context.Context, domain.ReleaseID) (domain.Release, error)
}

// Principal is the authenticated internal identity attached by trusted
// authentication middleware. Never populate it from a request header or query.
type Principal struct {
	UserID domain.UserID
}

// Authenticator verifies credentials and resolves them to a stable internal
// user identity. Provider-specific signature, issuer, audience, expiry, and
// revocation checks belong in its implementation.
type Authenticator interface {
	Authenticate(context.Context, *http.Request) (Principal, error)
}

// WithPrincipal attaches an already-verified identity to a request context.
// Only authentication middleware should call this function.
func WithPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, principal)
}

type Handler struct {
	organizationID domain.OrganizationID
	repository     Repository
	management     ManagementRepository
	authenticator  Authenticator
	workerJobs     WorkerRepository
	sourceControl  sourcecontrol.Verifier
	sourceRouter   SourceVerifierRouter
}

// NewHandler builds the platform API handler. It registers no listener; the
// local executable binds only to loopback. Data routes require the supplied
// authenticator, and management routes require a repository that supports
// user, team, project, service, environment, and grant operations.
func NewHandler(organizationID domain.OrganizationID, repository Repository, authenticator Authenticator) (http.Handler, error) {
	return newHandler(organizationID, repository, authenticator, nil, nil, nil)
}

func NewHandlerWithSourceControl(organizationID domain.OrganizationID, repository Repository, authenticator Authenticator,
	verifier sourcecontrol.Verifier) (http.Handler, error) {
	return newHandler(organizationID, repository, authenticator, nil, verifier, nil)
}

// NewHandlerWithWorker enables the internal queue API when a separate worker
// authenticator is configured. User-facing routes continue using Authenticator.
func NewHandlerWithWorker(organizationID domain.OrganizationID, repository Repository, authenticator Authenticator,
	workerAuthenticator WorkerAuthenticator) (http.Handler, error) {
	if workerAuthenticator == nil {
		return nil, ErrInvalidHandlerConfig
	}
	return newHandler(organizationID, repository, authenticator, workerAuthenticator, nil, nil)
}

func NewHandlerWithWorkerAndSourceControl(organizationID domain.OrganizationID, repository Repository, authenticator Authenticator,
	workerAuthenticator WorkerAuthenticator, verifier sourcecontrol.Verifier) (http.Handler, error) {
	if workerAuthenticator == nil {
		return nil, ErrInvalidHandlerConfig
	}
	return newHandler(organizationID, repository, authenticator, workerAuthenticator, verifier, nil)
}

func newHandler(organizationID domain.OrganizationID, repository Repository, authenticator Authenticator,
	workerAuthenticator WorkerAuthenticator, verifier sourcecontrol.Verifier, router SourceVerifierRouter) (http.Handler, error) {
	if organizationID == "" || repository == nil || authenticator == nil {
		return nil, ErrInvalidHandlerConfig
	}
	management, ok := repository.(ManagementRepository)
	if !ok {
		return nil, ErrInvalidHandlerConfig
	}
	h := &Handler{organizationID: organizationID, repository: repository, management: management, authenticator: authenticator, sourceControl: verifier}
	h.sourceRouter = router
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", h.health)
	mux.Handle("GET /v1/me", RequireAuthentication(authenticator, http.HandlerFunc(h.currentUser)))
	mux.Handle("GET /v1/environment-metadata", RequireAuthentication(authenticator, http.HandlerFunc(h.listEnvironmentMetadata)))
	mux.Handle("GET /v1/services/{serviceID}", RequireAuthentication(authenticator, http.HandlerFunc(h.getService)))
	mux.Handle("GET /v1/services/{serviceID}/releases/{releaseID}", RequireAuthentication(authenticator, http.HandlerFunc(h.getServiceRelease)))
	mux.Handle("GET /v1/catalog-metadata", RequireAuthentication(authenticator, http.HandlerFunc(h.listCatalogMetadata)))
	mux.Handle("GET /v1/services", RequireAuthentication(authenticator, http.HandlerFunc(h.listServices)))
	mux.Handle("GET /v1/deployment-requests/{requestID}/approval-status", RequireAuthentication(authenticator, http.HandlerFunc(h.requestApprovalStatus)))
	h.registerManagementRoutes(mux, authenticator)
	h.registerProviderConnectionRoutes(mux, authenticator)
	h.registerDestinationBindingRoutes(mux, authenticator)
	h.registerMachineIdentityRoutes(mux, authenticator)
	h.registerMachineReleaseRoutes(mux)
	h.registerObservationRoutes(mux, authenticator)
	mux.Handle("PUT /v1/services/{serviceID}/repositories/{linkID}/provider-connection", RequireAuthentication(authenticator, http.HandlerFunc(h.setRepositoryConnection)))
	if workerAuthenticator != nil {
		workerJobs, ok := repository.(WorkerRepository)
		if !ok {
			return nil, ErrInvalidHandlerConfig
		}
		h.workerJobs = workerJobs
		h.registerWorkerRoutes(mux, workerAuthenticator)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found")
	})
	return secureHeaders(mux), nil
}

type approvalStatusResponse struct {
	RequestID         domain.DeploymentRequestID      `json:"request_id"`
	ApprovalPolicy    domain.DeploymentApprovalPolicy `json:"approval_policy"`
	ApprovalRequired  bool                            `json:"approval_required"`
	ApprovalSatisfied bool                            `json:"approval_satisfied"`
}

type errorResponse struct {
	Error string `json:"error"`
}

func (h *Handler) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) listServices(w http.ResponseWriter, r *http.Request) {
	snapshot, ok := h.loadAuthorizationContext(w, r)
	if !ok {
		return
	}
	visible := make([]serviceResponse, 0)
	for _, service := range snapshot.Services {
		if domain.Authorize(snapshot, domain.AuthorizationRequest{
			Capability: domain.CapabilityViewService,
			ServiceID:  service.ID,
		}) != nil {
			continue
		}
		visible = append(visible, formatService(snapshot, service))
	}
	writeJSON(w, http.StatusOK, visible)
}

func serviceRequestableEnvironmentIDs(snapshot domain.AuthorizationContext, serviceID domain.ServiceID) []domain.EnvironmentID {
	ids := make([]domain.EnvironmentID, 0)
	for _, environmentID := range serviceEnvironmentIDs(snapshot, serviceID) {
		if domain.Authorize(snapshot, domain.AuthorizationRequest{Capability: domain.CapabilityRequestDeployment,
			ServiceID: serviceID, EnvironmentID: environmentID}) == nil {
			ids = append(ids, environmentID)
		}
	}
	return ids
}

func serviceEnvironmentIDs(snapshot domain.AuthorizationContext, serviceID domain.ServiceID) []domain.EnvironmentID {
	ids := make([]domain.EnvironmentID, 0)
	for _, binding := range snapshot.ServiceEnvironments {
		if binding.ServiceID == serviceID {
			ids = append(ids, binding.EnvironmentID)
		}
	}
	return ids
}

func (h *Handler) requestApprovalStatus(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalFromContext(r.Context())
	if !ok || principal.UserID == "" {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return
	}
	requestID := domain.DeploymentRequestID(r.PathValue("requestID"))
	if requestID == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	request, approvals, err := h.repository.LoadDeploymentRequest(r.Context(), requestID)
	if err != nil || request.ID != requestID {
		if errors.Is(err, ErrNotFound) || err == nil {
			writeError(w, http.StatusNotFound, "not_found")
		} else {
			writeError(w, http.StatusInternalServerError, "internal_error")
		}
		return
	}
	snapshot, ok := h.loadAuthorizationContext(w, r)
	if !ok {
		return
	}
	requestAuthorization := domain.Authorize(snapshot, domain.AuthorizationRequest{
		Capability: domain.CapabilityRequestDeployment, ServiceID: request.ServiceID, EnvironmentID: request.EnvironmentID,
	})
	approvalAuthorization := domain.Authorize(snapshot, domain.AuthorizationRequest{
		Capability: domain.CapabilityApproveDeployment, ServiceID: request.ServiceID, EnvironmentID: request.EnvironmentID,
	})
	serviceAuthorization := domain.Authorize(snapshot, domain.AuthorizationRequest{
		Capability: domain.CapabilityViewService, ServiceID: request.ServiceID,
	})
	if requestAuthorization != nil && approvalAuthorization != nil && serviceAuthorization != nil {
		// Do not disclose whether an unauthorized request ID exists.
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	release, err := h.repository.LoadRelease(r.Context(), request.ReleaseID)
	if err != nil || release.ID != request.ReleaseID || release.ServiceID != request.ServiceID {
		if errors.Is(err, ErrNotFound) || err == nil {
			writeError(w, http.StatusNotFound, "not_found")
		} else {
			writeError(w, http.StatusInternalServerError, "internal_error")
		}
		return
	}
	environment, ok := findEnvironment(snapshot, request.EnvironmentID)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	approvalSatisfied := domain.HasRequiredApproval(environment, request, approvals)
	writeJSON(w, http.StatusOK, approvalStatusResponse{
		RequestID:         request.ID,
		ApprovalPolicy:    environment.ApprovalPolicy,
		ApprovalRequired:  environment.ApprovalPolicy != domain.ApprovalNotRequired,
		ApprovalSatisfied: approvalSatisfied,
	})
}

func (h *Handler) loadAuthorizationContext(w http.ResponseWriter, r *http.Request) (domain.AuthorizationContext, bool) {
	principal, ok := principalFromContext(r.Context())
	if !ok || principal.UserID == "" {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return domain.AuthorizationContext{}, false
	}
	snapshot, err := h.repository.LoadAuthorizationContext(r.Context(), principal.UserID, h.organizationID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "authentication_required")
		} else {
			operational.Event(r.Context(), "authorization_snapshot_error")
			writeError(w, http.StatusInternalServerError, "internal_error")
		}
		return domain.AuthorizationContext{}, false
	}
	if snapshot.User.ID != principal.UserID || snapshot.Organization.ID != h.organizationID {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return domain.AuthorizationContext{}, false
	}
	return snapshot, true
}

func principalFromContext(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalContextKey{}).(Principal)
	return principal, ok
}

func findEnvironment(snapshot domain.AuthorizationContext, id domain.EnvironmentID) (domain.Environment, bool) {
	var found *domain.Environment
	for index := range snapshot.Environments {
		environment := &snapshot.Environments[index]
		if environment.ID != id || environment.OrganizationID != snapshot.Organization.ID {
			continue
		}
		if found != nil {
			return domain.Environment{}, false
		}
		found = environment
	}
	if found == nil {
		return domain.Environment{}, false
	}
	return *found, true
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Error: message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
