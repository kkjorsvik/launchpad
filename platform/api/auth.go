package api

import (
	"context"
	"errors"
	"net/http"
)

var ErrUnauthenticated = errors.New("unauthenticated")

type principalContextKey struct{}

func withPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, principal)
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
