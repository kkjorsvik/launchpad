package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/operational"
	"github.com/kkjorsvik/launchpad/platform/version"
	workos "github.com/workos/workos-go/v10"
)

//go:embed console/index.html console/app.js console/styles.css
var consoleFiles embed.FS

const (
	workOSSessionCookie = "launchpad_session"
	workOSFlowCookie    = "launchpad_auth_flow"
	workOSCSRFCookie    = "launchpad_csrf"
	workOSSessionMaxAge = 30 * 24 * time.Hour
)

type WorkOSAuthConfig struct {
	ClientID          string
	RedirectURI       string
	LogoutRedirectURI string
	Issuer            string
	CookiePassword    string
	CookieSecure      bool
	BrowserOrigin     string
}

type authFlowState struct {
	State        string `json:"state"`
	CodeVerifier string `json:"code_verifier"`
	ReturnTo     string `json:"return_to"`
	IssuedAt     int64  `json:"issued_at"`
}

type workOSSessionUserContextKey struct{}

// WorkOSAuthenticator handles AuthKit browser sign-in and adapts its sealed
// session cookie to Launchpad's provider-neutral token authentication.
type WorkOSAuthenticator struct {
	config        WorkOSAuthConfig
	client        *workos.Client
	publicClient  *workos.PublicClient
	tokenVerifier *OIDCAuthenticator
}

func NewWorkOSAuthenticator(config WorkOSAuthConfig, verifier *OIDCAuthenticator) (*WorkOSAuthenticator, error) {
	if verifier == nil || strings.TrimSpace(config.ClientID) == "" || strings.TrimSpace(config.CookiePassword) == "" ||
		len(config.CookiePassword) < 32 || !sameOrigin(config.BrowserOrigin, config.BrowserOrigin) ||
		!sameOriginURL(config.BrowserOrigin, config.RedirectURI) || !sameOriginURL(config.BrowserOrigin, config.LogoutRedirectURI) ||
		config.Issuer == "" || verifier.IdentityIssuer() != config.Issuer || verifier.clientID != config.ClientID {
		return nil, errors.New("WorkOS client, cookie, redirect, issuer, and token verification settings are required")
	}
	redirect, _ := url.Parse(config.RedirectURI)
	if redirect.Path != "/auth/callback" {
		return nil, errors.New("WorkOS redirect URI must use /auth/callback")
	}
	origin, _ := url.Parse(config.BrowserOrigin)
	if origin.Scheme == "https" && !config.CookieSecure {
		return nil, errors.New("WorkOS session cookies must be secure when the browser origin uses HTTPS")
	}
	client := workos.NewClient("", workos.WithClientID(config.ClientID), workos.WithHTTPClient(&http.Client{Timeout: 10 * time.Second}))
	return &WorkOSAuthenticator{
		config: config, client: client, publicClient: workos.NewPublicClient(config.ClientID), tokenVerifier: verifier,
	}, nil
}

func (auth *WorkOSAuthenticator) Authenticate(ctx context.Context, request *http.Request) (Principal, error) {
	return auth.AuthenticateHTTP(ctx, nil, request)
}

func (auth *WorkOSAuthenticator) AuthenticateHTTP(ctx context.Context, w http.ResponseWriter, request *http.Request) (Principal, error) {
	tokenRequest, err := auth.requestWithSessionToken(ctx, w, request)
	if err != nil {
		return Principal{}, err
	}
	return auth.tokenVerifier.Authenticate(ctx, tokenRequest)
}

func (auth *WorkOSAuthenticator) AuthenticateExternal(ctx context.Context, request *http.Request) (domain.VerifiedExternalIdentity, error) {
	return auth.AuthenticateExternalHTTP(ctx, nil, request)
}

