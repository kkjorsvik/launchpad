//go:build integration

package postgres

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/woodpecker"
)

// The opt-in live path changes only the read provider. The PostgreSQL
// database, machine, service and pipeline input are disposable in both modes.
func TestWoodpeckerObservation(t *testing.T) {
	checkObservation(t, false)
}

func TestGitOpsTriggerMismatch(t *testing.T) {
	checkObservation(t, true)
}

func checkObservation(t *testing.T, gitops bool) {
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
	_, err = s.RegisterMachineSource(ctx, f.admin.ID, org, m.ID, domain.MachineSource{System: "woodpecker", Instance: "wp05.devlab"})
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
	number, commit := "2", strings.Repeat("b", 40)
	live := !gitops && os.Getenv("LP_WOOD_BINARY") != ""
	if live {
		number = os.Getenv("LP_WOOD_NUMBER")
		commit = os.Getenv("LP_WOOD_SHA")
	}
	b := woodpecker.Binding{Organization: org, Service: f.service.ID, Environment: f.required.ID, Instance: "wp05.devlab", Job: "deploy", Repository: "lp05test/lp05", RepositoryID: 1, DirectPush: true}
	rid := fmt.Sprintf("%x", sha256.Sum256([]byte(b.Repository+":"+number+":deploy")))
	body := fmt.Sprintf(`{"schema":1,"source":{"system":"woodpecker","instance":"wp05.devlab"},"run":{"id":%q,"job":"deploy","attempt":1,"reference":{"repository":%q,"number":%q}},"kind":"deploy","target":{"service":{"slug":"catalog"},"environment":{"slug":"required"}},"release":{"artifacts":[{"name":"image","type":"oci-image","digest":%q}],"sources":[{"repository_url":%q,"commit":%q}]},"destination":{"type":"kubernetes","locator":{"cluster_id":"k3d-devlab","namespace":"lp-proof","workload_kind":"deployment","workload_name":"lp-proof"}},"events":[{"event_id":"done","sequence":1,"kind":"finished","occurred_at":%q,"data":{"result":"succeeded","destination_effect":"changed"}}]}`, rid, b.Repository, number, "sha256:"+strings.Repeat("a", 64), f.link.Repository.CanonicalURL, commit, time.Now().UTC().Format(time.RFC3339Nano))
	trigger := strings.Repeat("d", 40)
	if gitops {
		b.DirectPush, b.GitOpsPush = false, true
		// The adapter includes job in the hash but omits the optional job field.
		body = strings.Replace(body, `"job":"deploy"`, fmt.Sprintf(`"pipeline_trigger_commit":%q,"expected_gitops_commit":%q`, trigger, commit), 1)
	}
	var res struct {
		Observation struct{ ID domain.ObservationID }
	}
	must(json.Unmarshal(request("POST", "", token, body, 201), &res))
	id := res.Observation.ID
	detail := func() []byte { return request("GET", "/"+string(id), "synthetic-admin", "", 200) }
	if !live {
		// Seed independent history so that comparison below also covers baseline and destination evidence.
		_, err = s.pool.Exec(ctx, `INSERT INTO verification_baselines(organization_id,service_id,environment_id,run_id,target_hash,application,workload)
 VALUES($1,$2,$3,$4,'fixture','app','workload')`, org, b.Service, b.Environment, id)
		must(err)
		_, err = s.pool.Exec(ctx, `INSERT INTO argo_checks(organization_id,run_id,result,provider,application,expected_revision,observed_revision,sync_status,health)
 VALUES($1,$2,'confirmed','https://argo.test','app',$3,$3,'Synced','Healthy')`, org, id, commit)
		must(err)
		_, err = s.pool.Exec(ctx, `INSERT INTO runtime_checks(organization_id,run_id,evidence) VALUES($1,$2,'{"result":"confirmed"}')`, org, id)
		must(err)
	}
	before := detail()
	var count, mode atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if mode.Load() == 1 {
			w.WriteHeader(503)
			return
		}
		if r.URL.Path == "/api/repos/1" {
			fmt.Fprint(w, `{"id":1,"full_name":"lp05test/lp05"}`)
			return
		}
		fmt.Fprintf(w, `{"id":2,"number":2,"commit":%q,"status":"success","event":"push","parent":0,"rerun_count":%d}`, commit, mode.Load())
	}))
	defer server.Close()
	b.Origin = server.URL
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	wrong := b
	wrong.Organization = "other"
	client, err := woodpecker.New(wrong, "fixture", roots)
	must(err)
	if _, err = s.CheckWoodpecker(ctx, id, client); err == nil || count.Load() != 0 {
		t.Fatal("scope leak")
	}
	var check domain.WoodpeckerCheck
	if live {
		cmd := exec.CommandContext(ctx, os.Getenv("LP_WOOD_BINARY"), string(id))
		cmd.Env = []string{
			"LAUNCHPAD_WOODPECKER_TOKEN=" + os.Getenv("LAUNCHPAD_WOODPECKER_TOKEN"),
			"LAUNCHPAD_WOODPECKER_ORIGIN=" + os.Getenv("LAUNCHPAD_WOODPECKER_ORIGIN"),
			"LAUNCHPAD_WOODPECKER_CA=" + os.Getenv("LAUNCHPAD_WOODPECKER_CA"),
			"LAUNCHPAD_DATABASE_URL=" + os.Getenv(integrationDatabaseEnv) + "&search_path=" + s.pool.Config().ConnConfig.RuntimeParams["search_path"],
			"LAUNCHPAD_WOODPECKER_ORG=" + string(org), "LAUNCHPAD_WOODPECKER_SERVICE=" + string(b.Service), "LAUNCHPAD_WOODPECKER_ENVIRONMENT=" + string(b.Environment),
			"LAUNCHPAD_WOODPECKER_INSTANCE=" + b.Instance, "LAUNCHPAD_WOODPECKER_REPO=" + b.Repository, "LAUNCHPAD_WOODPECKER_REPO_ID=1", "LAUNCHPAD_WOODPECKER_JOB=deploy", "LAUNCHPAD_WOODPECKER_LANE=direct-push-no-overrides"}
		cmd.Stderr = os.Stderr
		data, err := cmd.Output()
		must(err)
		must(json.Unmarshal(data, &check))
		t.Logf("%s %s", id, data)
		if check.Result != os.Getenv("LP_WOOD_RESULT") || check.Status != os.Getenv("LP_WOOD_STATUS") {
			t.Fatal("unexpected live result")
		}
	} else {
		client, err = woodpecker.New(b, "fixture", roots)
		must(err)
		check, err = s.CheckWoodpecker(ctx, id, client)
		must(err)
		if gitops {
			if check.Result != "mismatched" || check.Status != "" || check.Expected != trigger || check.Commit != commit {
				t.Fatal(check)
			}
		} else if check.Result != "confirmed" || check.Status != "success" {
			t.Fatal(check)
		}
	}
	verify := func(want string, n int) {
		var out struct {
			Checks []domain.WoodpeckerCheck `json:"woodpecker_checks"`
		}
		raw := detail()
		must(json.Unmarshal(raw, &out))
		if len(out.Checks) != n || out.Checks[0].Result != want || !out.Checks[n-1].CheckedAt.Equal(check.CheckedAt) || check.CheckedAt.IsZero() {
			t.Fatal(out)
		}
		var original, current map[string]json.RawMessage
		must(json.Unmarshal(before, &original))
		must(json.Unmarshal(raw, &current))
		delete(current, "woodpecker_checks")
		if !live && (original["argo_checks"] == nil || original["runtime_checks"] == nil || original["baseline"] == nil) {
			t.Fatal("missing history")
		}
		if !reflect.DeepEqual(original, current) {
			t.Fatal("original detail changed")
		}
	}
	verify(check.Result, 1)
	request("POST", "", token, body, 200)
	if gitops {
		request("POST", "", token, strings.Replace(body, trigger, commit, 1), 409)
		verify("mismatched", 1)

		// Replay a pre-trigger GitOps header. Adding the new field on retry
		// must conflict with the same run, never create a second identity.
		next := fmt.Sprintf("%x", sha256.Sum256([]byte(b.Repository+":3:deploy")))
		updated := strings.NewReplacer(rid, next, `"number":"2"`, `"number":"3"`).Replace(body)
		legacy := strings.Replace(updated, fmt.Sprintf(`"pipeline_trigger_commit":%q,`, trigger), "", 1)
		request("POST", "", token, legacy, 201)
		if !strings.Contains(string(request("POST", "", token, legacy, 200)), `"outcome":"replayed"`) {
			t.Fatal("legacy replay")
		}
		request("POST", "", token, updated, 409)
		return
	}
	if !live {
		mode.Store(1)
		_, err = s.CheckWoodpecker(ctx, id, client)
		must(err)
		verify("unavailable", 2)
		mode.Store(2)
		_, err = s.CheckWoodpecker(ctx, id, client)
		must(err)
		verify("ambiguous", 2)
	}
}
