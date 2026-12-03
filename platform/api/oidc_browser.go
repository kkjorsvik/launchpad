package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/kkjorsvik/launchpad/platform/auth/oidcclient"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/operational"
)

const (
	oidcFlowLifetime      = 10 * time.Minute
	oidcDefaultSessionTTL = 8 * time.Hour
	oidcMaxSessionTTL     = 24 * time.Hour
	oidcMinSessionTTL     = 5 * time.Minute
)

// KeyFunc exposes the verified signing-key set so the browser flow validates
// ID tokens against the same configured JWKS as bearer access tokens.
func (auth *OIDCAuthenticator) KeyFunc() keyfunc.Keyfunc {
	if auth == nil {
		return nil
	}
	return auth.keys
}

type OIDCBrowserConfig struct {
	Client            *oidcclient.Client
	Issuer            string
	ClientID          string
	BrowserOrigin     string
	RedirectURI       string
	LogoutRedirectURI string
	// EndSessionURL, when set, is the provider's RP-initiated logout endpoint
	// (already checked against the endpoint policy by the caller).
	EndSessionURL string
	SessionSecret string
	CookieSecure  bool
	SessionTTL    time.Duration
	Bearer        *OIDCAuthenticator
	Users         IdentityResolver
	Now           func() time.Time
}

