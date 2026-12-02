package githubapp

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

const repoURL = "https://github.com/Owner/Repo"

func TestParseRepositoryURL(t *testing.T) {
	valid := []struct{ in, owner, repo string }{
		{"https://github.com/owner/repo", "owner", "repo"},
		{"https://github.com/Owner/Repo.git", "Owner", "Repo"},
		{"https://github.com/owner/repo/", "owner", "repo"},
		{"  https://github.com/owner/repo  ", "owner", "repo"},
		{"HTTPS://GITHUB.COM/owner/repo", "owner", "repo"},
		{"https://github.com:443/owner/repo", "owner", "repo"},
		{"https://github.com/my-org/my.repo_1", "my-org", "my.repo_1"},
		// Accepted today: leading slashes are trimmed, so the path is still owner/repo.
		{"https://github.com//owner/repo", "owner", "repo"},
	}
	for _, test := range valid {
		owner, repo, err := parseRepositoryURL(test.in)
		if err != nil || owner != test.owner || repo != test.repo {
			t.Errorf("parseRepositoryURL(%q) = %q, %q, %v; want %q, %q", test.in, owner, repo, err, test.owner, test.repo)
		}
	}
	invalid := []string{
		"", "   ", "owner/repo", "github.com/owner/repo",
		"http://github.com/owner/repo",
		"ssh://github.com/owner/repo",
		"git@github.com:owner/repo.git",
		"file:///owner/repo",
		"//github.com/owner/repo",
		"https://gitlab.com/owner/repo",
		"https://www.github.com/owner/repo",
		"https://github.com.evil.example/owner/repo",
		"https://evil.example/github.com/owner/repo",
		"https://github.com@evil.example/owner/repo",
		"https://user:pass@github.com/owner/repo",
		"https://github.com:8443/owner/repo",
		"https://github.com:80/owner/repo",
		"https://github.com/owner/repo?ref=main",
		"https://github.com/owner/repo#readme",
		"https://github.com",
		"https://github.com/",
		"https://github.com/owner",
		"https://github.com/owner/repo/extra",
		"https://github.com/owner/repo/tree/main",
		"https://github.com/owner/.git",
		"https://github.com/owner/re%2Fpo",
		"https://github.com/owner/re%25po",
		"https://github.com/owner/re\\po",
		"https://github.com/ow\\ner/repo",
		"https://github.com/owner/repo\x00",
		"https://git​hub.com/owner/repo",
		"%zz",
	}
	for _, in := range invalid {
		if _, _, err := parseRepositoryURL(in); !errors.Is(err, sourcecontrol.ErrUnsupportedRepository) {
			t.Errorf("parseRepositoryURL(%q) error = %v, want ErrUnsupportedRepository", in, err)
		}
	}
}

// Dot segments must never reach the GitHub API path.
func TestParseRepositoryURLRejectsDotSegments(t *testing.T) {
	for _, in := range []string{
		"https://github.com/./repo", "https://github.com/../repo", "https://github.com/%2e%2e/repo",
		"https://github.com/owner/.", "https://github.com/owner/..",
	} {
		if _, _, err := parseRepositoryURL(in); !errors.Is(err, sourcecontrol.ErrUnsupportedRepository) {
			t.Errorf("parseRepositoryURL(%q) error = %v, want ErrUnsupportedRepository", in, err)
		}
	}
}

func TestUnsupportedRepositoriesNeverReachTheNetwork(t *testing.T) {
	f := newFixture(t)
	for _, in := range []string{"https://gitlab.com/o/r", "http://github.com/o/r", "https://github.com/o", "https://github.com/../r"} {
		if _, err := f.client.VerifyRepository(context.Background(), in, "."); !errors.Is(err, sourcecontrol.ErrUnsupportedRepository) {
			t.Errorf("VerifyRepository(%q) = %v", in, err)
		}
		if err := f.client.VerifyCommit(context.Background(), in, testCommit); !errors.Is(err, sourcecontrol.ErrUnsupportedRepository) {
			t.Errorf("VerifyCommit(%q) = %v", in, err)
		}
	}
	if got := f.total(); got != 0 {
		t.Fatalf("unsupported repositories produced %d HTTP requests", got)
	}
}

func TestNewConfiguration(t *testing.T) {
	key := testKey(t)
	good := writeKeyFile(t, pkcs1Block(key))

	for _, test := range []struct{ name, appID, path string }{
		{"empty app id", "", good},
		{"blank app id", "   ", good},
		{"empty path", "1", ""},
		{"blank path", "1", "  "},
	} {
		if _, err := New(test.appID, test.path); !errors.Is(err, sourcecontrol.ErrNotConfigured) {
			t.Errorf("%s: error = %v, want ErrNotConfigured", test.name, err)
		}
	}

	missing := filepath.Join(t.TempDir(), "secret-location", "missing.pem")
	notPEM := filepath.Join(t.TempDir(), "plain.pem")
	if err := os.WriteFile(notPEM, []byte("not pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	garbage := writeKeyFile(t, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("garbage")})
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatal(err)
	}
	notRSA := writeKeyFile(t, &pem.Block{Type: "PRIVATE KEY", Bytes: ecDER})
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	tooSmall := writeKeyFile(t, pkcs1Block(small))
	for name, path := range map[string]string{"missing": missing, "not pem": notPEM, "garbage": garbage, "not rsa": notRSA, "too small": tooSmall} {
		client, err := New("1", path)
		if err == nil || client != nil {
			t.Errorf("%s: New accepted an unusable key", name)
			continue
		}
		if strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "secret-location") {
			t.Errorf("%s: error exposes the key path: %v", name, err)
		}
	}

	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"pkcs1": good,
		"pkcs8": writeKeyFile(t, &pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER}),
	} {
		client, err := New("1", path)
		if err != nil || client == nil {
			t.Errorf("%s: New() = %v", name, err)
		}
	}
	if client, _ := New("  42  ", good); client == nil || client.appID != "42" {
		t.Errorf("app ID was not trimmed")
	}
}

