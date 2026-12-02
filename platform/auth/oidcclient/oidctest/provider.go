// Package oidctest is a deterministic in-process OpenID Provider for tests. It
// is a MOCK: it implements just enough of discovery, authorization, token,
// JWKS and UserInfo to exercise Launchpad's relying-party code with freshly
// generated signing keys and no network. Passing against it demonstrates
// protocol-handling logic, not interoperability with a real provider.
package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	ClientID     = "launchpad-console"
	ClientSecret = "test-client-secret-not-a-real-credential"
)

type codeEntry struct {
	nonce, challenge, redirectURI, clientID string
	used                                    bool
}

// Provider is a fake OpenID Provider. Fields marked "knob" are changed by tests
// to produce faulty or hostile behavior.
type Provider struct {
	Server *httptest.Server
	Key    *rsa.PrivateKey
	KID    string

	// Behavior of the next logins.
	Subject       string
	Email         string
	EmailVerified any    // bool, string, or nil to omit
	AuthMethod    string // expected token endpoint client auth: basic, post, none
	IssParam      bool   // include RFC 9207 iss in authorization responses

	// Knobs.
	Mutate         func(claims jwt.MapClaims) // alter ID token claims before signing
	SignWith       *rsa.PrivateKey            // sign with a different key (forgery)
	Discovery      func(doc map[string]any)   // alter the discovery document
	TokenStatus    int                        // force the token endpoint status
	TokenType      string                     // default "Bearer"
	OmitIDToken    bool
	AtHash         string                // if set, included as at_hash
	AtHashAuto     bool                  // compute a correct at_hash from the issued access token
	UserInfoClaims func() map[string]any // nil => 404
	Now            func() time.Time

	mu            sync.Mutex
	codes         map[string]*codeEntry
	TokenRequests []url.Values
	AuthHeaders   []string
	UserInfoCalls int
	LastAccess    string
	LastIDToken   string
}

func New(t testing.TB) *Provider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{Key: key, KID: "test-key", Subject: "idp-subject-1", Email: "admin@example.com", EmailVerified: true,
		AuthMethod: "basic", TokenType: "Bearer", Now: time.Now, codes: map[string]*codeEntry{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("/jwks", p.jwks)
	mux.HandleFunc("/token", p.token)
	mux.HandleFunc("/userinfo", p.userinfo)
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Server.Close)
	return p
}

func (p *Provider) Issuer() string        { return p.Server.URL }
func (p *Provider) JWKSURL() string       { return p.Server.URL + "/jwks" }
func (p *Provider) AuthorizeURL() string  { return p.Server.URL + "/authorize" }
func (p *Provider) TokenURL() string      { return p.Server.URL + "/token" }
func (p *Provider) UserInfoURL() string   { return p.Server.URL + "/userinfo" }
func (p *Provider) EndSessionURL() string { return p.Server.URL + "/logout" }

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (p *Provider) discovery(w http.ResponseWriter, _ *http.Request) {
	doc := map[string]any{
		"issuer": p.Issuer(), "authorization_endpoint": p.AuthorizeURL(), "token_endpoint": p.TokenURL(),
		"jwks_uri": p.JWKSURL(), "userinfo_endpoint": p.UserInfoURL(), "end_session_endpoint": p.EndSessionURL(),
		"response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"client_secret_basic", "client_secret_post"},
		"id_token_signing_alg_values_supported":          []string{"RS256"},
		"authorization_response_iss_parameter_supported": p.IssParam,
	}
	if p.Discovery != nil {
		p.Discovery(doc)
	}
	_ = json.NewEncoder(w).Encode(doc)
}

func (p *Provider) jwks(w http.ResponseWriter, _ *http.Request) {
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": p.KID,
		"n": b64(p.Key.N.Bytes()), "e": b64(big.NewInt(int64(p.Key.E)).Bytes()),
	}}})
}

// Authorize simulates the user authenticating and consenting at the provider:
// it validates the authorization request exactly as a conforming provider
// would and returns the query parameters the browser would carry back to the
// relying party's redirect URI.
func (p *Provider) Authorize(authorizationURL string) (url.Values, error) {
	target, err := url.Parse(authorizationURL)
	if err != nil || !strings.HasPrefix(authorizationURL, p.AuthorizeURL()+"?") {
		return nil, errors.New("not this provider's authorization URL")
	}
	q := target.Query()
	switch {
	case q.Get("response_type") != "code":
		return nil, errors.New("response_type must be code")
	case q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "":
		return nil, errors.New("PKCE S256 required")
	case q.Get("state") == "" || q.Get("nonce") == "":
		return nil, errors.New("state and nonce required")
	case !containsToken(q.Get("scope"), "openid"):
		return nil, errors.New("openid scope required")
	case q.Get("client_id") != ClientID || q.Get("redirect_uri") == "":
		return nil, errors.New("unknown client or missing redirect_uri")
	}
	code, err := random()
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.codes[code] = &codeEntry{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirectURI: q.Get("redirect_uri"), clientID: q.Get("client_id")}
	p.mu.Unlock()
	out := url.Values{"code": {code}, "state": {q.Get("state")}}
	if p.IssParam {
		out.Set("iss", p.Issuer())
	}
	return out, nil
}

