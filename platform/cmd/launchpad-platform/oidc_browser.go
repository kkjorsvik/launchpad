package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/auth/oidcclient"
)

// oidcBrowserEnv lists every variable that only makes sense with browser
// login. If any is set without LAUNCHPAD_OIDC_CLIENT_ID the process refuses to
// start: a half-configured login must fail closed, not silently fall back.
var oidcBrowserEnv = []string{
	"LAUNCHPAD_OIDC_CLIENT_SECRET", "LAUNCHPAD_OIDC_CLIENT_AUTH_METHOD", "LAUNCHPAD_OIDC_SCOPES",
	"LAUNCHPAD_OIDC_REDIRECT_URI", "LAUNCHPAD_OIDC_LOGOUT_REDIRECT_URI", "LAUNCHPAD_OIDC_AUTHORIZATION_URL",
	"LAUNCHPAD_OIDC_TOKEN_URL", "LAUNCHPAD_OIDC_END_SESSION_URL", "LAUNCHPAD_OIDC_EXTRA_ENDPOINT_HOSTS",
	"LAUNCHPAD_OIDC_SESSION_TTL", "LAUNCHPAD_SESSION_SECRET",
}

// configuredOIDCBrowser builds the generic OIDC browser-login authenticator from
// operator-controlled environment configuration, or returns nil when browser
// login is not configured. Provider endpoints come only from the configured
// issuer's discovery document (validated against an explicit endpoint policy)
// or from explicit operator-supplied URLs. Nothing is accepted from requests,
// users, or the database.
func configuredOIDCBrowser(ctx context.Context, bearer api.OIDCConfig, bearerAuth *api.OIDCAuthenticator, users api.IdentityResolver) (*api.OIDCBrowserAuthenticator, error) {
	clientID := strings.TrimSpace(os.Getenv("LAUNCHPAD_OIDC_CLIENT_ID"))
	if clientID == "" {
		for _, name := range oidcBrowserEnv {
			if strings.TrimSpace(os.Getenv(name)) != "" {
				return nil, fmt.Errorf("%s is set but LAUNCHPAD_OIDC_CLIENT_ID is not; configure the browser client or remove the variable", name)
			}
		}
		return nil, nil
	}
	cookieSecure, err := optionalBoolEnv("LAUNCHPAD_COOKIE_SECURE", false)
	if err != nil {
		return nil, err
	}
	browserOrigin, err := requiredEnv("LAUNCHPAD_BROWSER_ORIGIN")
	if err != nil {
		return nil, err
	}
	redirectURI, err := requiredEnv("LAUNCHPAD_OIDC_REDIRECT_URI")
	if err != nil {
		return nil, err
	}
	sessionSecret, err := requiredEnv("LAUNCHPAD_SESSION_SECRET")
	if err != nil {
		return nil, err
	}
	logoutRedirectURI := strings.TrimSpace(os.Getenv("LAUNCHPAD_OIDC_LOGOUT_REDIRECT_URI"))
	if logoutRedirectURI == "" {
		logoutRedirectURI = strings.TrimRight(browserOrigin, "/") + "/"
	}
	ttl := time.Duration(0)
	if raw := strings.TrimSpace(os.Getenv("LAUNCHPAD_OIDC_SESSION_TTL")); raw != "" {
		if ttl, err = time.ParseDuration(raw); err != nil {
			return nil, errors.New("LAUNCHPAD_OIDC_SESSION_TTL must be a duration such as 8h")
		}
	}
	scopes := strings.Fields(strings.ReplaceAll(os.Getenv("LAUNCHPAD_OIDC_SCOPES"), ",", " "))
	if len(scopes) == 0 {
		scopes = []string{"openid", "email"}
	}

	issuerURL, err := oidcclient.CheckScheme("LAUNCHPAD_OIDC_ISSUER", bearer.Issuer)
	if err != nil {
		return nil, err
	}
	policy := oidcclient.EndpointPolicy{IssuerHost: issuerURL.Host}
	for _, host := range strings.Split(os.Getenv("LAUNCHPAD_OIDC_EXTRA_ENDPOINT_HOSTS"), ",") {
		if host = strings.TrimSpace(host); host != "" {
			policy.ExtraHosts = append(policy.ExtraHosts, host)
		}
	}

	httpClient := oidcclient.NewHTTPClient()
	endpoints := oidcclient.Endpoints{
		Authorization: strings.TrimSpace(os.Getenv("LAUNCHPAD_OIDC_AUTHORIZATION_URL")),
		Token:         strings.TrimSpace(os.Getenv("LAUNCHPAD_OIDC_TOKEN_URL")),
		UserInfo:      bearer.UserInfoURL,
	}
	endSession := strings.TrimSpace(os.Getenv("LAUNCHPAD_OIDC_END_SESSION_URL"))
	requireIss := false
	var supportedAuthMethods []string
	switch {
	case endpoints.Authorization != "" && endpoints.Token != "":
		// Explicit endpoints: operator-trusted, scheme rules still apply (in
		// oidcclient.New). Discovery is not consulted.
	case endpoints.Authorization != "" || endpoints.Token != "":
		return nil, errors.New("LAUNCHPAD_OIDC_AUTHORIZATION_URL and LAUNCHPAD_OIDC_TOKEN_URL must be set together")
	default:
		discoveryCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		metadata, err := oidcclient.Discover(discoveryCtx, httpClient, bearer.Issuer, policy)
		if err != nil {
			return nil, fmt.Errorf("OIDC discovery for the configured issuer failed: %w", err)
		}
		// The ID-token keys and the access-token keys must be the same set the
		// operator configured; refuse a provider that advertises different ones.
		if metadata.JWKSURI != bearer.JWKSURL {
			return nil, errors.New("discovered jwks_uri differs from LAUNCHPAD_OIDC_JWKS_URL; fix the configuration so one key set is trusted")
		}
		endpoints.Authorization, endpoints.Token = metadata.AuthorizationEndpoint, metadata.TokenEndpoint
		if endSession == "" {
			endSession = metadata.EndSessionEndpoint
		}
		requireIss = metadata.AuthorizationResponseIssParam
		supportedAuthMethods = metadata.TokenEndpointAuthMethods
	}
	if endSession != "" {
		if _, err := oidcclient.CheckScheme("end session endpoint", endSession); err != nil {
			return nil, err
		}
	}

	method := strings.TrimSpace(os.Getenv("LAUNCHPAD_OIDC_CLIENT_AUTH_METHOD"))
	secret := os.Getenv("LAUNCHPAD_OIDC_CLIENT_SECRET")
	if method == "" && secret != "" {
		method = oidcclient.AuthMethodBasic
		if len(supportedAuthMethods) > 0 && !slices.Contains(supportedAuthMethods, method) && slices.Contains(supportedAuthMethods, oidcclient.AuthMethodPost) {
			method = oidcclient.AuthMethodPost
		}
	}
	if method != "" && len(supportedAuthMethods) > 0 && !slices.Contains(supportedAuthMethods, method) {
		return nil, fmt.Errorf("the provider does not advertise client authentication method %q", method)
	}

	client, err := oidcclient.New(oidcclient.Config{
		Issuer: bearer.Issuer, ClientID: clientID, ClientSecret: secret, AuthMethod: method, RedirectURI: redirectURI,
		Scopes: scopes, Endpoints: endpoints, RequireIssParam: requireIss, Keys: bearerAuth.KeyFunc(), HTTPClient: httpClient,
	})
	if err != nil {
		return nil, err
	}
	return api.NewOIDCBrowserAuthenticator(api.OIDCBrowserConfig{
		Client: client, Issuer: bearer.Issuer, ClientID: clientID, BrowserOrigin: browserOrigin, RedirectURI: redirectURI,
		LogoutRedirectURI: logoutRedirectURI, EndSessionURL: endSession, SessionSecret: sessionSecret, CookieSecure: cookieSecure,
		SessionTTL: ttl, Bearer: bearerAuth, Users: users,
	})
}