func TestClientHTTPSettings(t *testing.T) {
	client, err := New("1", writeKeyFile(t, pkcs1Block(testKey(t))))
	if err != nil {
		t.Fatal(err)
	}
	if client.http.Timeout <= 0 || client.http.Timeout > 30*time.Second {
		t.Errorf("client timeout = %v, want a bounded value", client.http.Timeout)
	}
	if client.http.CheckRedirect == nil {
		t.Fatal("redirect policy is not restricted")
	}
}

func TestAppJWT(t *testing.T) {
	f := newFixture(t)
	before := time.Now()
	token, err := f.client.appJWT()
	if err != nil {
		t.Fatal(err)
	}
	if err := checkJWT(token, &f.key.PublicKey, testAppID, time.Now()); err != nil {
		t.Fatal(err)
	}
	var claims struct{ Iat, Exp int64 }
	if err := decodeSegment(strings.Split(token, ".")[1], &claims); err != nil {
		t.Fatal(err)
	}
	// iat is backdated for clock skew; the lifetime stays under GitHub's 10 minute cap.
	if claims.Iat > before.Unix() || claims.Iat < before.Unix()-120 {
		t.Errorf("iat = %d, want shortly before %d", claims.Iat, before.Unix())
	}
	if claims.Exp-claims.Iat != 600 {
		t.Errorf("lifetime = %d seconds, want 600 (iat is backdated 60s, exp is +540s)", claims.Exp-claims.Iat)
	}
	if claims.Exp <= time.Now().Unix() {
		t.Errorf("token is already expired")
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkJWT(token, &other.PublicKey, testAppID, time.Now()); err == nil {
		t.Error("JWT verified under an unrelated public key")
	}
	if err := checkJWT(token, &f.key.PublicKey, testAppID, time.Now().Add(11*time.Minute)); err == nil {
		t.Error("JWT should be expired after 11 minutes")
	}
}

func TestVerifyRepository(t *testing.T) {
	f := newFixture(t)
	before := time.Now()
	got, err := f.client.VerifyRepository(context.Background(), repoURL, ".")
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != "github" || got.ExternalID != "4242" || got.DefaultBranch != "trunk" {
		t.Errorf("verification = %+v", got)
	}
	if got.VerifiedAt.Before(before.Add(-time.Second)) || got.VerifiedAt.After(time.Now().Add(time.Second)) || got.VerifiedAt.Location() != time.UTC {
		t.Errorf("VerifiedAt = %v", got.VerifiedAt)
	}
	// No directory check for the repository root.
	if n := f.count(http.MethodGet, "/repos/owner/repo/contents/services/api"); n != 0 {
		t.Errorf("unexpected directory request")
	}
	for _, source := range []string{"", "  ", "."} {
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, source); err != nil {
			t.Errorf("source %q: %v", source, err)
		}
	}
}

func TestRequestShape(t *testing.T) {
	f := newFixture(t)
	if _, err := f.client.VerifyRepository(context.Background(), repoURL, "services/api"); err != nil {
		t.Fatal(err)
	}
	var sawInstallations, sawToken, sawRepo, sawContents bool
	for _, r := range f.all() {
		if r.Accept != "application/vnd.github+json" || r.APIVersion == "" {
			t.Errorf("%s %s missing GitHub headers: %+v", r.Method, r.Path, r)
		}
		switch {
		case r.Path == "/app/installations":
			sawInstallations = true
			if r.Query != "per_page=100&page=1" || r.Method != http.MethodGet || r.ContentType != "" {
				t.Errorf("installations request = %+v", r)
			}
		case strings.HasSuffix(r.Path, "/access_tokens"):
			sawToken = true
			if r.Method != http.MethodPost || r.ContentType != "application/json" {
				t.Errorf("token request = %+v", r)
			}
			var body struct {
				Repositories []string          `json:"repositories"`
				Permissions  map[string]string `json:"permissions"`
			}
			if err := json.Unmarshal(r.Body, &body); err != nil {
				t.Fatal(err)
			}
			if len(body.Repositories) != 1 || body.Repositories[0] != "Repo" {
				t.Errorf("token is not scoped to the single repository: %v", body.Repositories)
			}
			if len(body.Permissions) != 2 || body.Permissions["metadata"] != "read" || body.Permissions["contents"] != "read" {
				t.Errorf("token permissions = %v, want read-only metadata and contents", body.Permissions)
			}
		case r.Path == "/repos/Owner/Repo":
			sawRepo = true
		case r.Path == "/repos/Owner/Repo/contents/services/api":
			sawContents = true
			if r.Query != "ref=trunk" {
				t.Errorf("contents ref query = %q, want the verified default branch", r.Query)
			}
		}
		if !strings.HasPrefix(r.Auth, "Bearer ") {
			t.Errorf("%s has no bearer credential", r.Path)
		}
	}
	if !sawInstallations || !sawToken || !sawRepo || !sawContents {
		t.Errorf("incomplete request sequence: %+v", f.all())
	}
}

