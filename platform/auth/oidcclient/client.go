package oidcclient

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
)

var (
	// ErrProviderUnavailable means the identity provider could not be reached
	// or failed (network error, 5xx). Callers should return 503, not 401.
	ErrProviderUnavailable = errors.New("identity provider unavailable")
	// ErrAuthenticationFailed means the callback or the provider's answer was
	// not acceptable. The detail is deliberately generic; it is safe to log.
	ErrAuthenticationFailed = errors.New("authentication failed")
)

const (
	AuthMethodBasic = "client_secret_basic"
	AuthMethodPost  = "client_secret_post"
	AuthMethodNone  = "none"
)

// Endpoints are the resolved provider URLs. Authorization and Token are
// required. UserInfo is optional and used only to complete a missing email.
type Endpoints struct {
	Authorization string
	Token         string
	UserInfo      string
}

type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string // empty for a public client (AuthMethodNone)
	AuthMethod   string // defaults to client_secret_basic, or none without a secret
	RedirectURI  string
	Scopes       []string // must include "openid"
	Endpoints    Endpoints
	// RequireIssParam makes the RFC 9207 "iss" authorization response
	// parameter mandatory (set when metadata advertises support).
	RequireIssParam bool
	Keys            keyfunc.Keyfunc
	HTTPClient      *http.Client
	Now             func() time.Time
	Leeway          time.Duration
}

type Client struct {
	cfg Config
}