func (auth *WorkOSAuthenticator) AuthenticateExternalHTTP(ctx context.Context, w http.ResponseWriter, request *http.Request) (domain.VerifiedExternalIdentity, error) {
	tokenRequest, err := auth.requestWithSessionToken(ctx, w, request)
	if err != nil {
		return domain.VerifiedExternalIdentity{}, err
	}
	if user, ok := tokenRequest.Context().Value(workOSSessionUserContextKey{}).(*workos.User); ok && user != nil {
		claims, _, err := auth.tokenVerifier.verifyAccessToken(ctx, tokenRequest)
		if err != nil || user.ID != claims.Subject || !user.EmailVerified {
			return domain.VerifiedExternalIdentity{}, ErrUnauthenticated
		}
		address, err := mail.ParseAddress(user.Email)
		if err != nil || address.Address != strings.TrimSpace(user.Email) {
			return domain.VerifiedExternalIdentity{}, ErrUnauthenticated
		}
		return domain.VerifiedExternalIdentity{Issuer: claims.Issuer, Subject: claims.Subject, Email: strings.TrimSpace(user.Email)}, nil
	}
	return auth.tokenVerifier.AuthenticateExternal(ctx, tokenRequest)
}

func (auth *WorkOSAuthenticator) requestWithSessionToken(ctx context.Context, w http.ResponseWriter, request *http.Request) (*http.Request, error) {
	if strings.TrimSpace(request.Header.Get("Authorization")) != "" {
		return request, nil
	}
	cookie, err := request.Cookie(workOSSessionCookie)
	if err != nil || cookie.Value == "" {
		return nil, ErrUnauthenticated
	}
	sessionCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	result, err := auth.client.AuthenticateSession(sessionCtx, cookie.Value, auth.config.CookiePassword, workos.WithSessionIssuer(auth.config.Issuer))
	if err != nil {
		// A key-fetch failure is transient; preserve the encrypted session cookie.
		return nil, fmt.Errorf("verify WorkOS session: %w", err)
	}
	if result.NeedsRefresh {
		refreshed, refreshErr := workos.NewSession(auth.client, cookie.Value, auth.config.CookiePassword, workos.WithSessionIssuer(auth.config.Issuer)).Refresh(sessionCtx)
		if refreshed != nil && refreshed.Authenticated {
			cookie.Value = refreshed.SealedSession
			if w != nil {
				http.SetCookie(w, auth.sessionCookie(refreshed.SealedSession))
			}
		} else if refreshed != nil && (refreshed.Reason == "refresh_token_revoked" || refreshed.Reason == "invalid_session_cookie" || refreshed.Reason == "no_refresh_token") {
			auth.clearSession(w)
			return nil, ErrUnauthenticated
		} else {
			// WorkOS recommends preserving the cookie for network, 429, and 5xx
			// failures because the refresh token may still be valid.
			if refreshErr == nil {
				refreshErr = errors.New("WorkOS returned no refreshed session")
			}
			return nil, fmt.Errorf("refresh WorkOS session: %w", refreshErr)
		}
	} else if !result.Authenticated {
		operational.Event(request.Context(), "workos_session_rejected")
		auth.clearSession(w)
		return nil, ErrUnauthenticated
	}
	// The cookie contains a sealed session, not the access token. Unseal it
	// after the WorkOS SDK has verified the cookie and token signature.
	data, err := workos.Unseal[workos.SessionData](cookie.Value, auth.config.CookiePassword)
	if err != nil || data.AccessToken == "" {
		auth.clearSession(w)
		return nil, ErrUnauthenticated
	}
	requestContext := request.Context()
	if data.User != nil {
		requestContext = context.WithValue(requestContext, workOSSessionUserContextKey{}, data.User)
	}
	requestWithToken := request.Clone(requestContext)
	requestWithToken.Header = request.Header.Clone()
	requestWithToken.Header.Set("Authorization", "Bearer "+data.AccessToken)
	return requestWithToken, nil
}

func (auth *WorkOSAuthenticator) Wrap(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/login", auth.login)
	mux.HandleFunc("GET /auth/callback", auth.callback)
	mux.Handle("GET /auth/session", sessionProbeHandler(auth))
	mux.HandleFunc("POST /auth/logout", auth.logout)
	registerConsoleRoutes(mux)
	mux.Handle("/", next)
	return secureHeaders(auth.csrfProtection(mux))
}

// sessionProbeHandler reports the verified external subject of the current
// browser session or bearer token. It is how the first administrator discovers
// the subject to bootstrap; it does not require an existing Launchpad account.
func sessionProbeHandler(authenticator ExternalAuthenticator) http.Handler {
	return RequireExternalAuthentication(authenticator, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, ok := externalIdentityFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication_required")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "provider_subject": identity.Subject})
	}))
}