func TestVerifyRepositoryDefaultBranchAndIdentityValidation(t *testing.T) {
	for name, body := range map[string]string{
		"zero id":         `{"id":0,"full_name":"Owner/Repo","default_branch":"main"}`,
		"negative id":     `{"id":-5,"full_name":"Owner/Repo","default_branch":"main"}`,
		"missing id":      `{"full_name":"Owner/Repo","default_branch":"main"}`,
		"empty branch":    `{"id":1,"full_name":"Owner/Repo","default_branch":""}`,
		"missing branch":  `{"id":1,"full_name":"Owner/Repo"}`,
		"other full name": `{"id":1,"full_name":"Owner/Other","default_branch":"main"}`,
		"other owner":     `{"id":1,"full_name":"Intruder/Repo","default_branch":"main"}`,
		"no full name":    `{"id":1,"default_branch":"main"}`,
	} {
		f := newFixture(t)
		f.route(http.MethodGet, "/repos/owner/repo", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		})
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
			t.Errorf("%s: error = %v, want ErrProviderUnavailable", name, err)
		}
	}
	// Name comparison is case-insensitive because GitHub names are.
	f := newFixture(t)
	got, err := f.client.VerifyRepository(context.Background(), "https://github.com/OWNER/repo.git", ".")
	if err != nil || got.ExternalID != "4242" {
		t.Errorf("case-insensitive match failed: %+v, %v", got, err)
	}
}

func TestVerifySourceDirectory(t *testing.T) {
	// GitHub documents that a directory is returned as a JSON array of entries.
	// The pre-existing implementation decoded the response into an object and
	// therefore rejected every real directory; see TestSourceDirectoryAcceptsDirectoryListing.
	ok := func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, []map[string]string{{"type": "file", "name": "x"}})
	}
	for name, test := range map[string]struct {
		handler http.HandlerFunc
		want    error
	}{
		"directory listing":   {ok, nil},
		"empty listing":       {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, []string{}) }, nil},
		"explicit dir object": {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"type": "dir"}) }, nil},
		"file":                {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"type": "file"}) }, sourcecontrol.ErrSourcePathUnavailable},
		"symlink":             {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"type": "symlink"}) }, sourcecontrol.ErrSourcePathUnavailable},
		"submodule": {func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, 200, map[string]string{"type": "submodule"})
		}, sourcecontrol.ErrSourcePathUnavailable},
		"missing type": {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{}) }, sourcecontrol.ErrSourcePathUnavailable},
		"not found": {func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, 404, map[string]string{"message": "Not Found"})
		}, sourcecontrol.ErrSourcePathUnavailable},
		"forbidden":    {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 403, map[string]string{"message": "no"}) }, sourcecontrol.ErrSourcePathUnavailable},
		"server error": {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 500, map[string]string{}) }, sourcecontrol.ErrProviderUnavailable},
		"malformed":    {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{")) }, sourcecontrol.ErrProviderUnavailable},
		"scalar":       {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("42")) }, sourcecontrol.ErrProviderUnavailable},
		"null":         {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("null")) }, sourcecontrol.ErrSourcePathUnavailable},
		"empty body":   {func(w http.ResponseWriter, _ *http.Request) {}, sourcecontrol.ErrProviderUnavailable},
		"rate limited (403)": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			writeJSON(w, 403, map[string]string{"message": "API rate limit exceeded"})
		}, sourcecontrol.ErrProviderUnavailable},
	} {
		f := newFixture(t)
		f.route(http.MethodGet, "/repos/owner/repo/contents/services/api", test.handler)
		_, err := f.client.VerifyRepository(context.Background(), repoURL, "services/api")
		if test.want == nil && err != nil || test.want != nil && !errors.Is(err, test.want) {
			t.Errorf("%s: error = %v, want %v", name, err, test.want)
		}
	}
}

func TestSourceDirectoryAcceptsDirectoryListing(t *testing.T) {
	f := newFixture(t) // default route returns an array, as GitHub does for directories
	if _, err := f.client.VerifyRepository(context.Background(), repoURL, "services/api"); err != nil {
		t.Fatalf("a real directory listing was rejected: %v", err)
	}
}

