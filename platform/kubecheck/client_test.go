package kubecheck

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReplicaEvidence(t *testing.T) {
	sha := "sha256:" + strings.Repeat("a", 64)
	id := "docker.io/team/app@" + sha
	other := "docker.io/team/app@sha256:" + strings.Repeat("b", 64)
	for _, tc := range []struct{ name, result, reason string }{
		{"match", "confirmed", "all_running_match"},
		{"mixed", "rollout", "mixed_digests"},
		{"unrelated", "confirmed", "all_running_match"},
		{"terminating", "confirmed", "all_running_match"},
		{"zero", "inconclusive", "no_replicas"},
		{"missing", "inconclusive", "missing_or_unsupported_identity"},
		{"duplicate", "inconclusive", "missing_or_unsupported_identity"},
		{"bare", "inconclusive", "missing_or_unsupported_identity"},
		{"config", "inconclusive", "missing_or_unsupported_identity"},
		{"different", "inconclusive", "unresolved_digest"},
		{"updating", "rollout", "replicas_transitioning"},
		{"incomplete", "inconclusive", "incomplete_inventory"},
		{"denied", "unavailable", "denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			desired := 2
			if tc.name == "zero" {
				desired = 0
			}
			updated := desired
			if tc.name == "updating" {
				updated--
			}
			first, second := id, "docker-pullable://"+id
			switch tc.name {
			case "mixed":
				second = other
			case "missing":
				second = ""
			case "bare":
				second = sha
			case "config":
				second = "containerd://" + sha
			case "different":
				first, second = other, other
			}
			makePod := func(name, parent, image string, terminating bool) any {
				m := map[string]any{"name": name, "namespace": "lab", "uid": name, "labels": map[string]string{"app": "same"}, "ownerReferences": []any{map[string]any{"apiVersion": "apps/v1", "controller": true, "kind": "ReplicaSet", "name": parent, "uid": parent}}}
				if terminating {
					m["deletionTimestamp"] = "2026-01-01T00:00:00Z"
				}
				ctr := map[string]any{"name": "app", "imageID": image, "state": map[string]any{"running": struct{}{}}}
				statuses := []any{ctr, map[string]any{"name": "sidecar", "imageID": other}}
				if tc.name == "duplicate" {
					statuses = append(statuses, ctr)
				}
				return map[string]any{"metadata": m, "status": map[string]any{"phase": "Running", "containerStatuses": statuses}}
			}
			pods := []any{makePod("first", "rs", first, false), makePod("second", "rs", second, false)}
			if tc.name == "zero" {
				pods = []any{}
			}
			if tc.name == "terminating" {
				pods = append(pods, makePod("old", "rs", other, true))
			}
			if tc.name == "unrelated" {
				pods = append(pods, makePod("foreign", "foreign", other, false))
			}
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("unexpected request")
				}
				if tc.name == "denied" {
					http.Error(w, "private response", 403)
					return
				}
				switch r.URL.RequestURI() {
				case "/apis/apps/v1/namespaces/lab/deployments/example":
					fmt.Fprintf(w, `{"metadata":{"namespace":"lab","name":"example","uid":"dep","generation":1,"resourceVersion":"42"},"spec":{"replicas":%d,"template":{"spec":{"containers":[{"name":"app","image":%q}]}}},"status":{"observedGeneration":1,"replicas":2,"updatedReplicas":%d,"readyReplicas":2,"availableReplicas":2}}`, desired, id, updated)
				case "/apis/apps/v1/namespaces/lab/replicasets?limit=100":
					fmt.Fprint(w, `{"items":[{"metadata":{"name":"rs","uid":"rs","namespace":"lab","ownerReferences":[{"apiVersion":"apps/v1","kind":"Deployment","uid":"dep","name":"example","controller":true}]}},{"metadata":{"name":"foreign","uid":"foreign","namespace":"lab","ownerReferences":[{"apiVersion":"apps/v1","kind":"Deployment","uid":"old","name":"example","controller":true}]}}]}`)
				case "/api/v1/namespaces/lab/pods?limit=100":
					next := ""
					if tc.name == "incomplete" {
						next = "more"
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]string{"continue": next}, "items": pods})
				default:
					t.Error("unexpected path")
				}
			}))
			defer srv.Close()
			roots := x509.NewCertPool()
			roots.AddCert(srv.Certificate())
			c, err := New(Binding{Organization: "org", Service: "service", Environment: "env", Destination: "binding", Cluster: "test", Namespace: "lab", Deployment: "example", Container: "app"}, srv.URL, "fixture", roots)
			if err != nil {
				t.Fatal(err)
			}
			got := c.Check(t.Context(), sha)
			if got.Result != tc.result || got.Reason != tc.reason || tc.name == "terminating" && got.Terminating != 1 {
				t.Fatalf("%+v", got)
			}
		})
	}
}
