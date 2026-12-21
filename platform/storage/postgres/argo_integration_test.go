//go:build integration

package postgres

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/argo"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// The opt-in live path changes only the read provider. The PostgreSQL
// database, machine, service and pipeline input are disposable in both modes.
func TestArgoObservation(t *testing.T) {
	f := newLifecycleFixture(t)
	s, ctx, org := f.store, f.ctx, f.organization
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	m, err := s.CreateMachineIdentity(ctx, f.admin.ID, org, "Woodpecker")
	must(err)
	_, err = s.RegisterMachineSource(ctx, f.admin.ID, org, m.ID, domain.MachineSource{System: "woodpecker", Instance: "ci.example.test"})
	must(err)
	g, err := s.CreateMachineGrant(ctx, f.admin.ID, org, m.ID, domain.MachineScope{Capability: domain.MachineCapabilityReportDeployment, ServiceID: f.service.ID, EnvironmentID: &f.required.ID})
	must(err)
	_, token, err := s.IssueMachineCredential(ctx, f.admin.ID, org, m.ID, []domain.MachineGrantID{g.ID}, time.Now().Add(time.Hour))
	must(err)
	handler, err := api.NewHandler(org, s, machineHTTPHumanAuth{admin: f.admin.ID, member: f.noGrantUser.ID})
	must(err)
	const base = "/v1/deployment-observations"
	request := func(method, path, bearer, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, base+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	expected := strings.Repeat("c", 40)
	b := argo.Binding{Organization: org, Service: f.service.ID, Environment: f.required.ID, Namespace: "lp-argo", Project: "default", Application: "lp-proof", Repository: "http://proof-git.lp-argo.svc.cluster.local/proof.git", Path: "manifests"}
	roots := x509.NewCertPool()
	credential := "fixture"
	var supersede func()
	if os.Getenv("LP_PROOF_REVISION") != "" {
		expected = os.Getenv("LP_PROOF_REVISION")
		b.Origin = "https://localhost:38445"
		pem, err := os.ReadFile(os.Getenv("LP_PROOF_CA"))
		must(err)
		if !roots.AppendCertsFromPEM(pem) {
			t.Fatal("invalid devlab CA")
		}
		credential = os.Getenv("LP_PROOF_TOKEN")
	} else {
		var newer atomic.Bool
		supersede = func() { newer.Store(true) }
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer fixture" {
				w.WriteHeader(403)
				return
			}
			compared := `"destination":{"server":"https://kubernetes.default.svc","namespace":"lp-proof"},"source":{"repoURL":"` + b.Repository + `","path":"manifests"}`
			observed := expected
			if newer.Load() {
				observed = strings.Repeat("e", 40)
			}
			fmt.Fprintf(w, `{"metadata":{"name":"lp-proof","namespace":"lp-argo"},"spec":{"project":"default",%s},"status":{"sync":{"comparedTo":{%s},"status":"Synced","revision":%q},"health":{"status":"Healthy"}}}`, compared, compared, observed)
		}))
		defer server.Close()
		roots.AddCert(server.Certificate())
		b.Origin = server.URL
	}
	release, err := s.CreateRelease(ctx, f.admin.ID, org, f.service.ID, "",
		[]domain.ReleaseSourceRegistration{{ServiceRepositoryID: f.link.ID, Commit: strings.Repeat("b", 40)}},
		"sha256:"+strings.Repeat("a", 64))
	must(err)
	locator := `{"cluster_id":"k3d-devlab","namespace":"lp-proof","workload_kind":"deployment","workload_name":"lp-proof"}`
	ingest := func(run, sha string) domain.ObservationID {
		extra := ""
		if sha != "" {
			extra = `,"expected_gitops_commit":"` + sha + `"`
		}
		body := fmt.Sprintf(`{"schema":1,"source":{"system":"woodpecker","instance":"ci.example.test"},"run":{"id":%q,"job":"gitops-landed","attempt":1%s},"kind":"deploy","target":{"service":{"slug":"catalog"},"environment":{"slug":"required"}},"release":{"artifacts":[{"name":"image","type":"oci-image","digest":%q}],"sources":[{"repository_url":%q,"commit":%q}]},"destination":{"type":"kubernetes","locator":%s},"events":[{"event_id":"landed","sequence":1,"kind":"finished","occurred_at":%q,"data":{"result":"succeeded","destination_effect":"changed"}}]}`, run, extra, release.ImageDigest, f.link.Repository.CanonicalURL, release.SourceCommit, locator, time.Now().UTC().Format(time.RFC3339Nano))
		var res struct {
			Observation struct{ ID domain.ObservationID }
		}
		must(json.Unmarshal(request("POST", "", token, body, 201), &res))
		request("POST", "", token, body, 200)
		if sha != "" {
			request("POST", "", token, strings.Replace(body, sha, "main", 1), 422)
			request("POST", "", token, strings.Replace(body, sha, strings.Repeat("f", 40), 1), 409)
		}
		return res.Observation.ID
	}
	client, err := argo.New(b, credential, roots)
	must(err)
	old := ingest("legacy", "")
	if _, err = s.CheckArgo(ctx, old, client); err != ErrMissingGitOps {
		t.Fatal(err)
	}
	id := ingest("gitops", expected)
	wrong := b
	wrong.Environment = f.independent.ID
	other, err := argo.New(wrong, credential, roots)
	must(err)
	if _, err = s.CheckArgo(ctx, id, other); err != domain.ErrNotFound {
		t.Fatal("scope mismatch", err)
	}
	var check domain.ArgoCheck
	if os.Getenv("LP_PROOF_REVISION") != "" {
		// Exercise the same operator command documented for manual use. Restrict
		// database access to the disposable schema chosen by integrationStore.
		cmd := exec.CommandContext(ctx, os.Getenv("LP_PROOF_BINARY"), string(id))
		cmd.Env = []string{
			"LAUNCHPAD_DATABASE_URL=" + os.Getenv(integrationDatabaseEnv) + "&search_path=" + s.pool.Config().ConnConfig.RuntimeParams["search_path"],
			"LAUNCHPAD_ARGO_ORG=" + string(org), "LAUNCHPAD_ARGO_SERVICE=" + string(b.Service), "LAUNCHPAD_ARGO_ENVIRONMENT=" + string(b.Environment),
			"LAUNCHPAD_ARGO_ORIGIN=" + b.Origin, "LAUNCHPAD_ARGO_NAMESPACE=" + b.Namespace, "LAUNCHPAD_ARGO_PROJECT=" + b.Project,
			"LAUNCHPAD_ARGO_APP=" + b.Application, "LAUNCHPAD_ARGO_REPO=" + b.Repository, "LAUNCHPAD_ARGO_PATH=" + b.Path,
			"LAUNCHPAD_ARGO_CA=" + os.Getenv("LP_PROOF_CA"), "LAUNCHPAD_ARGO_TOKEN=" + credential,
		}
		cmd.Stderr = os.Stderr
		data, err := cmd.Output()
		must(err)
		must(json.Unmarshal(data, &check))
	} else {
		check, err = s.CheckArgo(ctx, id, client)
		must(err)
	}
	t.Logf("report %s, Argo %+v", id, check)
	var current struct {
		Identity struct{ Source struct{ System string } }
		Reported struct {
			FinishedAt time.Time `json:"finished_at"`
			Release    struct{ Artifacts []struct{ Digest string } }
		}
		Checks []domain.ArgoCheck `json:"argo_checks"`
	}
	must(json.Unmarshal(request("GET", "/"+string(id), "synthetic-admin", "", 200), &current))
	if len(current.Checks) != 1 || current.Checks[0].Result != "confirmed" || current.Identity.Source.System != "woodpecker" || current.Reported.FinishedAt.IsZero() || len(current.Reported.Release.Artifacts) != 1 || current.Reported.Release.Artifacts[0].Digest != "sha256:"+strings.Repeat("a", 64) {
		t.Fatal(current)
	}
	t.Logf("Woodpecker fixture finished %s digest %s", current.Reported.FinishedAt, current.Reported.Release.Artifacts[0].Digest)
	if _, err := s.GetVisibleDeploymentObservation(ctx, f.noGrantUser.ID, org, id); err != domain.ErrNotFound {
		t.Fatal("unscoped user could read evidence", err)
	}
	if check.Result != "confirmed" || check.Health != "Healthy" || check.Observed != expected {
		t.Fatal(check)
	}
	mismatch, err := s.CheckArgo(ctx, ingest("different", strings.Repeat("d", 40)), client)
	must(err)
	t.Logf("different deployment %+v", mismatch)
	if mismatch.Result != "mismatch" {
		t.Fatal(mismatch)
	}
	if supersede != nil {
		supersede()
		next, err := s.CheckArgo(ctx, id, client)
		must(err)
		if next.Result != "mismatch" || next.Health != "Healthy" {
			t.Fatal(next)
		}
		history, err := s.GetVisibleDeploymentObservation(ctx, f.admin.ID, org, id)
		must(err)
		if len(history.ArgoChecks) != 2 || history.ArgoChecks[0].Result != "mismatch" || !history.ArgoChecks[1].CheckedAt.Equal(check.CheckedAt) {
			t.Fatal(history.ArgoChecks)
		}
	}
	denied, err := argo.New(b, "invalid", roots)
	must(err)
	last, err := s.CheckArgo(ctx, id, denied)
	must(err)
	t.Logf("later read %+v", last)
	if last.Result != "denied" {
		t.Fatal(last)
	}
	var detail struct {
		Checks   []domain.ArgoCheck `json:"argo_checks"`
		Derived  struct{ State string }
		Reported struct {
			Run struct {
				Expected string `json:"expected_gitops_commit"`
			}
		}
	}
	must(json.Unmarshal(request("GET", "/"+string(id), "synthetic-admin", "", 200), &detail))
	if len(detail.Checks) != 2 || detail.Checks[0].Result != "denied" || !detail.Checks[1].CheckedAt.Equal(check.CheckedAt) || detail.Checks[1].Result != "confirmed" || detail.Derived.State != "succeeded" || detail.Reported.Run.Expected != expected {
		t.Fatal(detail)
	}
}