func TestSourcePathValidationAndEscaping(t *testing.T) {
	f := newFixture(t)
	for _, path := range []string{"..", "../x", "a/../b", "a/./b", "./a", "a//b", "a/", "/a", "a/.."} {
		before := f.total()
		_, err := f.client.VerifyRepository(context.Background(), repoURL, path)
		if !errors.Is(err, sourcecontrol.ErrSourcePathUnavailable) {
			t.Errorf("path %q: error = %v, want ErrSourcePathUnavailable", path, err)
		}
		// Only the repository lookup may have happened; never a contents request.
		for _, r := range f.all()[before:] {
			if strings.Contains(r.Path, "/contents") {
				t.Errorf("path %q reached the contents API as %s", path, r.EscapedPath)
			}
		}
	}
	// Characters with meaning in URLs stay inside a single path segment.
	f.route(http.MethodGet, "/repos/owner/repo/contents/odd dir/q?x#y%z", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, []string{})
	})
	if _, err := f.client.VerifyRepository(context.Background(), repoURL, "odd dir/q?x#y%z"); err != nil {
		t.Fatalf("special characters: %v", err)
	}
	last := f.all()[f.total()-1]
	if last.EscapedPath != "/repos/Owner/Repo/contents/odd%20dir/q%3Fx%23y%25z" || last.Query != "ref=trunk" {
		t.Errorf("request = %+v", last)
	}
}

func TestVerifyCommit(t *testing.T) {
	f := newFixture(t)
	if err := f.client.VerifyCommit(context.Background(), repoURL, testCommit); err != nil {
		t.Fatal(err)
	}
	// The returned SHA is compared case-insensitively.
	upper := strings.ToUpper(testCommit)
	f.route(http.MethodGet, "/repos/owner/repo/commits/"+upper, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]string{"sha": testCommit})
	})
	if err := f.client.VerifyCommit(context.Background(), repoURL, upper); err != nil {
		t.Errorf("uppercase commit: %v", err)
	}
}

// Full revision validation: the adapter accepts only the exact full SHA GitHub
// reports, so abbreviations, branch names and tags that GitHub would resolve are
// not enough.
func TestVerifyCommitRequiresTheFullRevision(t *testing.T) {
	for name, requested := range map[string]string{
		"abbreviated": testCommit[:7],
		"branch name": "main",
		"tag name":    "v1.0.0",
		"HEAD":        "HEAD",
		"other sha":   strings.Repeat("a", 40),
	} {
		f := newFixture(t)
		f.route(http.MethodGet, "/repos/owner/repo/commits/"+requested, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, 200, map[string]string{"sha": testCommit}) // GitHub resolves it to a full SHA
		})
		if err := f.client.VerifyCommit(context.Background(), repoURL, requested); !errors.Is(err, sourcecontrol.ErrCommitUnavailable) {
			t.Errorf("%s: error = %v, want ErrCommitUnavailable", name, err)
		}
	}
}

func TestVerifyCommitProviderResponses(t *testing.T) {
	for name, test := range map[string]struct {
		handler http.HandlerFunc
		want    error
	}{
		"not found":     {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 404, map[string]string{}) }, sourcecontrol.ErrCommitUnavailable},
		"forbidden":     {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 403, map[string]string{}) }, sourcecontrol.ErrCommitUnavailable},
		"conflict":      {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 409, map[string]string{}) }, sourcecontrol.ErrProviderUnavailable},
		"unprocessable": {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 422, map[string]string{}) }, sourcecontrol.ErrProviderUnavailable},
		"server":        {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 502, map[string]string{}) }, sourcecontrol.ErrProviderUnavailable},
		"no sha":        {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{}) }, sourcecontrol.ErrCommitUnavailable},
		"list":          {func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, []string{}) }, sourcecontrol.ErrProviderUnavailable},
		"bad json":      {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }, sourcecontrol.ErrProviderUnavailable},
		"rate limit": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "60")
			writeJSON(w, 403, map[string]string{"message": "secondary rate limit"})
		}, sourcecontrol.ErrProviderUnavailable},
	} {
		f := newFixture(t)
		f.route(http.MethodGet, "/repos/owner/repo/commits/"+testCommit, test.handler)
		if err := f.client.VerifyCommit(context.Background(), repoURL, testCommit); !errors.Is(err, test.want) {
			t.Errorf("%s: error = %v, want %v", name, err, test.want)
		}
	}
	// An empty or path-like revision cannot select a different API route.
	f := newFixture(t)
	for _, commit := range []string{"", "../../../app", testCommit + "/../x", "a/b"} {
		err := f.client.VerifyCommit(context.Background(), repoURL, commit)
		if err == nil {
			t.Errorf("commit %q verified", commit)
		}
	}
	for _, r := range f.all() {
		if strings.HasPrefix(r.Path, "/app/") && r.Path != "/app/installations" && !strings.HasSuffix(r.Path, "/access_tokens") {
			t.Errorf("revision escaped into %s", r.EscapedPath)
		}
		if strings.HasPrefix(r.Path, "/repos") && !strings.HasPrefix(r.EscapedPath, "/repos/Owner/Repo/commits") {
			t.Errorf("revision escaped into %s", r.EscapedPath)
		}
	}
}