// Flow is the per-login secret state. The caller must keep it only in a sealed,
// HttpOnly cookie and consume it once.
type Flow struct {
	State    string `json:"state"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
}

// Identity is the validated result of a login.
type Identity struct {
	Issuer        string
	Subject       string
	Email         string
	EmailVerified bool
}

func New(cfg Config) (*Client, error) {
	if err := ValidIssuer(cfg.Issuer); err != nil {
		return nil, err
	}
	if cfg.ClientID == "" || cfg.Keys == nil {
		return nil, errors.New("client ID and signing keys are required")
	}
	if cfg.AuthMethod == "" {
		cfg.AuthMethod = AuthMethodBasic
		if cfg.ClientSecret == "" {
			cfg.AuthMethod = AuthMethodNone
		}
	}
	switch cfg.AuthMethod {
	case AuthMethodBasic, AuthMethodPost:
		if cfg.ClientSecret == "" {
			return nil, errors.New("a client secret is required for " + cfg.AuthMethod)
		}
	case AuthMethodNone:
		if cfg.ClientSecret != "" {
			return nil, errors.New("a client secret was configured but the client authentication method is none")
		}
	default:
		return nil, fmt.Errorf("unsupported client authentication method %q (use client_secret_basic, client_secret_post, or none)", cfg.AuthMethod)
	}
	if !slices.Contains(cfg.Scopes, "openid") {
		return nil, errors.New("scopes must include openid")
	}
	for _, scope := range cfg.Scopes {
		if scope == "" || strings.ContainsAny(scope, " \t\r\n\"\\") {
			return nil, errors.New("scopes must be non-empty tokens without spaces")
		}
	}
	if _, err := CheckScheme("redirect URI", cfg.RedirectURI); err != nil {
		return nil, err
	}
	for name, value := range map[string]string{"authorization endpoint": cfg.Endpoints.Authorization, "token endpoint": cfg.Endpoints.Token} {
		if _, err := CheckScheme(name, value); err != nil {
			return nil, err
		}
	}
	if cfg.Endpoints.UserInfo != "" {
		if _, err := CheckScheme("userinfo endpoint", cfg.Endpoints.UserInfo); err != nil {
			return nil, err
		}
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = NewHTTPClient()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Leeway == 0 {
		cfg.Leeway = 30 * time.Second
	}
	return &Client{cfg: cfg}, nil
}

func randomString(n int) (string, error) {
	buffer := make([]byte, n)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

func challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// StartLogin creates the per-login secrets and the provider authorization URL
// (response_type=code, S256 PKCE, state, nonce).
func (c *Client) StartLogin() (string, Flow, error) {
	state, err := randomString(32)
	if err != nil {
		return "", Flow{}, err
	}
	nonce, err := randomString(32)
	if err != nil {
		return "", Flow{}, err
	}
	verifier, err := randomString(48) // 64 characters, within RFC 7636's 43-128
	if err != nil {
		return "", Flow{}, err
	}
	target, err := url.Parse(c.cfg.Endpoints.Authorization)
	if err != nil {
		return "", Flow{}, err
	}
	query := target.Query()
	query.Set("response_type", "code")
	query.Set("client_id", c.cfg.ClientID)
	query.Set("redirect_uri", c.cfg.RedirectURI)
	query.Set("scope", strings.Join(c.cfg.Scopes, " "))
	query.Set("state", state)
	query.Set("nonce", nonce)
	query.Set("code_challenge", challenge(verifier))
	query.Set("code_challenge_method", "S256")
	target.RawQuery = query.Encode()
	return target.String(), Flow{State: state, Nonce: nonce, Verifier: verifier}, nil
}

type idTokenClaims struct {
	jwt.RegisteredClaims
	Nonce           string          `json:"nonce"`
	AuthorizedParty string          `json:"azp"`
	AtHash          string          `json:"at_hash"`
	Email           string          `json:"email"`
	EmailVerified   json.RawMessage `json:"email_verified"`
}

// Complete validates the authorization response against the stored flow,
// exchanges the code, validates the ID token, and returns the identity. The
// access token is used at most once (UserInfo email completion) and discarded.
func (c *Client) Complete(ctx context.Context, flow Flow, params url.Values) (*Identity, error) {
	if flow.State == "" || flow.Nonce == "" || flow.Verifier == "" {
		return nil, ErrAuthenticationFailed
	}
	if params.Get("error") != "" {
		return nil, ErrAuthenticationFailed // never reflect provider-supplied text
	}
	if subtle.ConstantTimeCompare([]byte(flow.State), []byte(params.Get("state"))) != 1 {
		return nil, ErrAuthenticationFailed
	}
	// RFC 9207: reject a response that names a different issuer (mix-up).
	if iss, present := params["iss"]; present {
		if len(iss) != 1 || iss[0] != c.cfg.Issuer {
			return nil, ErrAuthenticationFailed
		}
	} else if c.cfg.RequireIssParam {
		return nil, ErrAuthenticationFailed
	}
	code := params.Get("code")
	if code == "" || len(code) > 4096 || len(params["code"]) != 1 {
		return nil, ErrAuthenticationFailed
	}

	tokens, err := c.exchange(ctx, code, flow.Verifier)
	if err != nil {
		return nil, err
	}
	claims, err := c.verifyIDToken(ctx, tokens.IDToken, flow.Nonce)
	if err != nil {
		return nil, ErrAuthenticationFailed
	}
	if claims.AtHash != "" && !atHashMatches(tokens.IDToken, tokens.AccessToken, claims.AtHash) {
		return nil, ErrAuthenticationFailed
	}
	identity := &Identity{Issuer: claims.Issuer, Subject: claims.Subject}
	if claims.Email != "" {
		identity.Email, identity.EmailVerified = claims.Email, verifiedFlag(claims.EmailVerified)
	} else if c.cfg.Endpoints.UserInfo != "" && slices.Contains(c.cfg.Scopes, "email") {
		c.completeEmailFromUserInfo(ctx, tokens.AccessToken, identity)
	}
	if address, err := mail.ParseAddress(identity.Email); err != nil || address.Address != strings.TrimSpace(identity.Email) {
		identity.Email, identity.EmailVerified = "", false
	}
	return identity, nil
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	IDToken     string `json:"id_token"`
}

func (c *Client) exchange(ctx context.Context, code, verifier string) (*tokenResponse, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {c.cfg.RedirectURI},
		"code_verifier": {verifier},
	}
	if c.cfg.AuthMethod != AuthMethodBasic {
		form.Set("client_id", c.cfg.ClientID)
	}
	if c.cfg.AuthMethod == AuthMethodPost {
		form.Set("client_secret", c.cfg.ClientSecret)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Endpoints.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, ErrAuthenticationFailed
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	if c.cfg.AuthMethod == AuthMethodBasic {
		// RFC 6749 2.3.1: form-urlencode the credentials before Basic encoding.
		request.SetBasicAuth(url.QueryEscape(c.cfg.ClientID), url.QueryEscape(c.cfg.ClientSecret))
	}
	response, err := c.cfg.HTTPClient.Do(request)
	if err != nil {
		return nil, ErrProviderUnavailable
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20+1))
	if err != nil || len(body) > 1<<20 {
		return nil, ErrProviderUnavailable
	}
	if response.StatusCode >= 500 || response.StatusCode == http.StatusTooManyRequests {
		return nil, ErrProviderUnavailable
	}
	if response.StatusCode != http.StatusOK {
		return nil, ErrAuthenticationFailed
	}
	var tokens tokenResponse
	if err := json.Unmarshal(body, &tokens); err != nil || tokens.IDToken == "" || !strings.EqualFold(tokens.TokenType, "bearer") {
		return nil, ErrAuthenticationFailed
	}
	return &tokens, nil
}

func (c *Client) verifyIDToken(ctx context.Context, raw, nonce string) (*idTokenClaims, error) {
	claims := &idTokenClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, c.cfg.Keys.KeyfuncCtx(ctx),
		jwt.WithValidMethods([]string{"RS256", "RS384", "RS512", "ES256", "ES384", "ES512", "PS256", "PS384", "PS512", "EdDSA"}),
		jwt.WithIssuer(c.cfg.Issuer), jwt.WithAudience(c.cfg.ClientID),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithLeeway(c.cfg.Leeway), jwt.WithTimeFunc(c.cfg.Now))
	if err != nil || token == nil || !token.Valid {
		return nil, errors.New("invalid ID token")
	}
	if claims.Subject == "" || claims.IssuedAt == nil || claims.ExpiresAt == nil {
		return nil, errors.New("ID token lacks required claims")
	}
	if subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(nonce)) != 1 || claims.Nonce == "" {
		return nil, errors.New("nonce mismatch")
	}
	// OIDC Core 3.1.3.7 items 4-5: with several audiences azp is required and
	// must be this client; if present it must always be this client.
	if len(claims.Audience) > 1 && claims.AuthorizedParty == "" {
		return nil, errors.New("azp required")
	}
	if claims.AuthorizedParty != "" && claims.AuthorizedParty != c.cfg.ClientID {
		return nil, errors.New("azp mismatch")
	}
	return claims, nil
}

// atHashMatches verifies the optional at_hash binding between the ID token and
// the access token (OIDC Core 3.1.3.6).
func atHashMatches(idToken, accessToken, atHash string) bool {
	if accessToken == "" {
		return false
	}
	parsed, _, err := jwt.NewParser().ParseUnverified(idToken, jwt.MapClaims{})
	if err != nil {
		return false
	}
	var digest []byte
	switch parsed.Method.Alg() {
	case "RS256", "ES256", "PS256":
		sum := sha256.Sum256([]byte(accessToken))
		digest = sum[:]
	case "RS384", "ES384", "PS384":
		sum := sha512.Sum384([]byte(accessToken))
		digest = sum[:]
	case "RS512", "ES512", "PS512", "EdDSA":
		sum := sha512.Sum512([]byte(accessToken))
		digest = sum[:]
	default:
		return false
	}
	expected := base64.RawURLEncoding.EncodeToString(digest[:len(digest)/2])
	return subtle.ConstantTimeCompare([]byte(expected), []byte(atHash)) == 1
}

func verifiedFlag(raw json.RawMessage) bool {
	var boolean bool
	if json.Unmarshal(raw, &boolean) == nil {
		return boolean
	}
	var text string
	return json.Unmarshal(raw, &text) == nil && strings.EqualFold(text, "true")
}

// completeEmailFromUserInfo is best effort: it can only add an email, and only
// when the response's sub equals the already validated ID-token subject.
func (c *Client) completeEmailFromUserInfo(ctx context.Context, accessToken string, identity *Identity) {
	if accessToken == "" {
		return
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.Endpoints.UserInfo, nil)
	if err != nil {
		return
	}
	request.Header.Set("Authorization", "Bearer "+accessToken)
	request.Header.Set("Accept", "application/json")
	response, err := c.cfg.HTTPClient.Do(request)
	if err != nil {
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 16*1024+1))
	if err != nil || len(body) > 16*1024 {
		return
	}
	var info struct {
		Subject       string          `json:"sub"`
		Email         string          `json:"email"`
		EmailVerified json.RawMessage `json:"email_verified"`
	}
	if json.Unmarshal(body, &info) != nil || info.Subject != identity.Subject {
		return
	}
	identity.Email, identity.EmailVerified = info.Email, verifiedFlag(info.EmailVerified)
}
