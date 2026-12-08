//go:build integration

package postgres

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/providers"
	"github.com/kkjorsvik/launchpad/platform/reporting"
)

type linkedFixtureTransport struct {
	target    *url.URL
	transport http.RoundTripper
}

func (f linkedFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != "api.github.com" {
		return nil, errors.New("unexpected external request")
	}
	local := r.Clone(r.Context())
	local.URL.Host = f.target.Host
	local.Host = f.target.Host
	return f.transport.RoundTrip(local)
}

// A fresh process gives the real self-hosted SCM clients an isolated system
// trust root before Go caches it. Only a local generated TLS server receives
// SCM requests; GitHub's fixed endpoint is redirected by the test transport.
func TestLinkedReportingAcceptance(t *testing.T) {
	const child = "LAUNCHPAD_LINKED_REPORTING_FIXTURE_CHILD"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLinkedReportingAcceptance$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("isolated linked reporting tests failed: %v\n%s", err, out)
		}
		t.Log(string(out))
		return
	}
	commit := strings.Repeat("a", 40)
	digest := "sha256:" + strings.Repeat("d", 64)
	var calls atomic.Int32
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/app/installations":
			fmt.Fprint(w, `[{"id":1,"account":{"login":"owner"}}]`)
		case "/app/installations/1/access_tokens":
			if r.Method != http.MethodPost {
				w.WriteHeader(405)
				return
			}
			fmt.Fprintf(w, `{"token":"fixture-installation-token","expires_at":%q}`, time.Now().Add(time.Hour).Format(time.RFC3339))
		case "/repos/owner/site", "/api/v1/repos/owner/site":
			fmt.Fprint(w, `{"id":77,"full_name":"owner/site","default_branch":"main"}`)
		case "/repos/owner/site/contents/app", "/api/v1/repos/owner/site/contents/app":
			fmt.Fprint(w, `[{"type":"file","path":"app/index.html"}]`)
		case "/repos/owner/site/commits/" + commit, "/api/v1/repos/owner/site/git/commits/" + commit:
			fmt.Fprintf(w, `{"sha":%q}`, commit)
		default:
			w.WriteHeader(404)
		}
	}))
	defer fixture.Close()
	cert := filepath.Join(t.TempDir(), "fixture-ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fixture.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", cert)
	target, _ := url.Parse(fixture.URL)
	old := http.DefaultTransport
	http.DefaultTransport = linkedFixtureTransport{target: target, transport: fixture.Client().Transport}
	defer func() { http.DefaultTransport = old }()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAUNCHPAD_TEST_LINKED_GITHUB_KEY", string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})))
	t.Setenv("LAUNCHPAD_TEST_LINKED_SCM_TOKEN", randomHex(t, 32))
	for _, provider := range []domain.ProviderType{"github", "forgejo", "gitea"} {
		t.Run(string(provider), func(t *testing.T) {
			f := newLifecycleFixture(t)
			s, ctx, org := f.store, f.ctx, f.organization
			svc, err := s.CreateService(ctx, f.admin.ID, org, f.team.ID, nil, []domain.EnvironmentID{f.required.ID}, "linked-site", "Linked site")
			if err != nil {
				t.Fatal(err)
			}
			source := domain.MachineSource{System: "woodpecker", Instance: "ci.example.test"}
			repoURL := fixture.URL + "/owner/site"
			settings := domain.ProviderConnectionSettings{Name: "Fixture", ProviderType: provider, Enabled: true, Configuration: map[string]string{"base_url": fixture.URL}, CredentialReferences: map[string]domain.CredentialReference{"access_token": "env:LAUNCHPAD_TEST_LINKED_SCM_TOKEN"}}
			slot, base := "access_token", fixture.URL
			if provider == "github" {
				source = domain.MachineSource{System: "github-actions", Instance: "github.example.test"}
				repoURL = "https://github.com/owner/site"
				settings.Configuration = map[string]string{"app_id": "123", "endpoint": "https://api.github.com"}
				settings.CredentialReferences = map[string]domain.CredentialReference{"private_key": "env:LAUNCHPAD_TEST_LINKED_GITHUB_KEY"}
				slot, base = "private_key", ""
			}
			pc, err := s.CreateProviderConnection(ctx, f.admin.ID, org, settings)
			if err != nil {
				t.Fatal(err)
			}
			policy, _ := json.Marshal([]providers.CredentialGrant{{OrganizationID: org, ConnectionID: pc.ID, ProviderType: provider, Slot: slot, Reference: settings.CredentialReferences[slot], BaseURL: base}})
			resolver, err := providers.NewEnvCredentials(string(policy))
			if err != nil {
				t.Fatal(err)
			}
			auth := machineHTTPHumanAuth{admin: f.admin.ID, member: f.requester.ID}
			handler, err := api.NewHandlerWithProviderRouting(org, s, auth, nil, providers.NewRuntime(s, resolver, nil))
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(handler)
			defer server.Close()
			machine, err := s.CreateMachineIdentity(ctx, f.admin.ID, org, "fixture reporter")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.RegisterMachineSource(ctx, f.admin.ID, org, machine.ID, source); err != nil {
				t.Fatal(err)
			}
			releaseGrant, err := s.CreateMachineGrant(ctx, f.admin.ID, org, machine.ID, domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: svc.ID})
			if err != nil {
				t.Fatal(err)
			}
			reportGrant, err := s.CreateMachineGrant(ctx, f.admin.ID, org, machine.ID, domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: svc.ID, EnvironmentID: &f.required.ID})
			if err != nil {
				t.Fatal(err)
			}
			_, token, err := s.IssueMachineCredential(ctx, f.admin.ID, org, machine.ID, []domain.MachineGrantID{releaseGrant.ID, reportGrant.ID}, time.Now().Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			env := map[string]string{"LAUNCHPAD_MACHINE_CREDENTIAL": token, "LAUNCHPAD_API_URL": server.URL, "CI_COMMIT_SHA": commit, "CI_REPO": "owner/site", "CI_PIPELINE_NUMBER": "42", "CI_PIPELINE_URL": "https://ci.example.test/repos/7/pipeline/42", "GITHUB_SHA": commit, "GITHUB_REPOSITORY": "owner/site", "GITHUB_REPOSITORY_ID": "7", "GITHUB_RUN_ID": "42", "GITHUB_RUN_NUMBER": "8", "GITHUB_JOB": "deploy", "GITHUB_RUN_ATTEMPT": "1", "GITHUB_SERVER_URL": "https://github.example.test"}
			run := func(input string, want int, args ...string) map[string]json.RawMessage {
				t.Helper()
				var out, diag bytes.Buffer
				got := reporting.Run(ctx, append([]string{"--allow-local-http", "--retries", "0"}, args...), strings.NewReader(input), &out, &diag, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
				if got != want || strings.Contains(out.String()+diag.String(), token) {
					t.Fatalf("reporter exit %d expected %d", got, want)
				}
				var result map[string]json.RawMessage
				if got == 0 && json.Unmarshal(out.Bytes(), &result) != nil {
					t.Fatal("invalid result")
				}
				return result
			}
			value := func(v map[string]json.RawMessage, k string) string {
				var result string
				if json.Unmarshal(v[k], &result) != nil {
					t.Fatal("missing result")
				}
				return result
			}
			register := []string{"release", "register", "--service", string(svc.ID), "--input", "-"}
			legacy := fmt.Sprintf(`{"source_commit":%q,"image_digest":%q}`, commit, digest)
			oldRelease := value(run(legacy, 0, register...), "id")
			link, err := s.LinkServiceRepository(ctx, f.admin.ID, org, svc.ID, repoURL, "app")
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetServiceRepositoryConnection(ctx, f.admin.ID, org, svc.ID, link.ID, pc.ID); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("POST", fmt.Sprintf("/v1/services/%s/repositories/%s/verify", svc.ID, link.ID), nil)
			req.Header.Set("Authorization", "Bearer synthetic-admin")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != 200 {
				t.Fatalf("repository verification status=%d", w.Code)
			}
			run(legacy, reporting.ExitInvalid, register...)
			binding, err := s.CreateDestinationBinding(ctx, f.admin.ID, org, svc.ID, f.required.ID, bindingSettings())
			if err != nil {
				t.Fatal(err)
			}
			locator, _ := json.Marshal(bindingSettings().Locator)
			target := fmt.Sprintf(`{"artifact":{"name":"image","type":"oci-image","media_type":"application/vnd.oci.image.manifest.v1+json","locator":{"registry":"registry.example.test","repository":"owner/site"}},"service_repository_id":%q,"service_repository_url":%q,"header":{"schema":1,"source":{"system":%q,"instance":%q},"kind":"deploy","target":{"service":{"id":%q},"environment":{"id":%q}},"destination":{"type":"aws-ecs","locator":%s},"binding":{"id":%q,"revision":1}}}`, link.ID, repoURL, source.System, source.Instance, svc.ID, f.required.ID, locator, binding.ID)
			dir := filepath.Join(t.TempDir(), "prepared")
			run(target, 0, "prepare", source.System, "--target", "-", "--output", dir, "--digest", digest)
			rawRelease, err := os.ReadFile(filepath.Join(dir, "release.json"))
			if err != nil {
				t.Fatal(err)
			}
			rawHeader, err := os.ReadFile(filepath.Join(dir, "header.json"))
			if err != nil {
				t.Fatal(err)
			}
			// Verify that a nonexistent immutable revision fails closed, then
			// register the exact linked snapshot via the actual provider adapter.
			before := calls.Load()
			run(strings.ReplaceAll(string(rawRelease), commit, strings.Repeat("c", 40)), reporting.ExitInvalid, register...)
			newRelease := value(run(string(rawRelease), 0, register...), "id")
			if newRelease == oldRelease || calls.Load() <= before {
				t.Fatal("linked release was not separately verified")
			}
			old, err := s.LoadRelease(ctx, domain.ReleaseID(oldRelease))
			if err != nil || len(old.Sources) != 0 {
				t.Fatal("historical commit-only release changed", err)
			}
			linked, err := s.LoadRelease(ctx, domain.ReleaseID(newRelease))
			if err != nil || len(linked.Sources) != 1 || linked.Sources[0].RepositoryURL != repoURL {
				t.Fatal("linked snapshot missing", err)
			}
			at := time.Now().UTC().Format(time.RFC3339Nano)
			before = calls.Load()
			header := string(rawHeader)
			submit := func(head string) domain.ObservationRun {
				result := run(head, 0, "observation", "complete", "--header", "-", "--event-id", "finish", "--sequence", "1", "--occurred-at", at)
				obs, err := s.GetDeploymentObservation(ctx, f.admin.ID, org, domain.ObservationID(value(result, "observation_id")), 0)
				if err != nil {
					t.Fatal(err)
				}
				return obs
			}
			matched := submit(header)
			if matched.Correlation.ReleaseMatch != domain.ObservationMatched || matched.Correlation.ReleaseID == nil || string(*matched.Correlation.ReleaseID) != newRelease || matched.Correlation.BindingMatch != domain.ObservationMatched || matched.Reported.Pipeline == nil || matched.Verified.Performed {
				t.Fatal("structured observation did not match exact linked release")
			}
			if submit(header).ID != matched.ID {
				t.Fatal("exact replay changed identity")
			}
			// Emulate an older URL-less reporter with a distinct run. Both the
			// historical and linked release have the same artifact and commit;
			// matching must remain ambiguous, not choose either one arbitrarily.
			var obj map[string]any
			if json.Unmarshal(rawHeader, &obj) != nil {
				t.Fatal("invalid header")
			}
			obj["run"].(map[string]any)["id"] = "legacy-url-less"
			delete(obj["run"].(map[string]any), "reference")
			delete(obj["release"].(map[string]any)["sources"].([]any)[0].(map[string]any), "repository_url")
			prior, _ := json.Marshal(obj)
			ambiguous := submit(string(prior))
			if ambiguous.Correlation.ReleaseMatch != domain.ObservationAmbiguous || ambiguous.Correlation.ReleaseID != nil || ambiguous.Reported.Pipeline != nil {
				t.Fatal("commit-only evidence overclaimed correlation")
			}
			if calls.Load() != before {
				t.Fatal("observation contacted SCM fixture")
			}
		})
	}
}