func TestRepositoryAccessFailures(t *testing.T) {
	for name, test := range map[string]struct {
		status int
		want   error
	}{
		"not found": {404, sourcecontrol.ErrRepositoryUnavailable},
		"forbidden": {403, sourcecontrol.ErrRepositoryUnavailable},
		"401":       {401, sourcecontrol.ErrProviderUnavailable},
		"429":       {429, sourcecontrol.ErrProviderUnavailable},
		"500":       {500, sourcecontrol.ErrProviderUnavailable},
		"503":       {503, sourcecontrol.ErrProviderUnavailable},
		"418":       {418, sourcecontrol.ErrProviderUnavailable},
		"301":       {301, sourcecontrol.ErrProviderUnavailable},
		"304":       {304, sourcecontrol.ErrProviderUnavailable},
	} {
		f := newFixture(t)
		status := test.status
		f.route(http.MethodGet, "/repos/owner/repo", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, status, map[string]string{"message": "nope"})
		})
		want := test.want
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, want) {
			t.Errorf("%s: error = %v, want %v", name, err, want)
		}
	}
}

// A rate-limited 403 is a transient provider condition. Reporting it as
// "repository unavailable" would tell users their repository is inaccessible.
func TestRateLimitIsNotReportedAsMissingRepository(t *testing.T) {
	cases := map[string]func(http.Header){
		"primary limit exhausted": func(h http.Header) { h.Set("X-RateLimit-Remaining", "0"); h.Set("X-RateLimit-Reset", "1999999999") },
		"secondary limit":         func(h http.Header) { h.Set("Retry-After", "30") },
	}
	for name, mark := range cases {
		f := newFixture(t)
		f.route(http.MethodGet, "/repos/owner/repo", func(w http.ResponseWriter, _ *http.Request) {
			mark(w.Header())
			writeJSON(w, http.StatusForbidden, map[string]string{"message": "API rate limit exceeded"})
		})
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
			t.Errorf("%s: error = %v, want ErrProviderUnavailable", name, err)
		}
	}
	// An ordinary 403 (installation lacks access) keeps its meaning.
	f := newFixture(t)
	f.route(http.MethodGet, "/repos/owner/repo", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "4999")
		writeJSON(w, http.StatusForbidden, map[string]string{"message": "Resource not accessible by integration"})
	})
	if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, sourcecontrol.ErrRepositoryUnavailable) {
		t.Errorf("ordinary 403: error = %v, want ErrRepositoryUnavailable", err)
	}
}

func TestOwnerWithoutInstallation(t *testing.T) {
	f := newFixture(t)
	f.route(http.MethodGet, "/app/installations", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, []map[string]any{{"id": 7, "account": map[string]string{"login": "someone-else"}}})
	})
	if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, sourcecontrol.ErrRepositoryUnavailable) {
		t.Errorf("error = %v, want ErrRepositoryUnavailable", err)
	}
	if f.count(http.MethodPost, "/app/installations/7/access_tokens") != 0 {
		t.Error("a token was requested for an unrelated installation")
	}
	f.route(http.MethodGet, "/app/installations", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, []string{}) })
	if err := f.client.VerifyCommit(context.Background(), repoURL, testCommit); !errors.Is(err, sourcecontrol.ErrRepositoryUnavailable) {
		t.Errorf("empty list: error = %v", err)
	}
}

func TestInstallationLookup(t *testing.T) {
	t.Run("matches owner case-insensitively", func(t *testing.T) {
		f := newFixture(t)
		f.route(http.MethodGet, "/app/installations", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, 200, []map[string]any{{"id": 99, "account": map[string]string{"login": "OWNER"}}})
		})
		if _, err := f.client.VerifyRepository(context.Background(), "https://github.com/owner/repo", "."); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("pagination finds a later page", func(t *testing.T) {
		f := newFixture(t)
		f.route(http.MethodGet, "/app/installations", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("page") == "1" {
				page := make([]map[string]any, 100)
				for i := range page {
					page[i] = map[string]any{"id": 1000 + i, "account": map[string]string{"login": fmt.Sprintf("org-%d", i)}}
				}
				writeJSON(w, 200, page)
				return
			}
			writeJSON(w, 200, []map[string]any{{"id": 99, "account": map[string]string{"login": "Owner"}}})
		})
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); err != nil {
			t.Fatal(err)
		}
		if n := f.count(http.MethodGet, "/app/installations"); n != 2 {
			t.Errorf("installation pages requested = %d, want 2", n)
		}
	})
	t.Run("stops after twenty pages", func(t *testing.T) {
		f := newFixture(t)
		f.route(http.MethodGet, "/app/installations", func(w http.ResponseWriter, r *http.Request) {
			page := make([]map[string]any, 100)
			for i := range page {
				page[i] = map[string]any{"id": i + 1, "account": map[string]string{"login": fmt.Sprintf("org-%d", i)}}
			}
			writeJSON(w, 200, page)
		})
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, sourcecontrol.ErrRepositoryUnavailable) {
			t.Errorf("error = %v", err)
		}
		if n := f.count(http.MethodGet, "/app/installations"); n != 20 {
			t.Errorf("pages requested = %d, want the 20-page cap (known limitation: later installations are invisible)", n)
		}
	})
	t.Run("provider errors", func(t *testing.T) {
		for status, want := range map[int]error{500: sourcecontrol.ErrProviderUnavailable, 401: sourcecontrol.ErrProviderUnavailable} {
			f := newFixture(t)
			code := status
			f.route(http.MethodGet, "/app/installations", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, code, map[string]string{}) })
			if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, want) {
				t.Errorf("%d: error = %v, want %v", status, err, want)
			}
		}
	})
}

