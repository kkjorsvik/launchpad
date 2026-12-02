package githubapp

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// None of these tests contact GitHub. Requests that the client addresses to
// https://api.github.com are rewritten by a transport to a local httptest
// server, and every credential is generated locally.

const (
	testAppID  = "12345"
	testCommit = "0123456789abcdef0123456789abcdef01234567"
)

var (
	keyOnce sync.Once
	keyVal  *rsa.PrivateKey
)

// testKey returns one process-wide RSA key so each test does not pay for key
// generation.
func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	keyOnce.Do(func() {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		keyVal = key
	})
	return keyVal
}

func writeKeyFile(t *testing.T, block *pem.Block) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func pkcs1Block(key *rsa.PrivateKey) *pem.Block {
	return &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}
}

type recordedRequest struct {
	Method      string
	Path        string // decoded
	EscapedPath string
	Query       string
	Auth        string
	Accept      string
	APIVersion  string
	ContentType string
	Host        string // host the client addressed before rewriting
	Body        []byte
}

// rewriteTransport sends every request to the local server and remembers the
// host the client really asked for, so tests can prove nothing else was contacted.
type rewriteTransport struct {
	target *url.URL
	base   http.RoundTripper
	mu     sync.Mutex
	hosts  []string
}

func (r *rewriteTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.hosts = append(r.hosts, request.URL.Scheme+"://"+request.URL.Host)
	r.mu.Unlock()
	clone := request.Clone(request.Context())
	clone.Header.Set("X-Original-Host", request.URL.Host)
	clone.URL.Scheme = r.target.Scheme
	clone.URL.Host = r.target.Host
	clone.Host = r.target.Host
	return r.base.RoundTrip(clone)
}

func (r *rewriteTransport) contacted() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.hosts...)
}

type fixture struct {
	t         *testing.T
	key       *rsa.PrivateKey
	keyPath   string
	client    *Client
	server    *httptest.Server
	transport *rewriteTransport
	release   chan struct{} // closed on cleanup so blocked handlers return

	mu       sync.Mutex
	routes   map[string]http.HandlerFunc
	requests []recordedRequest
	counts   map[string]int
	issued   []string // installation tokens handed out
	jwts     []string // app JWTs presented
	tokenTTL time.Duration
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, key: testKey(t), routes: map[string]http.HandlerFunc{}, counts: map[string]int{},
		release: make(chan struct{}), tokenTTL: time.Hour}
	f.keyPath = writeKeyFile(t, pkcs1Block(f.key))
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(func() {
		close(f.release)
		f.server.Close()
	})
	target, err := url.Parse(f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := New(testAppID, f.keyPath)
	if err != nil {
		t.Fatal(err)
	}
	f.transport = &rewriteTransport{target: target, base: http.DefaultTransport}
	client.http.Transport = f.transport
	f.client = client
	f.defaults()
	return f
}

func routeKey(method, path string) string { return method + " " + strings.ToLower(path) }

func (f *fixture) route(method, path string, handler http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[routeKey(method, path)] = handler
}

func (f *fixture) serve(w http.ResponseWriter, r *http.Request) {
	var body []byte
	if r.Body != nil {
		buffer := make([]byte, 0, 512)
		chunk := make([]byte, 512)
		for {
			n, err := r.Body.Read(chunk)
			buffer = append(buffer, chunk[:n]...)
			if err != nil {
				break
			}
		}
		body = buffer
	}
	recorded := recordedRequest{Method: r.Method, Path: r.URL.Path, EscapedPath: r.URL.EscapedPath(), Query: r.URL.RawQuery,
		Auth: r.Header.Get("Authorization"), Accept: r.Header.Get("Accept"), APIVersion: r.Header.Get("X-GitHub-Api-Version"),
		ContentType: r.Header.Get("Content-Type"), Host: r.Header.Get("X-Original-Host"), Body: body}
	key := routeKey(r.Method, r.URL.Path)
	f.mu.Lock()
	f.requests = append(f.requests, recorded)
	f.counts[key]++
	handler := f.routes[key]
	f.mu.Unlock()
	if recorded.Host != "api.github.com" {
		f.t.Errorf("client addressed unexpected host %q", recorded.Host)
	}
	if handler == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	handler(w, r)
}

func (f *fixture) count(method, path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts[routeKey(method, path)]
}

func (f *fixture) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fixture) all() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedRequest(nil), f.requests...)
}

