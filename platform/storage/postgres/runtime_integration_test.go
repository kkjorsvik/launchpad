//go:build integration

package postgres

import (
	"crypto/x509"
	"encoding/json"
	"errors"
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
	slot := time.Now().UTC().Truncate(time.Minute).Add(-10 * time.Minute)
	skipTick := func(reason string) {
		t.Helper()
		result, err := s.RunPolicyTick(ctx, target, slot)
		if err != nil || result.Status != "skipped" || result.Reason != reason || result.Decision != nil {
			t.Fatal(result, err)
		}
	}
	testScheduleWindow(t, ctx, s, target)
	skipTick("missing_baseline")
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

	t.Run("policy configuration revisions", func(t *testing.T) {
		mode.Store(0)
		if _, err := s.SelectBaseline(ctx, target, id); err != nil {
			t.Fatal(err)
		}
		selection, err := s.ResolveBaseline(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = selection.CheckArgo(ctx, s, ac); err != nil {
			t.Fatal(err)
		}
		if _, err = selection.CheckRuntime(ctx, s, client); err != nil {
			t.Fatal(err)
		}
		// Age only the two isolated fixture rows.
		for _, table := range []string{"argo_checks", "runtime_checks"} {
			if _, err = s.pool.Exec(ctx, "UPDATE "+table+" SET checked_at=now()-interval '5 minutes' WHERE baseline_id=$1", selection.id); err != nil {
				t.Fatal(err)
			}
		}
		n := reads.Load()
		evaluate := func(rev int64, argo, kube string) PolicyEvaluation {
			t.Helper()
			d, err := s.EvaluatePolicy(ctx, target)
			if err != nil || d.Argo.Reason != argo || d.Kubernetes.Reason != kube {
				t.Fatal(d, err)
			}
			if rev == 0 && d.ConfigurationRevision != nil || rev > 0 && (d.ConfigurationRevision == nil || *d.ConfigurationRevision != rev) {
				t.Fatal(d)
			}
			return d
		}
		skipTick("schedule_disabled")
		must(s.SetPolicySchedule(ctx, target, true))
		skipTick("never_configured")
		manual := evaluate(0, "confirmed", "confirmed")
		enable := func(expected int64, a, k time.Duration) {
			t.Helper()
			c, err := s.ConfigurePolicy(ctx, target, expected, true, a, k)
			if err != nil || c.Revision != expected+1 || !c.Enabled {
				t.Fatal(c, err)
			}
		}
		enable(0, time.Hour, time.Hour)
		for _, stmt := range []string{"UPDATE policy_configurations SET enabled=false", "DELETE FROM policy_configurations"} {
			if _, err := s.pool.Exec(ctx, stmt); err == nil || !strings.Contains(err.Error(), "append-only") {
				t.Fatal("revision mutation", err)
			}
		}
		first := evaluate(1, "confirmed", "confirmed")
		recheck := testPromotion(t, f, domain.PolicyQuery{Service: h.ServiceID, Environment: h.EnvironmentID}, first)
		enable(1, time.Minute, time.Hour)
		second := evaluate(2, "stale", "confirmed")
		recheck("configuration_changed")
		if first.Verdict != "pass" || second.Verdict != "insufficient_evidence" || first.Argo.EvidenceID != second.Argo.EvidenceID || first.Kubernetes.EvidenceID != second.Kubernetes.EvidenceID {
			t.Fatal(first, second)
		}
		enable(2, time.Hour, time.Minute)
		evaluate(3, "confirmed", "stale")
		for _, change := range []func(*VerificationTarget){
			func(b *VerificationTarget) { b.Kubernetes.Organization = "other"; b.Argo.Organization = "other" },
			func(b *VerificationTarget) { b.Kubernetes.Service = "svc_other"; b.Argo.Service = "svc_other" },
			func(b *VerificationTarget) { b.Kubernetes.Environment = "env_other"; b.Argo.Environment = "env_other" },
			func(b *VerificationTarget) { b.Kubernetes.Container = "other" },
		} {
			other := target
			change(&other)
			if h, err := s.PolicyHistory(ctx, other); err == nil || len(h) != 0 {
				t.Fatal("scope leaked", h)
			}
			if _, err := s.ConfigurePolicy(ctx, other, 3, false, 0, 0); err == nil {
				t.Fatal("wrong scope changed configuration")
			}
			if _, err := s.EvaluatePolicy(ctx, other); err == nil {
				t.Fatal("wrong scope evaluated")
			}
		}
		results := make(chan error, 2)
		for i := 0; i < 2; i++ {
			go func() { _, e := s.ConfigurePolicy(ctx, target, 3, false, 0, 0); results <- e }()
		}
		a, b := <-results, <-results
		if a == nil {
			a, b = b, a
		}
		if !errors.Is(a, domain.ErrConflict) || b != nil {
			t.Fatal(a, b)
		}
		if _, err = s.EvaluatePolicy(ctx, target); err != ErrPolicyDisabled {
			t.Fatal(err)
		}
		skipTick("policy_disabled")
		enable(4, time.Hour, time.Hour)
		evaluate(5, "confirmed", "confirmed")
		history, err := s.PolicyHistory(ctx, target)
		if err != nil || len(history) != 5 || history[1].Enabled || history[1].Revision != 4 || history[4].Revision != 1 {
			t.Fatal(history, err)
		}
		handler, err := api.NewHandler(org, s, machineHTTPHumanAuth{admin: f.admin.ID, member: f.noGrantUser.ID})
		must(err)
		path := "/v1/policy-decisions?service_id=" + string(h.ServiceID) + "&environment_id=" + string(h.EnvironmentID)
		page := func(actor, suffix string, status int) domain.PolicyPage {
			t.Helper()
			req := httptest.NewRequest("GET", path+suffix, nil)
			req.Header.Set("Authorization", "Bearer "+actor)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != status {
				t.Fatalf("%s got %d: %s", suffix, w.Code, w.Body)
			}
			var out domain.PolicyPage
			must(json.Unmarshal(w.Body.Bytes(), &out))
			return out
		}
		const admin = "synthetic-admin"
		firstPage := page(admin, "&limit=2", 200)
		if firstPage.Next == nil || len(firstPage.Items) != 2 || firstPage.Configuration.Revision != 5 || *firstPage.Baseline != manual.Baseline {
			t.Fatal(firstPage)
		}
		cursor := "&after=" + *firstPage.Next
		page("synthetic-member", cursor, 404)
		page(admin, cursor+"&observation_id="+string(legacy), 404)
		page(admin, "&observation_id=unknown", 404)
		for _, bad := range []string{"&limit=101", "&limit=0", "&after=-1", "&service_id=other", "&evaluate=true"} {
			page(admin, bad, 400)
		}
		rest := page(admin, cursor+"&observation_id="+string(manual.Observation), 200)
		if len(rest.Items) != 6 || rest.Next != nil ||
			rest.Items[0].ID != second.ID || rest.Items[0].ArgoSeconds != 60 || rest.Items[0].KubernetesSeconds != 3600 ||
			rest.Items[1].ID != first.ID || rest.Items[2].ConfigurationRevision != nil ||
			rest.Items[2].ArgoSeconds != 1800 || rest.Items[2].Argo.EvidenceID != manual.Argo.EvidenceID ||
			rest.Items[3].Baseline == manual.Baseline || rest.Items[3].Argo.EvidenceID != 0 {
			t.Fatal(rest)
		}
		var revisions []int64
		err = s.pool.QueryRow(ctx, `SELECT array_agg(coalesce(configuration_revision,0) ORDER BY id) FROM policy_evaluations WHERE baseline_id=$1`, manual.Baseline).Scan(&revisions)
		if err != nil || !reflect.DeepEqual(revisions, []int64{0, 1, 2, 3, 5}) || reads.Load() != n {
			t.Fatal(revisions, err)
		}
	})
	t.Run("scheduled policy", func(t *testing.T) {
		n := reads.Load()
		testPolicyTicks(t, ctx, s, target, slot)
		manual, err := s.EvaluatePolicy(ctx, target)
		must(err)
		q := domain.PolicyQuery{Service: h.ServiceID, Environment: h.EnvironmentID, Limit: 1}
		p, err := s.VisiblePolicyDecisions(ctx, f.admin.ID, org, q)
		must(err)
		if p.Schedule == nil || p.Schedule.State != "disabled" || p.Schedule.Last == nil || p.Schedule.Last.ScheduledFor == nil ||
			p.Items[0].ID != manual.ID || p.Schedule.Last.ID == manual.ID || len(p.Schedule.Activity) > 20 {
			t.Fatal(p)
		}
		testDecisionLookup(t, f, q, p.Items[0], *p.Schedule.Last)
		found := map[string]bool{}
		for _, a := range p.Schedule.Activity {
			if a.Slot.Equal(slot) {
				found[a.Status] = true
			}
		}
		for _, status := range []string{"failed", "recorded", "duplicate"} {
			if !found[status] {
				t.Fatal(status, p.Schedule.Activity)
			}
		}
		q.After = manual.ID
		next, err := s.VisiblePolicyDecisions(ctx, f.admin.ID, org, q)
		must(err)
		if !reflect.DeepEqual(p.Schedule, next.Schedule) {
			t.Fatal("schedule changed with cursor")
		}
		if _, err = s.VisiblePolicyDecisions(ctx, f.noGrantUser.ID, org, q); !errors.Is(err, domain.ErrNotFound) {
			t.Fatal(err)
		}
		q.Observation = manual.Observation
		next, err = s.VisiblePolicyDecisions(ctx, f.admin.ID, org, q)
		must(err)
		if next.Schedule != nil {
			t.Fatal("pair status exposed on observation page")
		}
		if reads.Load() != n {
			t.Fatal("policy tick contacted provider")
		}
	})
	t.Run("advisory follows only current evidence and selection", func(t *testing.T) {
		mode.Store(0)
		_, err := s.SelectBaseline(ctx, target, id)
		must(err)
		selection, err := s.ResolveBaseline(ctx, target)
		must(err)
		get, reader, _, _ := policyClient(t, f, domain.PolicyQuery{Service: h.ServiceID, Environment: h.EnvironmentID}, "advisory history")
		evaluate := func() PolicyEvaluation {
			d, err := s.EvaluatePolicy(ctx, target)
			must(err)
			return d
		}
		check := func(d PolicyEvaluation, result, reason string) {
			t.Helper()
			before := reads.Load()
			path := fmt.Sprintf("/v1/machine/promotion-advisory?service_id=%s&source_environment_id=%s&decision_id=%d&configuration_revision=%d&digest=sha256:%s", h.ServiceID, h.EnvironmentID, d.ID, *d.ConfigurationRevision, strings.Repeat("c", 64))
			var a domain.PromotionAdvisory
			must(json.Unmarshal([]byte(get(reader, path, 200)), &a))
			if a.Result != result || a.Reason != reason || a.Decision.Verdict != d.Verdict || reads.Load() != before {
				t.Fatal(a)
			}
		}
		check(evaluate(), "insufficient_evidence", "argo_missing_evidence")
		_, err = selection.CheckArgo(ctx, s, ac)
		must(err)
		_, err = selection.CheckRuntime(ctx, s, client)
		must(err)
		pass := evaluate()
		check(pass, "pass", "recorded_pass")
		mode.Store(1)
		_, err = selection.CheckRuntime(ctx, s, client)
		must(err)
		mode.Store(0)
		check(pass, "insufficient_evidence", "evidence_changed")
		failed := evaluate()
		check(failed, "fail", "recorded_fail")
		_, err = s.SelectBaseline(ctx, target, id)
		must(err)
		check(failed, "insufficient_evidence", "baseline_changed")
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