// Rejections from the installation endpoints use unexported sentinel errors
// internally. They are not part of the sourcecontrol contract, so the API maps
// them to a 502. Pin that behavior so a change is deliberate.
func TestInstallationEndpointRejectionsAreNotSourceControlErrors(t *testing.T) {
	f := newFixture(t)
	f.route(http.MethodGet, "/app/installations", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusForbidden, map[string]string{"message": "forbidden"})
	})
	_, err := f.client.VerifyRepository(context.Background(), repoURL, ".")
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, sentinel := range []error{sourcecontrol.ErrRepositoryUnavailable, sourcecontrol.ErrUnsupportedRepository, sourcecontrol.ErrCommitUnavailable} {
		if errors.Is(err, sentinel) {
			t.Errorf("error unexpectedly classified as %v", sentinel)
		}
	}
}

func TestAccessTokenResponses(t *testing.T) {
	for name, body := range map[string]string{
		"empty token":    `{"token":"","expires_at":"2099-01-01T00:00:00Z"}`,
		"missing token":  `{"expires_at":"2099-01-01T00:00:00Z"}`,
		"missing expiry": `{"token":"ghs_x"}`,
		"zero expiry":    `{"token":"ghs_x","expires_at":"0001-01-01T00:00:00Z"}`,
		"bad expiry":     `{"token":"ghs_x","expires_at":"tomorrow"}`,
		"not an object":  `[]`,
		"truncated":      `{"token":`,
	} {
		f := newFixture(t)
		f.route(http.MethodPost, "/app/installations/99/access_tokens", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(body))
		})
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
			t.Errorf("%s: error = %v, want ErrProviderUnavailable", name, err)
		}
	}
	// A failed mint is never cached.
	f := newFixture(t)
	f.route(http.MethodPost, "/app/installations/99/access_tokens", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 500, map[string]string{})
	})
	for i := 0; i < 2; i++ {
		_, _ = f.client.VerifyRepository(context.Background(), repoURL, ".")
	}
	if n := f.count(http.MethodPost, "/app/installations/99/access_tokens"); n != 2 {
		t.Errorf("token attempts = %d, want 2 (failures are not cached)", n)
	}
	// Providers can reject token creation outright.
	for _, status := range []int{401, 403, 404, 422} {
		f := newFixture(t)
		code := status
		f.route(http.MethodPost, "/app/installations/99/access_tokens", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, code, map[string]string{"message": "rejected"})
		})
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); err == nil {
			t.Errorf("status %d: expected an error", status)
		}
	}
}

func TestInstallationTokenCaching(t *testing.T) {
	t.Run("reused while valid", func(t *testing.T) {
		f := newFixture(t)
		for i := 0; i < 4; i++ {
			if err := f.client.VerifyCommit(context.Background(), repoURL, testCommit); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); err != nil {
			t.Fatal(err)
		}
		if n := f.count(http.MethodPost, "/app/installations/99/access_tokens"); n != 1 {
			t.Errorf("tokens minted = %d, want 1", n)
		}
		if n := f.count(http.MethodGet, "/app/installations"); n != 1 {
			t.Errorf("installation lookups = %d, want 1", n)
		}
	})
	t.Run("key ignores case", func(t *testing.T) {
		f := newFixture(t)
		for _, u := range []string{"https://github.com/owner/repo", "https://github.com/OWNER/REPO", "https://github.com/Owner/Repo.git"} {
			if _, err := f.client.VerifyRepository(context.Background(), u, "."); err != nil {
				t.Fatal(err)
			}
		}
		if n := f.count(http.MethodPost, "/app/installations/99/access_tokens"); n != 1 {
			t.Errorf("tokens minted = %d, want 1", n)
		}
	})
	t.Run("one token per repository", func(t *testing.T) {
		f := newFixture(t)
		f.route(http.MethodGet, "/repos/owner/other", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, 200, map[string]any{"id": 5, "full_name": "Owner/Other", "default_branch": "main"})
		})
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); err != nil {
			t.Fatal(err)
		}
		if _, err := f.client.VerifyRepository(context.Background(), "https://github.com/Owner/Other", "."); err != nil {
			t.Fatal(err)
		}
		if n := f.count(http.MethodPost, "/app/installations/99/access_tokens"); n != 2 {
			t.Errorf("tokens minted = %d, want one per repository", n)
		}
		tokens := f.issuedTokens()
		if len(tokens) != 2 || tokens[0] == tokens[1] {
			t.Errorf("tokens = %v; a token scoped to one repository must not be reused for another", tokens)
		}
	})
	t.Run("refreshed inside the five minute margin", func(t *testing.T) {
		f := newFixture(t)
		f.setTokenTTL(4 * time.Minute)
		for i := 0; i < 3; i++ {
			if err := f.client.VerifyCommit(context.Background(), repoURL, testCommit); err != nil {
				t.Fatal(err)
			}
		}
		if n := f.count(http.MethodPost, "/app/installations/99/access_tokens"); n != 3 {
			t.Errorf("tokens minted = %d, want a fresh token per call", n)
		}
	})
	t.Run("expired cache entry is replaced and the new token is used", func(t *testing.T) {
		f := newFixture(t)
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); err != nil {
			t.Fatal(err)
		}
		f.client.mu.Lock()
		entry := f.client.tokens["owner/repo"]
		entry.expiresAt = time.Now().Add(-time.Minute)
		f.client.tokens["owner/repo"] = entry
		f.client.mu.Unlock()
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); err != nil {
			t.Fatal(err)
		}
		tokens := f.issuedTokens()
		if len(tokens) != 2 {
			t.Fatalf("tokens = %v", tokens)
		}
		last := f.all()[f.total()-1]
		if last.Auth != "Bearer "+tokens[1] {
			t.Errorf("last request used %q, want the refreshed token", last.Auth)
		}
	})
	t.Run("a new app JWT is signed for each mint", func(t *testing.T) {
		f := newFixture(t)
		f.setTokenTTL(time.Minute)
		_ = f.client.VerifyCommit(context.Background(), repoURL, testCommit)
		_ = f.client.VerifyCommit(context.Background(), repoURL, testCommit)
		for _, token := range f.seenJWTs() {
			if err := checkJWT(token, &f.key.PublicKey, testAppID, time.Now()); err != nil {
				t.Error(err)
			}
		}
	})
}

