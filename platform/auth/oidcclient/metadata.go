// Package oidcclient implements the relying-party side of OpenID Connect
// Authorization Code Flow with PKCE for Launchpad's browser console.
//
// It establishes an external identity (issuer + subject, and a verified email
// when the provider supplies one) and nothing else: it never grants Launchpad
// access, never keeps provider tokens, and has no dependency on Launchpad's
// authorization model. Only a single configured provider is supported.
package oidcclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Metadata is the subset of OpenID Provider metadata Launchpad uses.
type Metadata struct {
	Issuer                        string   `json:"issuer"`
	AuthorizationEndpoint         string   `json:"authorization_endpoint"`
	TokenEndpoint                 string   `json:"token_endpoint"`
	JWKSURI                       string   `json:"jwks_uri"`
	UserInfoEndpoint              string   `json:"userinfo_endpoint"`
	EndSessionEndpoint            string   `json:"end_session_endpoint"`
	ResponseTypesSupported        []string `json:"response_types_supported"`
	CodeChallengeMethodsSupported []string `json:"code_challenge_methods_supported"`
	TokenEndpointAuthMethods      []string `json:"token_endpoint_auth_methods_supported"`
	IDTokenSigningAlgsSupported   []string `json:"id_token_signing_alg_values_supported"`
	AuthorizationResponseIssParam bool     `json:"authorization_response_iss_parameter_supported"`
}

// EndpointPolicy is the explicit security policy applied to every endpoint URL
// learned from provider metadata or operator configuration. Only the operator
// controls it; nothing in it is reachable from a request.
type EndpointPolicy struct {
	// IssuerHost is the host[:port] of the configured issuer. Discovered
	// endpoints must live on it unless listed in ExtraHosts.
	IssuerHost string
	// ExtraHosts are additional host or host:port values the operator trusts
	// for discovered endpoints (providers that split hosts, e.g. a separate
	// token or userinfo host).
	ExtraHosts []string
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// CheckScheme enforces the transport rules shared by discovered and explicitly
// configured URLs: HTTPS (plain HTTP only to a loopback host, for local tests),
// no embedded credentials, no fragment.
func CheckScheme(name, raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" {
		return nil, fmt.Errorf("%s is not a valid absolute URL", name)
	}
	if parsed.User != nil || parsed.Fragment != "" {
		return nil, fmt.Errorf("%s must not contain credentials or a fragment", name)
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname())) {
		return nil, fmt.Errorf("%s must use https (plain http is allowed only for loopback hosts)", name)
	}
	return parsed, nil
}

// CheckDiscovered applies the scheme rules plus the same-host rule.
func (p EndpointPolicy) CheckDiscovered(name, raw string) error {
	parsed, err := CheckScheme(name, raw)
	if err != nil {
		return err
	}
	if strings.EqualFold(parsed.Host, p.IssuerHost) {
		return nil
	}
	for _, extra := range p.ExtraHosts {
		if strings.EqualFold(parsed.Host, extra) || strings.EqualFold(parsed.Hostname(), extra) {
			return nil
		}
	}
	return fmt.Errorf("%s host %q is not the issuer host and is not in the operator's allowed endpoint hosts", name, parsed.Host)
}

// NewHTTPClient returns a client for provider calls: bounded time, no
// redirects (a provider endpoint must not bounce credentials elsewhere).
func NewHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// ValidIssuer reports whether an issuer identifier is acceptable.
func ValidIssuer(issuer string) error {
	parsed, err := CheckScheme("issuer", issuer)
	if err != nil {
		return err
	}
	if parsed.RawQuery != "" {
		return errors.New("issuer must not contain a query")
	}
	return nil
}

// Discover fetches and validates the provider's metadata document. The
// document's "issuer" must equal the configured issuer exactly (OpenID
// Connect Discovery 1.0 section 4.3), which defeats mix-up and substitution.
func Discover(ctx context.Context, client *http.Client, issuer string, policy EndpointPolicy) (*Metadata, error) {
	if err := ValidIssuer(issuer); err != nil {
		return nil, err
	}
	if client == nil {
		client = NewHTTPClient()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, errors.New("build discovery request")
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetch discovery document: %w", ErrProviderUnavailable)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("discovery document returned status %d: %w", response.StatusCode, ErrProviderUnavailable)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20+1))
	if err != nil || len(body) > 1<<20 {
		return nil, errors.New("discovery document unreadable or too large")
	}
	var metadata Metadata
	if err := json.Unmarshal(body, &metadata); err != nil {
		return nil, errors.New("discovery document is not valid JSON")
	}
	if metadata.Issuer != issuer {
		return nil, fmt.Errorf("discovery issuer %q does not match the configured issuer", metadata.Issuer)
	}
	required := map[string]string{"authorization_endpoint": metadata.AuthorizationEndpoint, "token_endpoint": metadata.TokenEndpoint, "jwks_uri": metadata.JWKSURI}
	for name, value := range required {
		if err := policy.CheckDiscovered(name, value); err != nil {
			return nil, err
		}
	}
	for name, value := range map[string]string{"userinfo_endpoint": metadata.UserInfoEndpoint, "end_session_endpoint": metadata.EndSessionEndpoint} {
		if value == "" {
			continue
		}
		if err := policy.CheckDiscovered(name, value); err != nil {
			return nil, err
		}
	}
	// Capability checks. Absent lists are allowed (the spec supplies defaults),
	// but an explicit list that excludes what Launchpad requires is an error.
	if len(metadata.ResponseTypesSupported) > 0 && !slices.Contains(metadata.ResponseTypesSupported, "code") {
		return nil, errors.New("provider does not support the authorization code flow")
	}
	if len(metadata.CodeChallengeMethodsSupported) > 0 && !slices.Contains(metadata.CodeChallengeMethodsSupported, "S256") {
		return nil, errors.New("provider does not support PKCE S256")
	}
	return &metadata, nil
}
