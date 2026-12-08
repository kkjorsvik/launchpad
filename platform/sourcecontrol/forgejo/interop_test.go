package forgejo

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Opt-in real-server verification. Only this test owns these throwaway
// containers and synthetic repositories. No operator URL or credential is
// accepted; the production adapter itself performs GET requests only.
func TestDisposableSCMInterop(t *testing.T) {
	if os.Getenv("LAUNCHPAD_TEST_SELFHOSTED_SCM") != "1" {
		t.Skip("set LAUNCHPAD_TEST_SELFHOSTED_SCM=1 for disposable Forgejo/Gitea interoperability")
	}
	for _, key := range []string{"DOCKER_HOST", "DOCKER_CONTEXT", "CONTAINER_HOST", "CONTAINER_CONNECTION"} {
		if os.Getenv(key) != "" {
			t.Fatalf("unset %s for local disposable SCM", key)
		}
	}
	engine := "podman"
	if _, err := exec.LookPath(engine); err != nil {
		engine = "docker"
		out, err := exec.Command("docker", "context", "show").Output()
		if err != nil || strings.TrimSpace(string(out)) != "default" {
			t.Fatal("default local docker context required")
		}
	}
	for _, tc := range []struct{ provider, image, prefix, cli, version string }{
		{"forgejo", "codeberg.org/forgejo/forgejo:15.0.12", "FORGEJO", "forgejo", "15.0.12"},
		{"gitea", "docker.io/gitea/gitea:1.27.3", "GITEA", "gitea", "1.27.3"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			random := func() string {
				var b [16]byte
				if _, err := rand.Read(b[:]); err != nil {
					t.Fatal(err)
				}
				return hex.EncodeToString(b[:])
			}
			name := "lp-scm-" + tc.provider + "-" + random()[:12]
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			run := func(args ...string) []byte {
				t.Helper()
				out, err := exec.CommandContext(ctx, engine, args...).Output()
				if err != nil {
					t.Fatalf("disposable engine operation %s failed", args[0])
				}
				return out
			}
			run("run", "--detach", "--rm", "--name", name, "--publish", "127.0.0.1::3000", "--tmpfs", "/data:rw,size=512m",
				"--env", tc.prefix+"__database__DB_TYPE=sqlite3", "--env", tc.prefix+"__security__INSTALL_LOCK=true",
				"--env", tc.prefix+"__service__DISABLE_REGISTRATION=true", "--env", tc.prefix+"__server__DISABLE_SSH=true",
				"--env", tc.prefix+"__actions__ENABLED=false", tc.image)
			t.Cleanup(func() {
				cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if err := exec.CommandContext(cleanup, engine, "stop", name).Run(); err != nil {
					t.Errorf("failed to stop disposable SCM %s", name)
				}
			})
			addr := strings.TrimSpace(string(run("port", name, "3000/tcp")))
			host, port, err := net.SplitHostPort(addr)
			if err != nil || host != "127.0.0.1" || port == "" {
				t.Fatal("expected local loopback mapping")
			}
			upstream := "http://" + addr
			httpClient := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			password := random()
			call := func(method, path string, body any, status int, auth bool) json.RawMessage {
				t.Helper()
				var data []byte
				if body != nil {
					data, _ = json.Marshal(body)
				}
				r, e := http.NewRequestWithContext(ctx, method, upstream+path, bytes.NewReader(data))
				if e != nil {
					t.Fatal("fixture request")
				}
				r.Header.Set("Content-Type", "application/json")
				if auth {
					r.SetBasicAuth("fixture", password)
				}
				response, e := httpClient.Do(r)
				if e != nil {
					t.Fatalf("fixture request failed: %s", path)
				}
				defer response.Body.Close()
				raw, e := io.ReadAll(io.LimitReader(response.Body, 2<<20))
				if e != nil || response.StatusCode != status {
					t.Fatalf("fixture %s status=%d want=%d", path, response.StatusCode, status)
				}
				return json.RawMessage(raw)
			}
			ready := false
			for i := 0; i < 90; i++ {
				r, e := httpClient.Get(upstream + "/api/v1/version")
				if e == nil {
					io.Copy(io.Discard, r.Body)
					r.Body.Close()
					if r.StatusCode == 200 {
						ready = true
						break
					}
				}
				time.Sleep(time.Second)
			}
			if !ready {
				t.Fatal("disposable SCM did not start")
			}
			var version struct {
				Version string `json:"version"`
			}
			if json.Unmarshal(call("GET", "/api/v1/version", nil, 200, false), &version) != nil || !strings.Contains(version.Version, tc.version) {
				t.Fatal("unexpected server version")
			}
			run("exec", "--user", "git", name, tc.cli, "admin", "user", "create", "--username", "fixture", "--password", password, "--email", "fixture@example.invalid", "--admin", "--must-change-password=false")
			call("POST", "/api/v1/user/repos", map[string]any{"name": "synthetic-repo", "private": true, "auto_init": true, "default_branch": "main"}, 201, true)
			call("POST", "/api/v1/repos/fixture/synthetic-repo/contents/site/index.txt", map[string]string{"content": base64.StdEncoding.EncodeToString([]byte("synthetic fixture\n")), "message": "fixture", "branch": "main"}, 201, true)
			var token struct {
				SHA string `json:"sha1"`
			}
			if json.Unmarshal(call("POST", "/api/v1/users/fixture/tokens", map[string]any{"name": "launchpad-read-fixture", "scopes": []string{"read:repository"}}, 201, true), &token) != nil || token.SHA == "" {
				t.Fatal("fixture token unavailable")
			}
			var commit struct {
				SHA string `json:"sha"`
			}
			if json.Unmarshal(call("GET", "/api/v1/repos/fixture/synthetic-repo/git/commits/main", nil, 200, true), &commit) != nil || !commitPattern.MatchString(commit.SHA) {
				t.Fatal("fixture commit unavailable")
			}
			u, _ := url.Parse(upstream)
			proxy := httputil.NewSingleHostReverseProxy(u)
			proxy.Transport = &http.Transport{Proxy: nil}
			// TLS-verified loopback proxy presents the same API paths; no setup
			// mutation or credential is allowed through this verification surface.
			tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.Header.Get("Authorization") != "token "+token.SHA {
					w.WriteHeader(403)
					return
				}
				proxy.ServeHTTP(w, r)
			}))
			defer tlsServer.Close()
			c, e := New(tc.provider, tlsServer.URL, []byte(token.SHA))
			if e != nil {
				t.Fatal(e)
			}
			trustFixture(c, tlsServer)
			repo := tlsServer.URL + "/fixture/synthetic-repo"
			result, e := c.VerifyRepository(ctx, repo, "site")
			if e != nil || result.Provider != tc.provider || result.DefaultBranch != "main" {
				t.Fatalf("real verification %v", e)
			}
			if e = c.VerifyCommit(ctx, repo, commit.SHA); e != nil {
				t.Fatal(e)
			}
			if _, e = c.VerifyRepository(ctx, repo, "site/index.txt"); e != sourcecontrol.ErrSourcePathUnavailable {
				t.Fatalf("file accepted %v", e)
			}
			t.Logf("disposable %s %s: private repository, read:repository token, full commit and directory verified", tc.provider, version.Version)
		})
	}
}