// registerConsoleRoutes serves the embedded console; shared by every browser
// authentication provider.
func registerConsoleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/console/", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /console", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/console/", http.StatusPermanentRedirect)
	})
	mux.Handle("GET /console/", http.HandlerFunc(serveConsoleAssets))
}

func serveConsoleAssets(w http.ResponseWriter, r *http.Request) {
	assets, err := fs.Sub(consoleFiles, "console")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "console_unavailable")
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
	if r.URL.Path == "/console/" {
		index, err := fs.ReadFile(assets, "index.html")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "console_unavailable")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, "index.html", time.Time{}, strings.NewReader(consoleIndex(string(index), version.Current().Version)))
		return
	}
	http.StripPrefix("/console/", http.FileServer(http.FS(assets))).ServeHTTP(w, r)
}

func consoleIndex(index, buildVersion string) string {
	label := ""
	if buildVersion != "" {
		label = " " + html.EscapeString(buildVersion)
	}
	return strings.Replace(index, "<!-- launchpad-build-version -->", label, 1)
}

func (auth *WorkOSAuthenticator) login(w http.ResponseWriter, r *http.Request) {
	provider := "authkit"
	result, err := auth.publicClient.GetAuthorizationURL(workos.AuthKitAuthorizationURLParams{
		RedirectURI: auth.config.RedirectURI,
		Provider:    &provider,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "authentication_unavailable")
		return
	}
	flow := authFlowState{State: result.State, CodeVerifier: result.CodeVerifier, ReturnTo: auth.loginReturnPath(r.URL.Query().Get("return_to")), IssuedAt: time.Now().UTC().Unix()}
	sealed, err := workos.Seal(flow, auth.config.CookiePassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "authentication_unavailable")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: workOSFlowCookie, Value: sealed, Path: "/auth/callback", MaxAge: 10 * 60,
		HttpOnly: true, Secure: auth.config.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, result.URL, http.StatusFound)
}

func (auth *WorkOSAuthenticator) callback(w http.ResponseWriter, r *http.Request) {
	auth.clearFlow(w)
	if r.URL.Query().Get("error") != "" {
		writeError(w, http.StatusUnauthorized, "authentication_failed")
		return
	}
	cookie, err := r.Cookie(workOSFlowCookie)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return
	}
	flow, err := workos.Unseal[authFlowState](cookie.Value, auth.config.CookiePassword)
	if err != nil || flow.State == "" || flow.CodeVerifier == "" || time.Since(time.Unix(flow.IssuedAt, 0)) > 10*time.Minute || time.Since(time.Unix(flow.IssuedAt, 0)) < -30*time.Second ||
		subtle.ConstantTimeCompare([]byte(flow.State), []byte(r.URL.Query().Get("state"))) != 1 {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		writeError(w, http.StatusUnauthorized, "authentication_required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	response, err := auth.client.AuthKitPKCECodeExchange(ctx, workos.AuthKitPKCECodeExchangeParams{Code: code, CodeVerifier: flow.CodeVerifier})
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "authentication_unavailable")
		return
	}
	if response == nil || response.AccessToken == "" || response.RefreshToken == "" || response.User == nil {
		writeError(w, http.StatusUnauthorized, "authentication_failed")
		return
	}
	sealedSession, err := workos.SealSessionFromAuthResponse(response.AccessToken, response.RefreshToken, response.User, response.Impersonator, auth.config.CookiePassword)
	if err != nil || len(sealedSession) > 3800 {
		writeError(w, http.StatusInternalServerError, "authentication_unavailable")
		return
	}
	csrfValue, err := randomToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "authentication_unavailable")
		return
	}
	http.SetCookie(w, auth.sessionCookie(sealedSession))
	http.SetCookie(w, &http.Cookie{
		Name: workOSCSRFCookie, Value: csrfValue, Path: "/", MaxAge: int(workOSSessionMaxAge.Seconds()),
		HttpOnly: false, Secure: auth.config.CookieSecure, SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, auth.config.BrowserOrigin+flow.ReturnTo, http.StatusSeeOther)
}

