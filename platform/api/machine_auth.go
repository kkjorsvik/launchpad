package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/machineidentity"
)

// MachineCredentialAuthenticator is independent of human and worker auth.
// Implementations enforce organization scope before recording credential use.
type MachineCredentialAuthenticator interface {
	AuthenticateMachineCredentialForOrganization(context.Context, domain.OrganizationID, string) (domain.MachinePrincipal, error)
}

type machinePrincipalContextKey struct{}

// MachinePrincipalFromContext returns only the verified machine principal.
// No machine ID is ever converted into a human UserID.
func MachinePrincipalFromContext(ctx context.Context) (domain.MachinePrincipal, bool) {
	principal, ok := ctx.Value(machinePrincipalContextKey{}).(domain.MachinePrincipal)
	return principal, ok
}

// Reserve the machine token family at all other authentication boundaries,
// including malformed or duplicate machine Bearer headers. Human OIDC and
// browser session authenticators must never receive machine material.
func hasMachineBearer(r *http.Request) bool {
	for _, value := range r.Header.Values("Authorization") {
		parts := strings.Fields(value)
		if len(parts) >= 2 && strings.EqualFold(parts[0], "Bearer") && strings.HasPrefix(parts[1], "lpm1.") {
			return true
		}
	}
	return false
}

func RequireMachineAuthentication(org domain.OrganizationID, authenticator MachineCredentialAuthenticator, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if authenticator == nil || org == "" {
			writeError(w, http.StatusServiceUnavailable, "machine_authentication_unavailable")
			return
		}
		values := r.Header.Values("Authorization")
		deny := func() {
			w.Header().Set("WWW-Authenticate", `Bearer realm="launchpad-machine"`)
			writeError(w, http.StatusUnauthorized, "machine_authentication_required")
		}
		if len(values) != 1 || len(values[0]) > 256 {
			deny()
			return
		}
		parts := strings.Fields(values[0])
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			deny()
			return
		}
		id, _, err := machineidentity.ParseVerifier(parts[1])
		if err != nil {
			deny()
			return
		}
		// Routes must never stack human authentication and machine authentication.
		if human, ok := principalFromContext(r.Context()); ok && human.UserID != "" {
			deny()
			return
		}
		principal, err := authenticator.AuthenticateMachineCredentialForOrganization(r.Context(), org, parts[1])
		if err != nil || principal.OrganizationID != org || principal.CredentialID != id || principal.MachineIdentityID == "" || principal.AuthenticationMethod != domain.MachineAuthenticationCredential || principal.Source.Validate() != nil {
			deny()
			return
		}
		ctx := context.WithValue(r.Context(), machinePrincipalContextKey{}, principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type machineSelfResponse struct {
	MachineIdentityID    domain.MachineIdentityID           `json:"machine_identity_id"`
	OrganizationID       domain.OrganizationID              `json:"organization_id"`
	CredentialID         domain.MachineCredentialID         `json:"credential_id"`
	AuthenticationMethod domain.MachineAuthenticationMethod `json:"authentication_method"`
	Source               machineSourceResponse              `json:"source"`
}

// This diagnostic is the sole machine-authenticated HTTP operation in this
// increment. It does not authorize release registration or observation.
func machineSelf(w http.ResponseWriter, r *http.Request) {
	p, ok := MachinePrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "machine_authentication_required")
		return
	}
	writeJSON(w, http.StatusOK, machineSelfResponse{MachineIdentityID: p.MachineIdentityID, OrganizationID: p.OrganizationID, CredentialID: p.CredentialID, AuthenticationMethod: p.AuthenticationMethod, Source: machineSourceResponse{System: p.Source.System, Instance: p.Source.Instance}})
}
