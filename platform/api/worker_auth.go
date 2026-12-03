package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
)

var ErrInvalidWorkerAuthenticator = errors.New("worker authenticator requires a token of at least 32 bytes")

type WorkerAuthenticator interface {
	AuthenticateWorker(context.Context, *http.Request) error
}

type StaticWorkerAuthenticator struct {
	token []byte
}

func NewStaticWorkerAuthenticator(token string) (*StaticWorkerAuthenticator, error) {
	token = strings.TrimSpace(token)
	if len([]byte(token)) < 32 {
		return nil, ErrInvalidWorkerAuthenticator
	}
	return &StaticWorkerAuthenticator{token: []byte(token)}, nil
}

func (auth *StaticWorkerAuthenticator) AuthenticateWorker(_ context.Context, request *http.Request) error {
	if auth == nil || len(auth.token) < 32 {
		return ErrUnauthenticated
	}
	parts := strings.Fields(request.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || subtle.ConstantTimeCompare([]byte(parts[1]), auth.token) != 1 {
		return ErrUnauthenticated
	}
	return nil
}

func RequireWorkerAuthentication(authenticator WorkerAuthenticator, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hasMachineBearer(r) {
			writeError(w, http.StatusUnauthorized, "worker_authentication_required")
			return
		}
		if authenticator == nil {
			writeError(w, http.StatusServiceUnavailable, "worker_authentication_unavailable")
			return
		}
		if err := authenticator.AuthenticateWorker(r.Context(), r); err != nil {
			writeError(w, http.StatusUnauthorized, "worker_authentication_required")
			return
		}
		next.ServeHTTP(w, r)
	})
}