func (f *fixture) setTokenTTL(ttl time.Duration) {
	f.mu.Lock()
	f.tokenTTL = ttl
	f.mu.Unlock()
}

func (f *fixture) issuedTokens() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.issued...)
}

func (f *fixture) seenJWTs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.jwts...)
}

func (f *fixture) isIssued(bearer string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, token := range f.issued {
		if bearer == "Bearer "+token {
			return true
		}
	}
	return false
}

// defaults registers a healthy GitHub: one installation for "Owner", a one-hour
// token, repository Owner/Repo with default branch "trunk", one commit, and a
// services/api directory.
func (f *fixture) defaults() {
	f.route(http.MethodGet, "/app/installations", func(w http.ResponseWriter, r *http.Request) {
		f.checkAppJWT(r)
		writeJSON(w, http.StatusOK, []map[string]any{{"id": 99, "account": map[string]string{"login": "Owner"}}})
	})
	f.route(http.MethodPost, "/app/installations/99/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		f.checkAppJWT(r)
		f.mu.Lock()
		token := fmt.Sprintf("ghs_issued_token_%d", len(f.issued)+1)
		f.issued = append(f.issued, token)
		expires := time.Now().Add(f.tokenTTL).UTC().Format(time.RFC3339)
		f.mu.Unlock()
		writeJSON(w, http.StatusCreated, map[string]string{"token": token, "expires_at": expires})
	})
	f.route(http.MethodGet, "/repos/owner/repo", func(w http.ResponseWriter, r *http.Request) {
		f.requireInstallationToken(r)
		writeJSON(w, http.StatusOK, map[string]any{"id": 4242, "full_name": "Owner/Repo", "default_branch": "trunk"})
	})
	f.route(http.MethodGet, "/repos/owner/repo/commits/"+testCommit, func(w http.ResponseWriter, r *http.Request) {
		f.requireInstallationToken(r)
		writeJSON(w, http.StatusOK, map[string]string{"sha": testCommit})
	})
	f.route(http.MethodGet, "/repos/owner/repo/contents/services/api", func(w http.ResponseWriter, r *http.Request) {
		f.requireInstallationToken(r)
		writeJSON(w, http.StatusOK, []map[string]string{{"type": "file", "name": "main.go"}})
	})
}

func (f *fixture) checkAppJWT(r *http.Request) {
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if bearer == r.Header.Get("Authorization") {
		f.t.Errorf("app request is missing a Bearer credential")
		return
	}
	f.mu.Lock()
	f.jwts = append(f.jwts, bearer)
	f.mu.Unlock()
	if err := checkJWT(bearer, &f.key.PublicKey, testAppID, time.Now()); err != nil {
		f.t.Errorf("invalid app JWT: %v", err)
	}
}

func (f *fixture) requireInstallationToken(r *http.Request) {
	if !f.isIssued(r.Header.Get("Authorization")) {
		f.t.Errorf("repository request to %s did not use an issued installation token", r.URL.Path)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// checkJWT validates structure, RS256 signature, issuer and the claim window.
func checkJWT(token string, public *rsa.PublicKey, appID string, now time.Time) error {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return fmt.Errorf("token has %d segments", len(parts))
	}
	var header struct{ Alg, Typ string }
	if err := decodeSegment(parts[0], &header); err != nil {
		return err
	}
	if header.Alg != "RS256" || header.Typ != "JWT" {
		return fmt.Errorf("unexpected header %+v", header)
	}
	var claims struct {
		Iat int64  `json:"iat"`
		Exp int64  `json:"exp"`
		Iss string `json:"iss"`
	}
	if err := decodeSegment(parts[1], &claims); err != nil {
		return err
	}
	if claims.Iss != appID {
		return fmt.Errorf("issuer %q", claims.Iss)
	}
	if claims.Iat > now.Unix() {
		return fmt.Errorf("iat %d is in the future", claims.Iat)
	}
	if claims.Exp <= now.Unix() {
		return fmt.Errorf("token already expired")
	}
	if claims.Exp-claims.Iat > 600 {
		return fmt.Errorf("lifetime %ds exceeds GitHub's 10 minute maximum", claims.Exp-claims.Iat)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return err
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	return rsa.VerifyPKCS1v15(public, crypto.SHA256, digest[:], signature)
}

func decodeSegment(segment string, target any) error {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}
