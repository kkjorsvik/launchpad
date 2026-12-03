package api

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJWKSRefreshFailureIsSanitized(t *testing.T) {
	// The keyfunc dependency otherwise logs both the raw error and remote URL.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		_, _ = w.Write([]byte("synthetic-provider-body-marker"))
	}))
	defer server.Close()
	var logs bytes.Buffer
	oldLogger, oldWriter := slog.Default(), log.Writer()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer func() { slog.SetDefault(oldLogger); log.SetOutput(oldWriter) }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := NewOIDCAuthenticator(ctx, OIDCConfig{Issuer: server.URL, Audience: "api", JWKSURL: server.URL + "/synthetic-endpoint-marker", UserInfoURL: server.URL + "/userinfo"}, &resolver{})
	if err != nil {
		t.Fatal("existing initial refresh failure behavior changed")
	}
	output := logs.String()
	if strings.Contains(output, "synthetic-provider-body-marker") || strings.Contains(output, "synthetic-endpoint-marker") || !strings.Contains(output, "oidc_jwks_refresh_error") {
		t.Fatal("JWKS error not sanitized")
	}
}
