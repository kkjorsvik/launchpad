package forgejo

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

func trustFixture(c *Client, s *httptest.Server) {
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	c.http.Transport.(*http.Transport).TLSClientConfig.RootCAs = pool
}

func TestReadAPIContract(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for _, provider := range []string{"forgejo", "gitea"} {
		t.Run(provider, func(t *testing.T) {
			token := "synthetic-fixture-token"
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.Header.Get("Authorization") != "token "+token || r.URL.Query().Has("token") {
					t.Error("unexpected request")
					w.WriteHeader(500)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/scm/api/v1/repos/Owner/Repo":
					fmt.Fprint(w, `{"id":7,"full_name":"owner/repo","default_branch":"feature/main"}`)
				case "/scm/api/v1/repos/Owner/Repo/contents/site":
					if r.URL.Query().Get("ref") != "feature/main" {
						t.Error("default branch missing")
					}
					fmt.Fprint(w, `[{"type":"file","path":"site/index.html"}]`)
				case "/scm/api/v1/repos/Owner/Repo/contents/single":
					fmt.Fprint(w, `{"type":"file","path":"single"}`)
				case "/scm/api/v1/repos/Owner/Repo/git/commits/" + sha:
					fmt.Fprintf(w, `{"sha":%q}`, sha)
				case "/scm/api/v1/repos/Owner/Repo/git/commits/" + strings.Repeat("b", 40):
					fmt.Fprintf(w, `{"sha":%q}`, sha)
				default:
					w.WriteHeader(404)
				}
			}))
			defer s.Close()
			c, err := New(provider, s.URL+"/scm", []byte(token))
			if err != nil {
				t.Fatal(err)
			}
			repo := s.URL + "/scm/Owner/Repo"
			if _, err = c.VerifyRepository(t.Context(), repo, "site"); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
				t.Fatalf("untrusted CA accepted: %v", err)
			}
			trustFixture(c, s)
			got, err := c.VerifyRepository(t.Context(), repo, "site")
			if err != nil || got.Provider != provider || got.ExternalID != s.URL+"/scm#7" || got.DefaultBranch != "feature/main" || got.VerifiedAt.IsZero() {
				t.Fatalf("verification %+v %v", got, err)
			}
			if err = c.VerifyCommit(t.Context(), repo, sha); err != nil {
				t.Fatal(err)
			}
			if err = c.VerifyCommit(t.Context(), repo, strings.Repeat("b", 40)); !errors.Is(err, sourcecontrol.ErrCommitUnavailable) {
				t.Fatal(err)
			}
			if _, err = c.VerifyRepository(t.Context(), repo, "single"); !errors.Is(err, sourcecontrol.ErrSourcePathUnavailable) {
				t.Fatal(err)
			}
			if _, err = c.VerifyRepository(t.Context(), repo, "missing"); !errors.Is(err, sourcecontrol.ErrSourcePathUnavailable) {
				t.Fatal(err)
			}
		})
	}
}

func TestBaseAndRepositoryValidation(t *testing.T) {
	for _, base := range []string{"https://forgejo.example", "https://forgejo.example:8443/scm", "https://[::1]:3000"} {
		if err := ValidateBaseURL(base); err != nil {
			t.Errorf("%s %v", base, err)
		}
	}
	for _, base := range []string{"http://forgejo.example", "https://Forgejo.example", "https://forgejo.example/", "https://forgejo.example/a/../b", "https://forgejo.example/%2e%2e", "https://user@forgejo.example", "https://forgejo.example?x=y", "https://forgejo.example#fragment", "https://forgejo.example:0", "https://forgejo.example:65536", "https://forgejo.example:", "https://forgejo.example//scm"} {
		if ValidateBaseURL(base) == nil {
			t.Errorf("accepted %q", base)
		}
	}
	c, err := New("forgejo", "https://forgejo.example/scm", []byte("synthetic"))
	if err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"https://other.example/scm/owner/repo", "https://forgejo.example:8443/scm/owner/repo", "https://forgejo.example/scm-other/owner/repo", "https://forgejo.example/scm/../repo", "https://forgejo.example/scm/owner/%2frepo", "https://forgejo.example/scm/owner/repo/extra", "https://forgejo.example/scm/owner/repo?token=synthetic"} {
		if _, _, e := c.repositoryPath(repo); e == nil {
			t.Errorf("accepted %q", repo)
		}
	}
	for _, path := range []string{"../directory", "a/../b", "a/%2e%2e", "/absolute", "a//b", "a\\b", "a\n"} {
		if _, e := directorySuffix(path); e == nil {
			t.Errorf("accepted %q", path)
		}
	}
	for _, token := range [][]byte{nil, []byte("synthetic\nheader"), []byte("with space")} {
		if _, e := New("forgejo", "https://forgejo.example", token); e == nil {
			t.Fatal("invalid token accepted")
		}
	}
}
func TestProviderErrorsAndNoRedirect(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		retry  bool
		want   error
	}{
		{"not found", 404, "", false, sourcecontrol.ErrRepositoryUnavailable},
		{"forbidden", 403, "", false, sourcecontrol.ErrRepositoryUnavailable},
		{"rate", 403, "", true, sourcecontrol.ErrProviderUnavailable},
		{"unauthorized", 401, "", false, sourcecontrol.ErrProviderUnavailable},
		{"server", 500, "", false, sourcecontrol.ErrProviderUnavailable},
		{"malformed", 200, "{", false, sourcecontrol.ErrProviderUnavailable},
		{"trailing", 200, `{"id":1,"full_name":"owner/repo","default_branch":"main"} {}`, false, sourcecontrol.ErrProviderUnavailable},
		{"oversize", 200, strings.Repeat("x", maxResponseBytes+1), false, sourcecontrol.ErrProviderUnavailable},
		{"wrong identity", 200, `{"id":7,"full_name":"other/repo","default_branch":"main"}`, false, sourcecontrol.ErrProviderUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.retry {
					w.Header().Set("Retry-After", "5")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer s.Close()
			c, _ := New("forgejo", s.URL, []byte("synthetic"))
			trustFixture(c, s)
			_, err := c.VerifyRepository(t.Context(), s.URL+"/owner/repo", ".")
			if !errors.Is(err, tc.want) {
				t.Fatalf("%v != %v", err, tc.want)
			}
		})
	}
	var received atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { received.Store(true); w.WriteHeader(200) }))
	defer other.Close()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, http.StatusFound) }))
	defer s.Close()
	c, _ := New("forgejo", s.URL, []byte("synthetic"))
	trustFixture(c, s)
	if _, err := c.VerifyRepository(t.Context(), s.URL+"/owner/repo", "."); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) || received.Load() {
		t.Fatalf("redirect %v received=%v", err, received.Load())
	}
}
func TestRequestDeadline(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer s.Close()
	c, _ := New("gitea", s.URL, []byte("synthetic"))
	trustFixture(c, s)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.VerifyRepository(ctx, s.URL+"/owner/repo", "."); !errors.Is(err, sourcecontrol.ErrProviderUnavailable) {
		t.Fatal(err)
	}
}