// oidcSession is the sealed cookie payload. It holds identity only: no access,
// refresh, or ID token ever reaches the browser or is stored.
type oidcSession struct {
	Issuer        string `json:"iss"`
	Subject       string `json:"sub"`
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"email_verified,omitempty"`
	IssuedAt      int64  `json:"iat"`
	ExpiresAt     int64  `json:"exp"`
}

type oidcFlow struct {
	oidcclient.Flow
	ReturnTo string `json:"return_to"`
	IssuedAt int64  `json:"issued_at"`
}

// OIDCBrowserAuthenticator provides console login for any standards-compliant
// OpenID Provider. Bearer-token API authentication is delegated unchanged to
// the existing OIDCAuthenticator; browser sessions resolve the validated
// external (issuer, subject) through the same IdentityResolver, so Launchpad's
// users, memberships, status, and authorization are enforced exactly as for
// every other credential.
type OIDCBrowserAuthenticator struct {
	config   OIDCBrowserConfig
	sessions *oidcclient.Sealer
	flows    *oidcclient.Sealer
	replay   *oidcclient.ReplayGuard
	ttl      time.Duration
}

func NewOIDCBrowserAuthenticator(config OIDCBrowserConfig) (*OIDCBrowserAuthenticator, error) {
	if config.Client == nil || config.Bearer == nil || config.Users == nil || config.ClientID == "" ||
		config.Issuer == "" || config.Bearer.IdentityIssuer() != config.Issuer ||
		!sameOrigin(config.BrowserOrigin, config.BrowserOrigin) ||
		!sameOriginURL(config.BrowserOrigin, config.RedirectURI) || !sameOriginURL(config.BrowserOrigin, config.LogoutRedirectURI) {
		return nil, errors.New("OIDC browser client, issuer, origin, redirect, and verifier settings are required")
	}
	redirect, _ := url.Parse(config.RedirectURI)
	if redirect.Path != "/auth/callback" || redirect.RawQuery != "" {
		return nil, errors.New("OIDC redirect URI must be <browser origin>/auth/callback")
	}
	origin, _ := url.Parse(config.BrowserOrigin)
	if origin.Scheme == "https" && !config.CookieSecure {
		return nil, errors.New("session cookies must be secure when the browser origin uses HTTPS")
	}
	if config.SessionTTL == 0 {
		config.SessionTTL = oidcDefaultSessionTTL
	}
	if config.SessionTTL < oidcMinSessionTTL || config.SessionTTL > oidcMaxSessionTTL {
		return nil, errors.New("session lifetime must be between 5 minutes and 24 hours")
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	sessions, err := oidcclient.NewSealer(config.SessionSecret, "session")
	if err != nil {
		return nil, err
	}
	flows, err := oidcclient.NewSealer(config.SessionSecret, "flow")
	if err != nil {
		return nil, err
	}
	return &OIDCBrowserAuthenticator{config: config, sessions: sessions, flows: flows, replay: oidcclient.NewReplayGuard(), ttl: config.SessionTTL}, nil
}

func (auth *OIDCBrowserAuthenticator) Authenticate(ctx context.Context, request *http.Request) (Principal, error) {
	return auth.AuthenticateHTTP(ctx, nil, request)
}

// AuthenticateHTTP prefers an explicit Authorization header (bearer access
// token, validated by the existing rules) and otherwise uses the session cookie.
func (auth *OIDCBrowserAuthenticator) AuthenticateHTTP(ctx context.Context, w http.ResponseWriter, request *http.Request) (Principal, error) {
	if strings.TrimSpace(request.Header.Get("Authorization")) != "" {
		return auth.config.Bearer.Authenticate(ctx, request)
	}
	session, err := auth.readSession(w, request)
	if err != nil {
		return Principal{}, err
	}
	userID, err := auth.config.Users.ResolveUser(ctx, session.Issuer, session.Subject)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && userID == "") {
		return Principal{}, ErrUnauthenticated
	}
	if err != nil {
		return Principal{}, fmt.Errorf("resolve authenticated platform user: %w", err)
	}
	return Principal{UserID: userID}, nil
}

func (auth *OIDCBrowserAuthenticator) AuthenticateExternal(ctx context.Context, request *http.Request) (domain.VerifiedExternalIdentity, error) {
	return auth.AuthenticateExternalHTTP(ctx, nil, request)
}

func (auth *OIDCBrowserAuthenticator) AuthenticateExternalHTTP(ctx context.Context, w http.ResponseWriter, request *http.Request) (domain.VerifiedExternalIdentity, error) {
	if strings.TrimSpace(request.Header.Get("Authorization")) != "" {
		return auth.config.Bearer.AuthenticateExternal(ctx, request)
	}
	session, err := auth.readSession(w, request)
	if err != nil {
		return domain.VerifiedExternalIdentity{}, err
	}
	// Invitation acceptance needs a provider-verified email; a session without
	// one can still sign in for already-provisioned users.
	address, parseErr := mail.ParseAddress(session.Email)
	if !session.EmailVerified || parseErr != nil || address.Address != strings.TrimSpace(session.Email) {
		return domain.VerifiedExternalIdentity{}, ErrUnauthenticated
	}
	return domain.VerifiedExternalIdentity{Issuer: session.Issuer, Subject: session.Subject, Email: session.Email}, nil
}

func (auth *OIDCBrowserAuthenticator) readSession(w http.ResponseWriter, request *http.Request) (*oidcSession, error) {
	cookie, err := request.Cookie(workOSSessionCookie)
	if err != nil || cookie.Value == "" {
		return nil, ErrUnauthenticated
	}
	var session oidcSession
	now := auth.config.Now()
	if err := auth.sessions.Open(cookie.Value, &session); err != nil || session.Issuer != auth.config.Issuer || session.Subject == "" ||
		now.Unix() >= session.ExpiresAt || session.IssuedAt > now.Add(time.Minute).Unix() {
		auth.clearSession(w)
		return nil, ErrUnauthenticated
	}
	return &session, nil
}

// Wrap adds /auth/login, /auth/callback, /auth/session, /auth/logout and the
// console around the API handler, with the same CSRF and header protections as
// the WorkOS browser flow.
func (auth *OIDCBrowserAuthenticator) Wrap(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/login", auth.login)
	mux.HandleFunc("GET /auth/callback", auth.callback)
	mux.Handle("GET /auth/session", sessionProbeHandler(auth))
	mux.HandleFunc("POST /auth/logout", auth.logout)
	registerConsoleRoutes(mux)
	mux.Handle("/", next)
	return secureHeaders(browserCSRFProtection(auth.config.BrowserOrigin, mux))
}

func (auth *OIDCBrowserAuthenticator) login(w http.ResponseWriter, r *http.Request) {
	authorizationURL, flow, err := auth.config.Client.StartLogin()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "authentication_unavailable")
		return
	}
	sealed, err := auth.flows.Seal(oidcFlow{Flow: flow, ReturnTo: safeLoginReturnPath(r.URL.Query().Get("return_to")), IssuedAt: auth.config.Now().Unix()})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "authentication_unavailable")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: workOSFlowCookie, Value: sealed, Path: "/auth/callback", MaxAge: int(oidcFlowLifetime.Seconds()),
		HttpOnly: true, Secure: auth.config.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, authorizationURL, http.StatusFound)
}

func (auth *OIDCBrowserAuthenticator) callback(w http.ResponseWriter, r *http.Request) {
	auth.clearFlow(w) // the flow is single-use whatever happens next
	cookie, err := r.Cookie(workOSFlowCookie)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return
	}
	var flow oidcFlow
	now := auth.config.Now()
	if err := auth.flows.Open(cookie.Value, &flow); err != nil || flow.State == "" {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return
	}
	age := now.Sub(time.Unix(flow.IssuedAt, 0))
	if age > oidcFlowLifetime || age < -30*time.Second ||
		!auth.replay.Consume(flow.State, now, time.Unix(flow.IssuedAt, 0).Add(oidcFlowLifetime+time.Minute)) {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	identity, err := auth.config.Client.Complete(ctx, flow.Flow, r.URL.Query())
	if err != nil {
		if errors.Is(err, oidcclient.ErrProviderUnavailable) {
			operational.Event(ctx, "oidc_login_provider_unavailable")
			writeError(w, http.StatusServiceUnavailable, "authentication_unavailable")
			return
		}
		operational.Event(ctx, "oidc_login_rejected")
		writeError(w, http.StatusUnauthorized, "authentication_failed")
		return
	}
	// A fresh session and CSRF token are issued on every login (no session
	// fixation): nothing from a pre-login cookie survives.
	sealed, err := auth.sessions.Seal(oidcSession{
		Issuer: identity.Issuer, Subject: identity.Subject, Email: identity.Email, EmailVerified: identity.EmailVerified,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(auth.ttl).Unix(),
	})
	csrfValue, csrfErr := randomToken()
	if err != nil || csrfErr != nil || len(sealed) > 3800 {
		writeError(w, http.StatusInternalServerError, "authentication_unavailable")
		return
	}
	http.SetCookie(w, auth.sessionCookie(sealed))
	http.SetCookie(w, &http.Cookie{
		Name: workOSCSRFCookie, Value: csrfValue, Path: "/", MaxAge: int(auth.ttl.Seconds()),
		HttpOnly: false, Secure: auth.config.CookieSecure, SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, auth.config.BrowserOrigin+flow.ReturnTo, http.StatusSeeOther)
}

func (auth *OIDCBrowserAuthenticator) logout(w http.ResponseWriter, r *http.Request) {
	redirectURI := auth.config.LogoutRedirectURI
	if auth.config.EndSessionURL != "" {
		if target, err := url.Parse(auth.config.EndSessionURL); err == nil {
			query := target.Query()
			query.Set("client_id", auth.config.ClientID)
			query.Set("post_logout_redirect_uri", auth.config.LogoutRedirectURI)
			target.RawQuery = query.Encode()
			redirectURI = target.String()
		}
	}
	auth.clearSession(w)
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		writeJSON(w, http.StatusOK, map[string]string{"redirect_url": redirectURI})
		return
	}
	http.Redirect(w, r, redirectURI, http.StatusSeeOther)
}

func (auth *OIDCBrowserAuthenticator) sessionCookie(value string) *http.Cookie {
	return &http.Cookie{
		Name: workOSSessionCookie, Value: value, Path: "/", MaxAge: int(auth.ttl.Seconds()),
		HttpOnly: true, Secure: auth.config.CookieSecure, SameSite: http.SameSiteLaxMode,
	}
}

func (auth *OIDCBrowserAuthenticator) clearFlow(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: workOSFlowCookie, Value: "", Path: "/auth/callback", MaxAge: -1, HttpOnly: true, Secure: auth.config.CookieSecure, SameSite: http.SameSiteLaxMode})
}

func (auth *OIDCBrowserAuthenticator) clearSession(w http.ResponseWriter) {
	if w == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{Name: workOSSessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: auth.config.CookieSecure, SameSite: http.SameSiteLaxMode})
	http.SetCookie(w, &http.Cookie{Name: workOSCSRFCookie, Value: "", Path: "/", MaxAge: -1, Secure: auth.config.CookieSecure, SameSite: http.SameSiteStrictMode})
}

var _ Authenticator = (*OIDCBrowserAuthenticator)(nil)
var _ ExternalAuthenticator = (*OIDCBrowserAuthenticator)(nil)
var _ HTTPAuthenticator = (*OIDCBrowserAuthenticator)(nil)
var _ ExternalHTTPAuthenticator = (*OIDCBrowserAuthenticator)(nil)