func TestConcurrentTokenAccess(t *testing.T) {
	f := newFixture(t)
	const workers = 48
	run := func() {
		var wg sync.WaitGroup
		errs := make(chan error, workers*2)
		for i := 0; i < workers; i++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				_, err := f.client.VerifyRepository(context.Background(), repoURL, "services/api")
				errs <- err
			}()
			go func() {
				defer wg.Done()
				errs <- f.client.VerifyCommit(context.Background(), repoURL, testCommit)
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Error(err)
			}
		}
	}
	run() // cold cache
	minted := f.count(http.MethodPost, "/app/installations/99/access_tokens")
	// There is no single-flight: concurrent cold calls may each mint a token.
	// The cache itself must stay consistent and the count bounded by the callers.
	if minted < 1 || minted > workers*2 {
		t.Errorf("tokens minted on cold cache = %d", minted)
	}
	run() // warm cache
	if again := f.count(http.MethodPost, "/app/installations/99/access_tokens"); again != minted {
		t.Errorf("warm cache minted %d additional tokens", again-minted)
	}
}

func TestConcurrentRepositoriesDoNotShareTokens(t *testing.T) {
	f := newFixture(t)
	var wg sync.WaitGroup
	for _, name := range []string{"Alpha", "Beta", "Gamma", "Delta"} {
		lower := strings.ToLower(name)
		f.route(http.MethodGet, "/repos/owner/"+lower, func(w http.ResponseWriter, r *http.Request) {
			f.requireInstallationToken(r)
			writeJSON(w, 200, map[string]any{"id": 1, "full_name": "Owner/" + name, "default_branch": "main"})
		})
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := f.client.VerifyRepository(context.Background(), "https://github.com/Owner/"+name, "."); err != nil {
					t.Error(err)
				}
			}()
		}
	}
	wg.Wait()
	f.client.mu.Lock()
	defer f.client.mu.Unlock()
	if len(f.client.tokens) != 4 {
		t.Errorf("cache entries = %d, want 4", len(f.client.tokens))
	}
}

func TestMalformedAndOversizedResponses(t *testing.T) {
	for name, body := range map[string]string{
		"empty":         ``,
		"html":          `<html>bad gateway</html>`,
		"truncated":     `{"id":1,"full_name":"Owner/Repo","default_br`,
		"wrong id type": `{"id":"abc","full_name":"Owner/Repo","default_branch":"main"}`,
		"array":         `[]`,
		"string":        `"hello"`,
		"null":          `null`,
		"binary":        "\x00\x01\x02",
	} {
		f := newFixture(t)
		f.route(http.MethodGet, "/repos/owner/repo", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) })
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
			t.Errorf("%s: error = %v, want ErrProviderUnavailable", name, err)
		}
	}

	pad := func(size int) string {
		return `{"id":1,"full_name":"Owner/Repo","default_branch":"main","description":"` + strings.Repeat("a", size) + `"}`
	}
	f := newFixture(t)
	f.route(http.MethodGet, "/repos/owner/repo", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(pad(1 << 20))) })
	if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); err != nil {
		t.Errorf("1 MiB response: %v", err)
	}
	f.route(http.MethodGet, "/repos/owner/repo", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(pad(3 << 20))) })
	if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
		t.Errorf("3 MiB response: error = %v, want it rejected at the 2 MiB read limit", err)
	}
}

