package woodpecker

import (
	"crypto/sha256"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestReviewedPush(t *testing.T) {
	var leaked atomic.Int32
	trap := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
	defer trap.Close()
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte("org/site:7:deploy")))
	sha := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name, result, status string
		calls                int32
	}{
		{"success", "confirmed", "success", 2}, {"failure", "confirmed", "failure", 2}, {"running", "pending", "running", 2},
		{"trigger", "confirmed", "success", 2}, {"no trigger", "ambiguous", "", 0}, {"trigger restart", "ambiguous", "", 2},
		{"legacy", "ambiguous", "", 0}, {"attempt", "ambiguous", "", 0}, {"gitops", "ambiguous", "", 0},
		{"unknown source", "ambiguous", "", 0}, {"instance", "mismatched", "", 0}, {"repo", "mismatched", "", 0},
		{"hash", "mismatched", "", 0}, {"latest", "mismatched", "", 0}, {"wrong repo", "mismatched", "", 1},
		{"missing", "ambiguous", "", 2}, {"null", "ambiguous", "", 2}, {"restart", "ambiguous", "", 2},
		{"parent", "ambiguous", "", 2}, {"manual", "ambiguous", "", 2}, {"sha", "mismatched", "", 2},
		{"number", "mismatched", "", 2}, {"denied", "unavailable", "", 1}, {"redirect", "unavailable", "", 1},
		{"oversize", "unavailable", "", 2}, {"broken", "unavailable", "", 2}, {"unexpected", "ambiguous", "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture" || r.URL.RawQuery != "" {
					t.Error("unexpected request")
				}
				switch r.URL.Path {
				case "/api/repos/3":
					switch tc.name {
					case "wrong repo":
						fmt.Fprint(w, `{"id":3,"full_name":"org/other"}`)
					case "denied":
						http.Error(w, "private", 403)
					case "redirect":
						http.Redirect(w, r, trap.URL, 302)
					default:
						fmt.Fprint(w, `{"id":3,"full_name":"org/site"}`)
					}
				case "/api/repos/3/pipelines/7":
					counter := `,"rerun_count":0`
					parent, number, event, commit, status := 0, 7, "push", sha, "success"
					switch tc.name {
					case "missing":
						counter = ""
					case "null":
						counter = `,"rerun_count":null`
					case "restart", "trigger restart":
						counter = `,"rerun_count":1`
					case "parent":
						parent = 4
					case "manual":
						event = "manual"
					case "sha":
						commit = strings.Repeat("c", 40)
					case "number":
						number = 9
					case "failure", "running", "unexpected":
						status = tc.name
					case "oversize":
						fmt.Fprint(w, strings.Repeat(" ", 1<<20))
					case "broken":
						fmt.Fprint(w, "{")
						return
					}
					fmt.Fprintf(w, `{"id":101,"number":%d,"event":%q,"parent":%d,"commit":%q,"status":%q%s}`, number, event, parent, commit, status, counter)
				default:
					t.Error("unexpected route")
				}
			}))
			defer srv.Close()
			roots := x509.NewCertPool()
			roots.AddCert(srv.Certificate())
			roots.AddCert(trap.Certificate())
			b := Binding{Origin: srv.URL, Organization: "org", Service: "svc", Environment: "dev", Instance: "ci", Job: "deploy", Repository: "org/site", RepositoryID: 3, DirectPush: true}
			if strings.Contains(tc.name, "trigger") {
				b.DirectPush, b.GitOpsPush = false, true
			}
			c, err := New(b, "fixture", roots)
			if err != nil {
				t.Fatal(err)
			}
			h := domain.ObservationHeader{ServiceID: b.Service, EnvironmentID: b.Environment, Source: domain.MachineSource{System: "woodpecker", Instance: b.Instance}, Job: b.Job, Attempt: 1, ExternalRunID: sum, Pipeline: &domain.ExternalPipelineReference{Repository: b.Repository, Number: "7", URL: trap.URL}}
			expected := sha
			switch tc.name {
			case "trigger", "trigger restart", "no trigger":
				h.ExpectedGitOpsCommit = strings.Repeat("e", 40)
				if tc.name != "no trigger" {
					h.PipelineTriggerCommit = sha
					expected = strings.Repeat("f", 40)
				}
			case "legacy":
				h.Pipeline = nil
			case "attempt":
				h.Attempt = 2
			case "gitops":
				h.ExpectedGitOpsCommit = sha
			case "unknown source":
				expected = ""
			case "instance":
				h.Source.Instance = "other"
			case "repo":
				h.Pipeline.Repository = "org/other"
			case "hash":
				h.ExternalRunID = "wrong"
			case "latest":
				h.Pipeline.Number = "latest"
			}
			v := c.Check(t.Context(), h, expected)
			if v.Result != tc.result || v.Status != tc.status || calls.Load() != tc.calls || leaked.Load() != 0 {
				t.Fatalf("%+v calls=%d leaked=%d", v, calls.Load(), leaked.Load())
			}
		})
	}
}

func TestOperatorBinding(t *testing.T) {
	b := Binding{Organization: "org", Service: "svc", Environment: "dev", Instance: "ci", Job: "deploy", Repository: "org/site", RepositoryID: 3, DirectPush: true}
	for _, u := range []string{"http://ci", "https://user@ci", "https://ci?query", "https://ci/#frag", "https://ci/../bad"} {
		b.Origin = u
		if _, err := New(b, "fixture", nil); err == nil {
			t.Fatal(u)
		}
	}
	b.Origin = "https://ci"
	b.DirectPush = false
	if _, err := New(b, "fixture", nil); err == nil {
		t.Fatal("unreviewed lane")
	}
}
