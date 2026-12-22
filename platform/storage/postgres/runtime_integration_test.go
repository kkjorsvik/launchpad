//go:build integration

package postgres

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/argo"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/kubecheck"
)

func TestRuntimeHistory(t *testing.T) {
	f, p, h := observationFixture(t)
	s, ctx, org := f.store, f.ctx, f.organization
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	loc := map[string]string{"namespace": "lab", "cluster_id": "devlab", "workload_kind": "deployment", "workload_name": "app"}
	settings := domain.DestinationBindingSettings{DestinationType: domain.DestinationKubernetes, Enabled: true, Locator: loc}
	dest, err := s.CreateDestinationBinding(ctx, f.admin.ID, org, h.ServiceID, h.EnvironmentID, settings)
	must(err)
	h.Destination = domain.ObservedDestination{Type: domain.DestinationKubernetes, Locator: loc}
	h.Binding = &domain.ObservationBindingReference{ID: dest.ID, Revision: 1}
	const media = "application/vnd.oci.image.manifest.v1+json"
	create := func(letter, kind string, extra bool) domain.ObservationID {
		specs := []domain.ArtifactSpec{{Name: "app", Type: domain.ArtifactOCIImage, Digest: "sha256:" + strings.Repeat(letter, 64), MediaType: kind, Locator: map[string]string{"registry": "registry.example", "repository": "team/app"}}}
		if extra {
			other := specs[0]
			other.Name = "other"
			other.Digest = "sha256:" + strings.Repeat("f", 64)
			specs = append(specs, other)
		}
		commit := strings.Repeat(letter, 40)
		rel, err := s.CreateReleaseWithArtifacts(ctx, f.admin.ID, org, h.ServiceID, "", []domain.ReleaseSourceRegistration{{ServiceRepositoryID: f.link.ID, Commit: commit}}, specs)
		must(err)
		h.ExternalRunID = "app-" + letter
		h.Release = domain.ObservedRelease{ID: rel.ID}
		for _, spec := range specs {
			h.Release.Artifacts = append(h.Release.Artifacts, domain.ObservedArtifact{Name: spec.Name, Type: spec.Type, Digest: spec.Digest})
		}
		row, err := s.IngestDeploymentObservation(ctx, p, h, []domain.ObservationEventInput{observedEvent("start", 1, domain.ObservationStarted, time.Now().UTC(), domain.ObservationEventData{})})
		must(err)
		return row.Run.ID
	}
	legacy := create("1", media, false)
	h.ExpectedGitOpsCommit = strings.Repeat("c", 40)
	id := create("c", media, false)
	second := create("d", media, false)
	index := create("e", "application/vnd.oci.image.index.v1+json", false)
	multiple := create("9", media, true)
	var mode atomic.Int32
	var reads atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		if mode.Load() == 2 {
			w.WriteHeader(403)
			return
		}
		switch {
		case strings.Contains(r.URL.Path, "/applications/"):
			compared := `"destination":{"server":"https://kubernetes.default.svc","namespace":"lab"},"source":{"repoURL":"https://example.test/git","path":"manifests"}`
			fmt.Fprintf(w, `{"metadata":{"name":"test","namespace":"argo"},"spec":{"project":"default",%s},"status":{"sync":{"comparedTo":{%s},"status":"Synced","revision":%q},"health":{"status":"Healthy"}}}`, compared, compared, h.ExpectedGitOpsCommit)
		case strings.HasSuffix(r.URL.Path, "/app"):
			fmt.Fprint(w, `{"metadata":{"name":"app","namespace":"lab","uid":"u","generation":1,"resourceVersion":"1"},"spec":{"replicas":1,"template":{"spec":{"containers":[{"name":"main","image":"registry.example/team/app:tag"}]}}},"status":{"observedGeneration":1,"replicas":1,"updatedReplicas":1,"readyReplicas":1,"availableReplicas":1}}`)
		case strings.HasSuffix(r.URL.Path, "/replicasets"):
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"rs","namespace":"lab","uid":"r","ownerReferences":[{"apiVersion":"apps/v1","kind":"Deployment","name":"app","uid":"u","controller":true}]}}]}`)
		default:
			digest := strings.Repeat("c", 64)
			if mode.Load() == 1 {
				digest = strings.Repeat("d", 64)
			}
			fmt.Fprintf(w, `{"items":[{"metadata":{"name":"pod","namespace":"lab","uid":"p","ownerReferences":[{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"rs","uid":"r","controller":true}]},"status":{"phase":"Running","containerStatuses":[{"name":"main","imageID":"registry.example/team/app@sha256:%s","state":{"running":{}}}]}}]}`, digest)
		}
	}))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	b := kubecheck.Binding{Organization: org, Service: h.ServiceID, Environment: h.EnvironmentID, Destination: dest.ID, Cluster: "devlab", Namespace: "lab", Deployment: "app", Container: "main"}
	client, err := kubecheck.New(b, srv.URL, "fixture", roots)
	must(err)
	b.Cluster = "different"
	wrong, err := kubecheck.New(b, srv.URL, "fixture", roots)
	must(err)
	if _, err = s.CheckRuntime(ctx, id, wrong); err != domain.ErrNotFound {
		t.Fatal(err)
	}
	check := func(run domain.ObservationID, result, reason string) domain.RuntimeCheck {
		t.Helper()
		got, err := s.CheckRuntime(ctx, run, client)
		must(err)
		if got.Result != result || got.Reason != reason {
			t.Fatal(got)
		}
		return got
	}
	check(multiple, "inconclusive", "ambiguous_artifact")
	check(index, "inconclusive", "unresolved_digest")
	match := check(id, "confirmed", "all_running_match")
	if match.CheckedAt.IsZero() {
		t.Fatal("missing time")
	}
	mode.Store(1)
	check(id, "mismatch", "different_manifest")
	mode.Store(2)
	check(id, "unavailable", "denied")
	detail, err := s.GetVisibleDeploymentObservation(ctx, f.admin.ID, org, id)
	must(err)
	history := detail.RuntimeChecks
	if len(history) != 2 || history[0].Result != "unavailable" || history[1].Result != "confirmed" || !history[1].CheckedAt.Equal(match.CheckedAt) {
		t.Fatal(history)
	}
	if _, err = s.GetVisibleDeploymentObservation(ctx, f.noGrantUser.ID, org, id); err != domain.ErrNotFound {
		t.Fatal(err)
	}

	a := argo.Binding{Organization: org, Service: h.ServiceID, Environment: h.EnvironmentID, Namespace: "argo", Project: "default", Application: "test", Repository: "https://example.test/git", Path: "manifests", Origin: srv.URL}
	ac, err := argo.New(a, "fixture", roots)
	must(err)
	target := VerificationTarget{Argo: a, Kubernetes: client.Binding(), KubeOrigin: srv.URL}
	assertSkip := func(target VerificationTarget, reason string) {
		t.Helper()
		counts := func() [2]int64 {
			var n [2]int64
			must(s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM argo_checks WHERE run_id=$1),(SELECT count(*) FROM runtime_checks WHERE run_id=$1)`, id).Scan(&n[0], &n[1]))
			return n
		}
		before, n := counts(), reads.Load()
		skip, e := s.WithBaseline(ctx, target, func(b Selection) error {
			t.Fatal("skip entered provider callback")
			return nil
		})
		if e != nil || skip != reason || reads.Load() != n || counts() != before {
			t.Fatalf("expected %s without reads or writes, got %q %v", reason, skip, e)
		}
	}
	assertSkip(target, "missing_baseline")
	t.Run("explicit selection", func(t *testing.T) {
		mode.Store(0)
		if _, err = s.ResolveBaseline(ctx, target); err != domain.ErrNotFound {
			t.Fatal(err)
		}
		for _, invalid := range []domain.ObservationID{legacy, multiple} {
			if _, err = s.SelectBaseline(ctx, target, invalid); err != ErrBaseline {
				t.Fatal("accepted invalid inputs", err)
			}
		}
		bad := target
		bad.Kubernetes.Destination = "unrelated"
		if _, err = s.SelectBaseline(ctx, bad, id); err != domain.ErrNotFound {
			t.Fatal("wrong binding", err)
		}
		bad = target
		bad.Argo.Service = "wrong"
		if _, err = s.SelectBaseline(ctx, bad, id); err != ErrBaseline {
			t.Fatal("mixed scopes", err)
		}
		_, err = s.SelectBaseline(ctx, target, id)
		must(err)
		read := func(run domain.ObservationID) *domain.VerificationBaseline {
			detail, err := s.GetVisibleDeploymentObservation(ctx, f.admin.ID, org, run)
			must(err)
			if detail.Baseline == nil {
				t.Fatal("missing selection")
			}
			return detail.Baseline
		}
		if got := read(second); got.Observation != id || !got.NewerReport || got.Kubernetes.Result != "unchecked" {
			t.Fatal(got)
		}
		first, err := s.ResolveBaseline(ctx, target)
		must(err)
		ar, err := first.CheckArgo(ctx, s, ac)
		must(err)
		kr, err := first.CheckRuntime(ctx, s, client)
		must(err)
		passed, err := s.EvaluatePolicy(ctx, target)
		must(err)
		if passed.Verdict != "pass" || passed.Observation != id || !passed.Argo.CheckedAt.Equal(ar.CheckedAt) || !passed.Kubernetes.CheckedAt.Equal(kr.CheckedAt) {
			t.Fatal(passed)
		}
		foreign := target
		foreign.Kubernetes.Organization = "other"
		foreign.Argo.Organization = "other"
		if _, err = s.EvaluatePolicy(ctx, foreign); err != domain.ErrNotFound {
			t.Fatal("foreign scope", err)
		}
		foreign = target
		foreign.Kubernetes.Environment = "env_other"
		foreign.Argo.Environment = "env_other"
		if _, err = s.EvaluatePolicy(ctx, foreign); err != domain.ErrNotFound {
			t.Fatal("wrong environment", err)
		}
		mode.Store(2)
		_, err = first.CheckArgo(ctx, s, ac)
		must(err)
		_, err = first.CheckRuntime(ctx, s, client)
		must(err)
		later, err := s.EvaluatePolicy(ctx, target)
		must(err)
		if later.Verdict != "insufficient_evidence" || later.Argo.Reason != "unavailable" || later.Kubernetes.Reason != "unavailable" || later.Argo.EvidenceID == passed.Argo.EvidenceID {
			t.Fatal(later)
		}
		got := read(id)
		if got.Argo.Result != "denied" || got.Kubernetes.Result != "unavailable" || got.Argo.ConfirmedAt == nil || got.Kubernetes.ConfirmedAt == nil || !got.Argo.ConfirmedAt.Equal(ar.CheckedAt) || !got.Kubernetes.ConfirmedAt.Equal(kr.CheckedAt) {
			t.Fatal(got)
		}
		bad = target
		bad.Kubernetes.Container = "other"
		if _, err = s.EvaluatePolicy(ctx, bad); err != ErrTargetChanged {
			t.Fatal(err)
		}
		if _, err = s.ResolveBaseline(ctx, bad); err != ErrTargetChanged {
			t.Fatal(err)
		}
		_, err = s.SelectBaseline(ctx, target, second)
		must(err)
		_, err = first.CheckRuntime(ctx, s, client)
		must(err)
		if got = read(id); got.Observation != second || got.Kubernetes.CheckedAt != nil || got.Argo.Result != "unchecked" {
			t.Fatal(got)
		}
		_, err = s.SelectBaseline(ctx, target, id)
		must(err)
		again, err := s.EvaluatePolicy(ctx, target)
		must(err)
		if again.Baseline == passed.Baseline || again.Argo.Reason != "unchecked" || again.Kubernetes.Reason != "unchecked" {
			t.Fatal(again)
		}
		var prior PolicyRule
		must(s.pool.QueryRow(ctx, "SELECT argo_rule FROM policy_evaluations WHERE id=$1 AND verdict='pass'", passed.ID).Scan(&prior))
		if prior.EvidenceID != passed.Argo.EvidenceID || !prior.CheckedAt.Equal(ar.CheckedAt) {
			t.Fatal(prior)
		}
		if got = read(id); got.Kubernetes.Result != "unchecked" || got.Argo.ConfirmedAt != nil {
			t.Fatal(got)
		}
		if _, err = s.GetVisibleDeploymentObservation(ctx, f.noGrantUser.ID, org, id); err != domain.ErrNotFound {
			t.Fatal(err)
		}
	})

	t.Run("destination changes invalidate only the selection", func(t *testing.T) {
		mode.Store(0)
		handler, err := api.NewHandler(org, s, machineHTTPHumanAuth{admin: f.admin.ID, member: f.noGrantUser.ID})
		if err != nil {
			t.Fatal(err)
		}
		detail := func(actor string, want int) domain.VerificationBaseline {
			t.Helper()
			req := httptest.NewRequest(http.MethodGet, "/v1/deployment-observations/"+string(id), nil)
			req.Header.Set("Authorization", "Bearer "+actor)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != want {
				t.Fatalf("detail HTTP %d, want %d", w.Code, want)
			}
			var out struct {
				Baseline domain.VerificationBaseline `json:"baseline"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			return out.Baseline
		}
		if _, err = s.SelectBaseline(ctx, target, id); err != nil {
			t.Fatal(err)
		}
		selected, err := s.ResolveBaseline(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = selected.CheckArgo(ctx, s, ac); err != nil {
			t.Fatal(err)
		}
		if _, err = selected.CheckRuntime(ctx, s, client); err != nil {
			t.Fatal(err)
		}
		t.Run("lock spans both providers and releases on failure", func(t *testing.T) {
			skip, e := s.WithBaseline(ctx, target, func(b Selection) error {
				assertSkip(target, "overlap")
				other := target
				other.Argo.Environment = "env_other"
				other.Kubernetes.Environment = "env_other"
				assertSkip(other, "missing_baseline")
				mode.Store(2)
				a, err := b.CheckArgo(ctx, s, ac)
				mode.Store(0)
				if err != nil || a.Result != "denied" {
					t.Fatal(a, err)
				}
				assertSkip(target, "overlap")
				k, err := b.CheckRuntime(ctx, s, client)
				if err != nil || k.Result != "confirmed" {
					t.Fatal(k, err)
				}
				assertSkip(target, "overlap")
				return domain.ErrNotFound // callback errors must never become resolution skips
			})
			if skip != "" || e != domain.ErrNotFound {
				t.Fatal(skip, e)
			}
			skip, e = s.WithBaseline(ctx, target, func(b Selection) error { _, err := b.CheckArgo(ctx, s, ac); return err })
			if skip != "" || e != nil {
				t.Fatal(skip, e)
			}
		})
		n := reads.Load()
		checkSummary := func(want domain.VerificationBaseline) {
			t.Helper()
			// Compare both HTTP projections after JSON decoding. A database
			// timestamp can have a distinct Go location for the same instant.
			req := httptest.NewRequest(http.MethodGet, "/v1/service-summaries?range=7d&service_id="+string(h.ServiceID), nil)
			req.Header.Set("Authorization", "Bearer synthetic-admin")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			var page domain.ServiceSummaryPage
			if e := json.Unmarshal(w.Body.Bytes(), &page); w.Code != 200 || e != nil || len(page.Items) != 1 {
				t.Fatalf("summary HTTP %d: %v", w.Code, e)
			}
			for _, env := range page.Items[0].Environments {
				if env.ID == h.EnvironmentID {
					if !reflect.DeepEqual(env.Baseline, &want) {
						t.Fatalf("summary differs from detail: %+v vs %+v", env.Baseline, want)
					}
					return
				}
			}
			t.Fatal("missing environment")
		}
		before := detail("synthetic-admin", 200)
		checkSummary(before)
		if before.DestinationStatus != "eligible" || before.Argo.Result != "confirmed" || before.Kubernetes.Result != "confirmed" || before.Argo.ConfirmedAt == nil || before.Kubernetes.ConfirmedAt == nil {
			t.Fatalf("initial: %+v", before)
		}
		invalid := func(status string) {
			assertSkip(target, "destination_"+status)
			decision, err := s.EvaluatePolicy(ctx, target)
			if err != nil || decision.Verdict != "insufficient_evidence" || decision.Argo.Reason != "baseline_needs_review_"+status || decision.Kubernetes.Reason != decision.Argo.Reason {
				t.Fatal(decision, err)
			}
			t.Helper()
			if _, err := s.ResolveBaseline(ctx, target); err != domain.ErrNotFound {
				t.Fatalf("resolved %s: %v", status, err)
			}
			if _, err := s.SelectBaseline(ctx, target, id); err != domain.ErrNotFound {
				t.Fatalf("reselected %s: %v", status, err)
			}
			want := before
			want.DestinationStatus = status
			checkSummary(want)
			if got := detail("synthetic-admin", 200); !reflect.DeepEqual(got, want) {
				t.Fatalf("unexpected baseline after %s: %+v", status, got)
			}
			if got := detail("synthetic-member", 404); got.Observation != "" {
				t.Fatal("exposed baseline")
			}
			if n != reads.Load() {
				t.Fatal("unexpected provider read")
			}
		}
		if _, err = s.DisableDestinationBinding(ctx, f.admin.ID, org, dest.ID, 1); err != nil {
			t.Fatal(err)
		}
		invalid("disabled")
		if _, err = s.ReviseDestinationBinding(ctx, f.admin.ID, org, dest.ID, 2, settings); err != nil {
			t.Fatal(err)
		}
		invalid("revision_changed")
		h.Binding.Revision = 3
		fresh := create("2", media, false)
		if _, err = s.SelectBaseline(ctx, target, fresh); err != nil {
			t.Fatal(err)
		}
		if got := detail("synthetic-admin", 200); got.Observation != fresh || got.DestinationStatus != "eligible" || got.Argo.Result != "unchecked" || got.Kubernetes.Result != "unchecked" {
			t.Fatalf("fresh baseline: %+v", got)
		}
	})
}