func containsToken(list, want string) bool {
	for _, item := range strings.Fields(list) {
		if item == want {
			return true
		}
	}
	return false
}

func random() (string, error) {
	buffer := make([]byte, 24)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return b64(buffer), nil
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	if p.TokenStatus != 0 {
		http.Error(w, `{"error":"server_error"}`, p.TokenStatus)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, `{"error":"invalid_request"}`, http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	p.TokenRequests = append(p.TokenRequests, r.PostForm)
	p.AuthHeaders = append(p.AuthHeaders, r.Header.Get("Authorization"))
	p.mu.Unlock()
	if !p.clientAuthenticated(r) {
		http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
		return
	}
	p.mu.Lock()
	entry := p.codes[r.PostForm.Get("code")]
	replayed := entry != nil && entry.used
	if entry != nil {
		entry.used = true
	}
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	switch {
	case r.PostForm.Get("grant_type") != "authorization_code", entry == nil, replayed,
		entry.redirectURI != r.PostForm.Get("redirect_uri"),
		entry.challenge != b64(sum[:]):
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	access, _ := random()
	p.mu.Lock()
	p.LastAccess = access
	p.mu.Unlock()
	response := map[string]any{"access_token": access, "token_type": p.TokenType, "expires_in": 300}
	if p.AtHashAuto {
		digest := sha256.Sum256([]byte(access))
		p.AtHash = b64(digest[:16])
	}
	if !p.OmitIDToken {
		idToken := p.SignIDToken(entry.nonce)
		p.mu.Lock()
		p.LastIDToken = idToken
		p.mu.Unlock()
		response["id_token"] = idToken
	}
	_ = json.NewEncoder(w).Encode(response)
}

func (p *Provider) clientAuthenticated(r *http.Request) bool {
	switch p.AuthMethod {
	case "basic":
		id, secret, ok := r.BasicAuth()
		return ok && id == ClientID && secret == ClientSecret && r.PostForm.Get("client_secret") == ""
	case "post":
		return r.PostForm.Get("client_id") == ClientID && r.PostForm.Get("client_secret") == ClientSecret && r.Header.Get("Authorization") == ""
	case "none":
		return r.PostForm.Get("client_id") == ClientID && r.PostForm.Get("client_secret") == "" && r.Header.Get("Authorization") == ""
	}
	return false
}

// IDTokenClaims returns the claims of a well-formed ID token for the nonce.
func (p *Provider) IDTokenClaims(nonce string) jwt.MapClaims {
	now := p.Now()
	claims := jwt.MapClaims{
		"iss": p.Issuer(), "sub": p.Subject, "aud": ClientID, "exp": now.Add(5 * time.Minute).Unix(),
		"iat": now.Unix(), "nonce": nonce,
	}
	if p.Email != "" {
		claims["email"] = p.Email
		if p.EmailVerified != nil {
			claims["email_verified"] = p.EmailVerified
		}
	}
	if p.AtHash != "" {
		claims["at_hash"] = p.AtHash
	}
	return claims
}

func (p *Provider) SignIDToken(nonce string) string {
	claims := p.IDTokenClaims(nonce)
	if p.Mutate != nil {
		p.Mutate(claims)
	}
	return p.Sign(claims, jwt.SigningMethodRS256, nil)
}

// Sign signs arbitrary claims with the provider's (or the forging) key.
func (p *Provider) Sign(claims jwt.MapClaims, method jwt.SigningMethod, header map[string]any) string {
	token := jwt.NewWithClaims(method, claims)
	token.Header["kid"] = p.KID
	for key, value := range header {
		token.Header[key] = value
	}
	key := p.Key
	if p.SignWith != nil {
		key = p.SignWith
	}
	signed, err := token.SignedString(key)
	if err != nil {
		panic(fmt.Sprintf("oidctest: sign: %v", err))
	}
	return signed
}

// AccessToken mints an RFC 9068-style access token for the bearer API tests.
func (p *Provider) AccessToken(subject, audience string) string {
	now := p.Now()
	return p.Sign(jwt.MapClaims{"iss": p.Issuer(), "sub": subject, "aud": audience, "exp": now.Add(5 * time.Minute).Unix(), "iat": now.Unix()},
		jwt.SigningMethodRS256, map[string]any{"typ": "at+jwt"})
}

func (p *Provider) userinfo(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.UserInfoCalls++
	access := p.LastAccess
	p.mu.Unlock()
	if p.UserInfoClaims == nil || r.Header.Get("Authorization") != "Bearer "+access {
		http.Error(w, "unavailable", http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(p.UserInfoClaims())
}
