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
)

type IdentityResolver interface {
	ResolveUser(context.Context, string, string) (domain.UserID, error)
}

type OIDCConfig struct {
	Issuer      string
	Audience    string
	JWKSURL     string
	UserInfoURL string
}

type OIDCAuthenticator struct {
	issuer      string
	audience    string
	keys        keyfunc.Keyfunc
	users       IdentityResolver
	userInfoURL string
	httpClient  *http.Client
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
	if users == nil || config.Audience == "" || !validIssuerURL(config.Issuer) || !validJWKSURL(config.JWKSURL) || !validJWKSURL(config.UserInfoURL) {
		return nil, errors.New("OIDC issuer, audience, JWKS URL, userinfo URL, and identity resolver are required")
	}
	keys, err := keyfunc.NewDefaultCtx(ctx, []string{config.JWKSURL})
	if err != nil {
		return nil, fmt.Errorf("initialize OIDC signing keys: %w", err)
	}
	return &OIDCAuthenticator{
		issuer: config.Issuer, audience: config.Audience, keys: keys, users: users, userInfoURL: config.UserInfoURL,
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
		return domain.VerifiedExternalIdentity{}, err
	}
	userInfoRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, auth.userInfoURL, nil)
	if err != nil {
		return domain.VerifiedExternalIdentity{}, errors.New("OIDC userinfo request could not be created")
	}
	userInfoRequest.Header.Set("Authorization", "Bearer "+bearerToken)
	userInfoRequest.Header.Set("Accept", "application/json")
	response, err := auth.httpClient.Do(userInfoRequest)
	if err != nil {
		return domain.VerifiedExternalIdentity{}, fmt.Errorf("request verified OIDC user information: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return domain.VerifiedExternalIdentity{}, ErrUnauthenticated
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 16*1024+1))
	if err != nil || len(body) > 16*1024 {
		return domain.VerifiedExternalIdentity{}, ErrUnauthenticated
	}
	var userInfo struct {
		Subject       string          `json:"sub"`
		Email         string          `json:"email"`
		EmailVerified json.RawMessage `json:"email_verified"`
	}
	if err := json.Unmarshal(body, &userInfo); err != nil || userInfo.Subject != claims.Subject || !isVerifiedEmail(userInfo.EmailVerified) {
		return domain.VerifiedExternalIdentity{}, ErrUnauthenticated
	}
	address, err := mail.ParseAddress(userInfo.Email)
	if err != nil || address.Address != strings.TrimSpace(userInfo.Email) {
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
	if err != nil || token == nil || !token.Valid || claims.Subject == "" || claims.ExpiresAt == nil || claims.IssuedAt == nil {
		return nil, "", ErrUnauthenticated
	}
	if claims.TokenUse != "" {
		if claims.TokenUse != "access" || claims.ClientID != auth.audience ||
			(len(claims.Audience) > 0 && !containsAudience(claims.Audience, auth.audience)) {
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
