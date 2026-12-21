//go:build integration

package postgres

import (
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	id := create("c", media, false)
	create("d", media, false)
	index := create("e", "application/vnd.oci.image.index.v1+json", false)
	multiple := create("9", media, true)
	var mode atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode.Load() == 2 {
			w.WriteHeader(403)
			return
		}
		switch {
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
}
