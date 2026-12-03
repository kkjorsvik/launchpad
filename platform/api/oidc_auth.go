package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/operational"
)

type IdentityResolver interface {
	ResolveUser(context.Context, string, string) (domain.UserID, error)
}

type OIDCConfig struct {
	Issuer         string
	Audience       string
	ClientID       string
	JWKSURL        string
	UserInfoURL    string
	UserInfoMethod string
}

type OIDCAuthenticator struct {
	issuer         string
	audience       string
	clientID       string
	keys           keyfunc.Keyfunc
	users          IdentityResolver
	userInfoURL    string
	userInfoMethod string
	httpClient     *http.Client
}

func (auth *OIDCAuthenticator) IdentityIssuer() string {
	if auth == nil {
		return ""
	}
	return auth.issuer
}

type accessTokenClaims struct {
	jwt.RegisteredClaims
	TokenUse   string `json:"token_use"`
	ClientID   string `json:"client_id"`
	SubProfile string `json:"sub_profile"`
}

func NewOIDCAuthenticator(ctx context.Context, config OIDCConfig, users IdentityResolver) (*OIDCAuthenticator, error) {
	if users == nil || config.Audience == "" && config.ClientID == "" || !validIssuerURL(config.Issuer) || !validJWKSURL(config.JWKSURL) || !validJWKSURL(config.UserInfoURL) {
		return nil, errors.New("OIDC issuer, audience or client ID, JWKS URL, userinfo URL, and identity resolver are required")
	}
	if config.Audience == "" {
		config.Audience = config.ClientID
	}
	if config.UserInfoMethod == "" {
		config.UserInfoMethod = http.MethodGet
	}
	if config.UserInfoMethod != http.MethodGet && config.UserInfoMethod != http.MethodPost {
		return nil, errors.New("OIDC userinfo method must be GET or POST")
	}
	// Keep the existing cache/refresh behavior, but prevent the dependency's
	// default logger from emitting provider URLs or arbitrary error values.
	keys, err := keyfunc.NewDefaultOverrideCtx(ctx, []string{config.JWKSURL}, keyfunc.Override{
		HTTPTimeout: 5 * time.Second,
		RefreshErrorHandlerFunc: func(string) func(context.Context, error) {
			return func(refreshCtx context.Context, _ error) {
				// The library cancels its per-refresh context before this callback.
				// Suppress only shutdown of the authenticator lifecycle.
				if ctx.Err() == nil {
					operational.Event(refreshCtx, "oidc_jwks_refresh_error")
				}
			}
		},
	})
	if err != nil {
		return nil, fmt.Errorf("initialize OIDC signing keys: %w", err)
	}
	return &OIDCAuthenticator{
		issuer: config.Issuer, audience: config.Audience, clientID: config.ClientID, keys: keys, users: users,
		userInfoURL: config.UserInfoURL, userInfoMethod: config.UserInfoMethod,
		httpClient: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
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
	claims, _, err := auth.verifyAccessToken(ctx, request)
	if err != nil {
		return Principal{}, err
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

func (auth *OIDCAuthenticator) AuthenticateExternal(ctx context.Context, request *http.Request) (domain.VerifiedExternalIdentity, error) {
	claims, bearerToken, err := auth.verifyAccessToken(ctx, request)
	if err != nil {
		operational.Event(ctx, "oidc_external_token_rejected")
		return domain.VerifiedExternalIdentity{}, err
	}
	userInfoRequest, err := http.NewRequestWithContext(ctx, auth.userInfoMethod, auth.userInfoURL, nil)
	if err != nil {
		return domain.VerifiedExternalIdentity{}, errors.New("OIDC userinfo request could not be created")
	}
	userInfoRequest.Header.Set("Authorization", "Bearer "+bearerToken)
	userInfoRequest.Header.Set("Accept", "application/json")
	response, err := auth.httpClient.Do(userInfoRequest)
	if err != nil {
		operational.Event(ctx, "oidc_userinfo_unavailable")
		return domain.VerifiedExternalIdentity{}, fmt.Errorf("request verified OIDC user information: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		operational.Event(ctx, "oidc_userinfo_rejected")
		return domain.VerifiedExternalIdentity{}, ErrUnauthenticated
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 16*1024+1))
	if err != nil || len(body) > 16*1024 {
		operational.Event(ctx, "oidc_userinfo_invalid_response")
		return domain.VerifiedExternalIdentity{}, ErrUnauthenticated
	}
	var userInfo struct {
		Subject       string          `json:"sub"`
		Email         string          `json:"email"`
		EmailVerified json.RawMessage `json:"email_verified"`
	}
	if err := json.Unmarshal(body, &userInfo); err != nil || userInfo.Subject != claims.Subject || !isVerifiedEmail(userInfo.EmailVerified) {
		operational.Event(ctx, "oidc_userinfo_identity_mismatch")
		return domain.VerifiedExternalIdentity{}, ErrUnauthenticated
	}
	address, err := mail.ParseAddress(userInfo.Email)
	if err != nil || address.Address != strings.TrimSpace(userInfo.Email) {
		operational.Event(ctx, "oidc_userinfo_email_invalid")
		return domain.VerifiedExternalIdentity{}, ErrUnauthenticated
	}
	return domain.VerifiedExternalIdentity{Issuer: claims.Issuer, Subject: claims.Subject, Email: strings.TrimSpace(userInfo.Email)}, nil
}

func isVerifiedEmail(value json.RawMessage) bool {
	var verified bool
	if json.Unmarshal(value, &verified) == nil {
		return verified
	}
	var text string
	return json.Unmarshal(value, &text) == nil && strings.EqualFold(text, "true")
}

func (auth *OIDCAuthenticator) verifyAccessToken(ctx context.Context, request *http.Request) (*accessTokenClaims, string, error) {
	if auth == nil || auth.keys == nil || auth.users == nil {
		return nil, "", errors.New("OIDC authenticator is not configured")
	}
	parts := strings.Fields(request.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return nil, "", ErrUnauthenticated
	}
	claims := &accessTokenClaims{}
	token, err := jwt.ParseWithClaims(parts[1], claims, auth.keys.KeyfuncCtx(ctx),
		jwt.WithValidMethods([]string{"RS256", "RS384", "RS512", "ES256", "ES384", "ES512", "EdDSA"}),
		jwt.WithIssuer(auth.issuer), jwt.WithIssuedAt(), jwt.WithLeeway(30*time.Second))
	if err != nil || token == nil || !token.Valid || claims.Subject == "" || claims.ExpiresAt == nil || claims.IssuedAt == nil ||
		claims.SubProfile != "" && claims.SubProfile != "user" {
		return nil, "", ErrUnauthenticated
	}
	if claims.TokenUse != "" {
		if claims.TokenUse != "access" || claims.ClientID != auth.audience ||
			(len(claims.Audience) > 0 && !containsAudience(claims.Audience, auth.audience)) {
			return nil, "", ErrUnauthenticated
		}
	} else if auth.clientID != "" {
		// WorkOS AuthKit access tokens omit `aud` by default. Their documented
		// application binding is `client_id`; if an audience is present, it must
		// also match the configured audience. Requiring client_id keeps ID tokens
		// and tokens issued to another application from authenticating here.
		if claims.ClientID != auth.clientID || len(claims.Audience) > 0 && !containsAudience(claims.Audience, auth.audience) {
			return nil, "", ErrUnauthenticated
		}
	} else {
		typ, _ := token.Header["typ"].(string)
		if (typ != "at+jwt" && typ != "application/at+jwt") || !containsAudience(claims.Audience, auth.audience) {
			return nil, "", ErrUnauthenticated
		}
	}
	return claims, parts[1], nil
}

func containsAudience(audiences jwt.ClaimStrings, expected string) bool {
	for _, audience := range audiences {
		if audience == expected {
			return true
		}
	}
	return false
}
