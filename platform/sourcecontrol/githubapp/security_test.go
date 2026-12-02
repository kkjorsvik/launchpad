package githubapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/pem"
	"log"
	"net/http"
	"os"
	"strings"
	"testing"
)

const bodyMarker = "SECRET-BODY-MARKER-do-not-echo"

// Provider responses may echo request details or internal messages. None of it,
// and no credential, may appear in an error returned to callers or in a log.
func TestErrorsAndLogsDoNotLeakCredentialsOrProviderBodies(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })

	hostile := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Debug", bodyMarker)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"` + bodyMarker + ` token=` + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") + `"}`))
		}
	}
	malformed := func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":` + bodyMarker + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")))
	}

	type attempt struct {
		name string
		arm  func(f *fixture)
	}
	attempts := []attempt{}
	for _, status := range []int{401, 403, 404, 422, 429, 500, 502} {
		code := status
		attempts = append(attempts,
			attempt{"installations " + http.StatusText(code), func(f *fixture) { f.route(http.MethodGet, "/app/installations", hostile(code)) }},
			attempt{"token " + http.StatusText(code), func(f *fixture) {
				f.route(http.MethodPost, "/app/installations/99/access_tokens", hostile(code))
			}},
			attempt{"repository " + http.StatusText(code), func(f *fixture) { f.route(http.MethodGet, "/repos/owner/repo", hostile(code)) }},
			attempt{"commit " + http.StatusText(code), func(f *fixture) {
				f.route(http.MethodGet, "/repos/owner/repo/commits/"+testCommit, hostile(code))
			}},
			attempt{"directory " + http.StatusText(code), func(f *fixture) {
				f.route(http.MethodGet, "/repos/owner/repo/contents/services/api", hostile(code))
			}},
		)
	}
	attempts = append(attempts,
		attempt{"malformed installations", func(f *fixture) { f.route(http.MethodGet, "/app/installations", malformed) }},
		attempt{"malformed token", func(f *fixture) { f.route(http.MethodPost, "/app/installations/99/access_tokens", malformed) }},
		attempt{"malformed repository", func(f *fixture) { f.route(http.MethodGet, "/repos/owner/repo", malformed) }},
	)

	for _, test := range attempts {
		f := newFixture(t)
		test.arm(f)
		ctx := context.Background()
		_, repositoryErr := f.client.VerifyRepository(ctx, repoURL, "services/api")
		commitErr := f.client.VerifyCommit(ctx, repoURL, testCommit)

		pemText, err := os.ReadFile(f.keyPath)
		if err != nil {
			t.Fatal(err)
		}
		secrets := []string{bodyMarker, f.keyPath, string(pemText), "BEGIN RSA PRIVATE KEY", base64.StdEncoding.EncodeToString(f.key.D.Bytes())[:24]}
		secrets = append(secrets, f.issuedTokens()...)
		secrets = append(secrets, f.seenJWTs()...)
		for _, err := range []error{repositoryErr, commitErr} {
			if err == nil {
				continue
			}
			for _, secret := range secrets {
				if secret != "" && strings.Contains(err.Error(), secret) {
					t.Errorf("%s: error %q contains %q", test.name, err, secret)
				}
			}
		}
	}
	if logs.Len() != 0 {
		t.Errorf("the adapter wrote to the standard logger: %q", logs.String())
	}
}

// New must not echo its inputs in errors either.
func TestNewErrorsDoNotContainConfiguration(t *testing.T) {
	path := writeKeyFile(t, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("garbage")})
	_, err := New("app-id-secretish-9876", path)
	if err == nil {
		t.Fatal("expected an unparsable key to be rejected")
	}
	for _, secret := range []string{path, "app-id-secretish-9876"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q contains %q", err, secret)
		}
	}
}

// Only the installation token (or the app JWT for app-level endpoints) may be
// sent, and only to api.github.com.
func TestCredentialsAreOnlySentToTheirEndpoints(t *testing.T) {
	f := newFixture(t)
	if _, err := f.client.VerifyRepository(context.Background(), repoURL, "services/api"); err != nil {
		t.Fatal(err)
	}
	if err := f.client.VerifyCommit(context.Background(), repoURL, testCommit); err != nil {
		t.Fatal(err)
	}
	for _, r := range f.all() {
		appEndpoint := strings.HasPrefix(r.Path, "/app/")
		isJWT := strings.Count(strings.TrimPrefix(r.Auth, "Bearer "), ".") == 2
		if appEndpoint != isJWT {
			t.Errorf("%s %s used the wrong credential type (app endpoint=%v, JWT=%v)", r.Method, r.Path, appEndpoint, isJWT)
		}
		if r.Host != "api.github.com" {
			t.Errorf("request to %s", r.Host)
		}
	}
	for _, host := range f.transport.contacted() {
		if host != "https://api.github.com" {
			t.Errorf("contacted %s", host)
		}
	}
}

// A user-supplied URL decides only the owner and repository name. It cannot
// change the API host, scheme, or path structure.
func TestUserSuppliedURLsCannotRedirectTraffic(t *testing.T) {
	f := newFixture(t)
	hostile := []string{
		"https://github.com@127.0.0.1:1/owner/repo",
		"https://127.0.0.1/owner/repo",
		"https://github.com.127.0.0.1.nip.io/owner/repo",
		"https://github.com/owner/repo/../../admin",
		"https://github.com/owner/repo%2F..%2Fx",
		"https://github.com/..%2F..%2Fapp/repo",
		"https://github.com/owner/repo?../../x",
		"https://github.com/owner/repo#../../x",
		"https://github.com/ow ner/repo/x",
	}
	for _, u := range hostile {
		_, _ = f.client.VerifyRepository(context.Background(), u, "services/api")
		_ = f.client.VerifyCommit(context.Background(), u, testCommit)
	}
	for _, host := range f.transport.contacted() {
		if host != "https://api.github.com" {
			t.Errorf("contacted %s", host)
		}
	}
	for _, r := range f.all() {
		if strings.Contains(r.Path, "..") && !strings.HasPrefix(r.EscapedPath, "/repos/") {
			t.Errorf("path traversal reached %s", r.EscapedPath)
		}
	}
}
