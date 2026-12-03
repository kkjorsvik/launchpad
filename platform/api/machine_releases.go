package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type MachineReleaseRepository interface {
	CheckMachinePrincipalAuthorization(context.Context, domain.MachinePrincipal, domain.MachineScope) error
	CreateMachineRelease(context.Context, domain.MachinePrincipal, domain.ServiceID, string, []domain.ReleaseSourceRegistration, string, []domain.ArtifactSpec) (domain.Release, error)
}

func (h *Handler) registerMachineReleaseRoutes(mux *http.ServeMux) {
	verifier, _ := h.repository.(MachineCredentialAuthenticator)
	repo, _ := h.repository.(MachineReleaseRepository)
	limiter := newObservationRateLimiter(60, 4096, time.Minute, time.Now)
	mux.Handle("POST /v1/machine/services/{serviceID}/releases", RequireMachineAuthentication(h.organizationID, verifier, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := MachinePrincipalFromContext(r.Context())
		if !ok {
			writeError(w, 401, "machine_authentication_required")
			return
		}
		if repo == nil {
			writeError(w, 503, "machine_releases_unavailable")
			return
		}
		if ok, retry := limiter.allow(p); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, 429, "rate_limited")
			return
		}
		service := domain.ServiceID(r.PathValue("serviceID"))
		// Check before consulting repositories or making provider calls. Storage
		// repeats the same credential authorization inside the write transaction.
		if !identifierPattern.MatchString(string(service)) || repo.CheckMachinePrincipalAuthorization(r.Context(), p, domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: service}) != nil {
			writeError(w, 403, "access_denied")
			return
		}
		h.registerRelease(w, r, service, "", &p)
	})))
}
