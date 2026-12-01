package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

type IdentityResolver interface {
	ResolveUser(context.Context, string, string) (domain.UserID, error)
}

type OIDCConfig struct {
	Issuer   string
	Audience string
	JWKSURL  string
}

type OIDCAuthenticator struct {
	issuer   string
	audience string
	keys     keyfunc.Keyfunc
	users    IdentityResolver
}

func (auth *OIDCAuthenticator) IdentityIssuer() string {
	if auth == nil {
		return ""
	}
	return auth.issuer
}

type accessTokenClaims struct {
	jwt.RegisteredClaims
	TokenUse string `json:"token_use"`
	ClientID string `json:"client_id"`
}

func NewOIDCAuthenticator(ctx context.Context, config OIDCConfig, users IdentityResolver) (*OIDCAuthenticator, error) {
	if users == nil || config.Audience == "" || !validIssuerURL(config.Issuer) || !validJWKSURL(config.JWKSURL) {
		return nil, errors.New("OIDC issuer, audience, JWKS URL, and identity resolver are required")
	}
	keys, err := keyfunc.NewDefaultCtx(ctx, []string{config.JWKSURL})
	if err != nil {
		return nil, fmt.Errorf("initialize OIDC signing keys: %w", err)
	}
	return &OIDCAuthenticator{issuer: config.Issuer, audience: config.Audience, keys: keys, users: users}, nil
}

func validIssuerURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Host != "" && parsed.User == nil && parsed.Fragment == "" && parsed.RawQuery == "" &&
		(parsed.Scheme == "https" || parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname()))
}

func validJWKSURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Host != "" && parsed.User == nil && parsed.Fragment == "" && parsed.RawQuery == "" &&
		(parsed.Scheme == "https" || parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname()))
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "[::1]"
}

func (auth *OIDCAuthenticator) Authenticate(ctx context.Context, request *http.Request) (Principal, error) {
	if auth == nil || auth.keys == nil || auth.users == nil {
		return Principal{}, errors.New("OIDC authenticator is not configured")
	}
	parts := strings.Fields(request.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return Principal{}, ErrUnauthenticated
	}
	claims := &accessTokenClaims{}
	token, err := jwt.ParseWithClaims(parts[1], claims, auth.keys.KeyfuncCtx(ctx),
		jwt.WithValidMethods([]string{"RS256", "RS384", "RS512", "ES256", "ES384", "ES512", "EdDSA"}),
		jwt.WithIssuer(auth.issuer), jwt.WithIssuedAt(), jwt.WithLeeway(30*time.Second))
	if err != nil || token == nil || !token.Valid || claims.Subject == "" || claims.ExpiresAt == nil || claims.IssuedAt == nil {
		return Principal{}, ErrUnauthenticated
	}
	if claims.TokenUse != "" {
		if claims.TokenUse != "access" || claims.ClientID != auth.audience ||
			(len(claims.Audience) > 0 && !containsAudience(claims.Audience, auth.audience)) {
			return Principal{}, ErrUnauthenticated
		}
	} else {
		typ, _ := token.Header["typ"].(string)
		if (typ != "at+jwt" && typ != "application/at+jwt") || !containsAudience(claims.Audience, auth.audience) {
			return Principal{}, ErrUnauthenticated
		}
	}
	userID, err := auth.users.ResolveUser(ctx, claims.Issuer, claims.Subject)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && userID == "") {
		return Principal{}, ErrUnauthenticated
	}
	if err != nil {
		return Principal{}, fmt.Errorf("resolve authenticated platform user: %w", err)
	}
	return Principal{UserID: userID}, nil
}

func containsAudience(audiences jwt.ClaimStrings, expected string) bool {
	for _, audience := range audiences {
		if audience == expected {
			return true
		}
	}
	return false
}