func TestTimeoutsAndCancellation(t *testing.T) {
	stall := func(f *fixture) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-f.release:
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
		}
	}
	t.Run("client timeout", func(t *testing.T) {
		f := newFixture(t)
		f.client.http.Timeout = 150 * time.Millisecond
		f.route(http.MethodGet, "/repos/owner/repo", stall(f))
		start := time.Now()
		_, err := f.client.VerifyRepository(context.Background(), repoURL, ".")
		if !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
			t.Errorf("error = %v", err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Errorf("returned after %v", elapsed)
		}
	})
	t.Run("timeout while minting a token", func(t *testing.T) {
		f := newFixture(t)
		f.client.http.Timeout = 150 * time.Millisecond
		f.route(http.MethodPost, "/app/installations/99/access_tokens", stall(f))
		if err := f.client.VerifyCommit(context.Background(), repoURL, testCommit); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("cancelled before the call", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := f.client.VerifyRepository(ctx, repoURL, "."); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
			t.Errorf("error = %v", err)
		}
		if f.total() != 0 {
			t.Errorf("a cancelled context still produced %d requests", f.total())
		}
	})
	t.Run("cancelled during the call", func(t *testing.T) {
		f := newFixture(t)
		f.route(http.MethodGet, "/repos/owner/repo/commits/"+testCommit, stall(f))
		ctx, cancel := context.WithCancel(context.Background())
		go func() { time.Sleep(100 * time.Millisecond); cancel() }()
		start := time.Now()
		err := f.client.VerifyCommit(ctx, repoURL, testCommit)
		if !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
			t.Errorf("error = %v", err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Errorf("returned after %v", elapsed)
		}
	})
	t.Run("deadline expires", func(t *testing.T) {
		f := newFixture(t)
		f.route(http.MethodGet, "/app/installations", stall(f))
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if _, err := f.client.VerifyRepository(ctx, repoURL, "."); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("a failed call leaves the client usable", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _ = f.client.VerifyRepository(ctx, repoURL, ".")
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); err != nil {
			t.Errorf("follow-up call: %v", err)
		}
	})
}

func TestRedirectPolicy(t *testing.T) {
	t.Run("off-host redirects are not followed", func(t *testing.T) {
		for _, target := range []string{"https://evil.example/steal", "https://api.github.com.evil.example/x", "http://api.github.com/x", "https://uploads.github.com/x", "//evil.example/x"} {
			f := newFixture(t)
			location := target
			f.route(http.MethodGet, "/repos/owner/repo", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", location)
				w.WriteHeader(http.StatusFound)
			})
			_, err := f.client.VerifyRepository(context.Background(), repoURL, ".")
			if !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
				t.Errorf("%s: error = %v", target, err)
			}
			for _, host := range f.transport.contacted() {
				if host != "https://api.github.com" {
					t.Errorf("%s: client contacted %s", target, host)
				}
			}
		}
	})
	t.Run("one same-host redirect is followed with its credential", func(t *testing.T) {
		f := newFixture(t)
		f.route(http.MethodGet, "/repos/owner/repo", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "https://api.github.com/repositories/4242")
			w.WriteHeader(http.StatusMovedPermanently)
		})
		f.route(http.MethodGet, "/repositories/4242", func(w http.ResponseWriter, r *http.Request) {
			f.requireInstallationToken(r)
			writeJSON(w, 200, map[string]any{"id": 4242, "full_name": "Owner/Repo", "default_branch": "trunk"})
		})
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("redirect chains are cut", func(t *testing.T) {
		f := newFixture(t)
		hop := func(next string) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", next)
				w.WriteHeader(http.StatusFound)
			}
		}
		f.route(http.MethodGet, "/repos/owner/repo", hop("https://api.github.com/hop1"))
		f.route(http.MethodGet, "/hop1", hop("https://api.github.com/hop2"))
		f.route(http.MethodGet, "/hop2", hop("https://api.github.com/hop3"))
		f.route(http.MethodGet, "/hop3", func(w http.ResponseWriter, _ *http.Request) {
			t.Error("third redirect was followed")
			writeJSON(w, 200, map[string]any{"id": 1, "full_name": "Owner/Repo", "default_branch": "main"})
		})
		if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("redirect while minting a token does not leak the app JWT", func(t *testing.T) {
		f := newFixture(t)
		f.route(http.MethodPost, "/app/installations/99/access_tokens", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "https://evil.example/token")
			w.WriteHeader(http.StatusTemporaryRedirect)
		})
		if err := f.client.VerifyCommit(context.Background(), repoURL, testCommit); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
			t.Errorf("error = %v", err)
		}
		for _, host := range f.transport.contacted() {
			if host != "https://api.github.com" {
				t.Errorf("client contacted %s", host)
			}
		}
	})
}

func TestConnectionFailureIsClassified(t *testing.T) {
	f := newFixture(t)
	f.server.Close() // the transport now refuses connections
	if _, err := f.client.VerifyRepository(context.Background(), repoURL, "."); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
		t.Errorf("error = %v", err)
	}
}

// Compile-time check that the adapter satisfies the shared interface.
var _ sourcecontrol.Verifier = (*Client)(nil)