func (auth *WorkOSAuthenticator) logout(w http.ResponseWriter, r *http.Request) {
	redirectURI := auth.config.LogoutRedirectURI
	if cookie, err := r.Cookie(workOSSessionCookie); err == nil && cookie.Value != "" {
		logoutURL, err := workos.NewSession(auth.client, cookie.Value, auth.config.CookiePassword, workos.WithSessionIssuer(auth.config.Issuer)).GetLogoutURL(r.Context(), redirectURI)
		if err == nil && validWorkOSLogoutURL(logoutURL) {
			auth.finishLogout(w, r, logoutURL)
			return
		}
	}
	auth.finishLogout(w, r, redirectURI)
}

func (auth *WorkOSAuthenticator) finishLogout(w http.ResponseWriter, r *http.Request, redirectURI string) {
	auth.clearSession(w)
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		writeJSON(w, http.StatusOK, map[string]string{"redirect_url": redirectURI})
		return
	}
	http.Redirect(w, r, redirectURI, http.StatusSeeOther)
}

func (auth *WorkOSAuthenticator) loginReturnPath(candidate string) string {
	return safeLoginReturnPath(candidate)
}

// safeLoginReturnPath maps the caller-supplied return_to onto a fixed
// allow-list of internal destinations, so login can never redirect elsewhere.
func safeLoginReturnPath(candidate string) string {
	if candidate == "/auth/session" {
		return candidate
	}
	return "/console/"
}

func (auth *WorkOSAuthenticator) csrfProtection(next http.Handler) http.Handler {
	return browserCSRFProtection(auth.config.BrowserOrigin, next)
}

// browserCSRFProtection requires, for state-changing requests that carry the
// session cookie, a matching Origin and a double-submit CSRF token. Requests
// authenticated by an Authorization header are not cookie-borne and skip it
// (except logout, which always acts on the cookie).
func browserCSRFProtection(browserOrigin string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead ||
			(r.URL.Path != "/auth/logout" && strings.TrimSpace(r.Header.Get("Authorization")) != "") {
			next.ServeHTTP(w, r)
			return
		}
		if _, err := r.Cookie(workOSSessionCookie); err != nil {
			next.ServeHTTP(w, r)
			return
		}
		csrfCookie, err := r.Cookie(workOSCSRFCookie)
		requestToken := r.Header.Get("X-CSRF-Token")
		if r.Header.Get("Origin") != browserOrigin || err != nil || requestToken == "" ||
			subtle.ConstantTimeCompare([]byte(csrfCookie.Value), []byte(requestToken)) != 1 {
			writeError(w, http.StatusForbidden, "csrf_validation_failed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (auth *WorkOSAuthenticator) sessionCookie(value string) *http.Cookie {
	return &http.Cookie{
		Name: workOSSessionCookie, Value: value, Path: "/", MaxAge: int(workOSSessionMaxAge.Seconds()),
		HttpOnly: true, Secure: auth.config.CookieSecure, SameSite: http.SameSiteLaxMode,
	}
}

func (auth *WorkOSAuthenticator) clearFlow(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: workOSFlowCookie, Value: "", Path: "/auth/callback", MaxAge: -1, HttpOnly: true, Secure: auth.config.CookieSecure, SameSite: http.SameSiteLaxMode})
}

func (auth *WorkOSAuthenticator) clearSession(w http.ResponseWriter) {
	if w == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{Name: workOSSessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: auth.config.CookieSecure, SameSite: http.SameSiteLaxMode})
	http.SetCookie(w, &http.Cookie{Name: workOSCSRFCookie, Value: "", Path: "/", MaxAge: -1, Secure: auth.config.CookieSecure, SameSite: http.SameSiteStrictMode})
}

func randomToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func sameOrigin(origin, rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return false
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname())) {
		return false
	}
	return origin == parsed.Scheme+"://"+parsed.Host
}

func sameOriginURL(origin, rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return false
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname())) {
		return false
	}
	return origin == parsed.Scheme+"://"+parsed.Host
}

func validWorkOSLogoutURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Host == "api.workos.com" && parsed.User == nil && parsed.Fragment == ""
}

var _ Authenticator = (*WorkOSAuthenticator)(nil)
var _ ExternalAuthenticator = (*WorkOSAuthenticator)(nil)
var _ HTTPAuthenticator = (*WorkOSAuthenticator)(nil)
var _ ExternalHTTPAuthenticator = (*WorkOSAuthenticator)(nil)
