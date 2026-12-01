package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

var ErrUnauthenticated = errors.New("unauthenticated")

type principalContextKey struct{}
type externalIdentityContextKey struct{}

func withPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, principal)
}

type ExternalAuthenticator interface {
	AuthenticateExternal(context.Context, *http.Request) (domain.VerifiedExternalIdentity, error)
}

func externalIdentityFromContext(ctx context.Context) (domain.VerifiedExternalIdentity, bool) {
	identity, ok := ctx.Value(externalIdentityContextKey{}).(domain.VerifiedExternalIdentity)
	return identity, ok
}

// RequireExternalAuthentication verifies an access token and retrieves a
// verified email for invitation acceptance. It deliberately does not require
// an existing Launchpad account.
func RequireExternalAuthentication(authenticator ExternalAuthenticator, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authenticator == nil {
			writeError(w, http.StatusServiceUnavailable, "authentication_unavailable")
			return
		}
		identity, err := authenticator.AuthenticateExternal(r.Context(), r)
		if errors.Is(err, ErrUnauthenticated) || (err == nil && (identity.Issuer == "" || identity.Subject == "" || identity.Email == "")) {
			writeError(w, http.StatusUnauthorized, "authentication_required")
			return
		}
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "authentication_unavailable")
			return
		}
		ctx := context.WithValue(r.Context(), externalIdentityContextKey{}, identity)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireAuthentication runs the provider-specific authenticator and attaches
// only its resolved internal identity. Missing credentials return 401; internal
// verifier failures return a sanitized 500 response.
func RequireAuthentication(authenticator Authenticator, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authenticator == nil {
			writeError(w, http.StatusServiceUnavailable, "authentication_unavailable")
			return
		}
		principal, err := authenticator.Authenticate(r.Context(), r)
		if errors.Is(err, ErrUnauthenticated) || (err == nil && principal.UserID == "") {
			writeError(w, http.StatusUnauthorized, "authentication_required")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		next.ServeHTTP(w, r.WithContext(withPrincipal(r.Context(), principal)))
	})
}
