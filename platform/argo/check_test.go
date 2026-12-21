package argo

import (
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRead(t *testing.T) {
	sha := strings.Repeat("a", 40)
	const comparison = `"destination":{"server":"https://kubernetes.default.svc","namespace":"test"},"source":{"repoURL":"https://git.example/site","path":"apps"}`
	good := fmt.Sprintf(`{"metadata":{"name":"site","namespace":"argo"},"spec":{"project":"default",%s},"status":{"sync":{"comparedTo":{%s},"status":"Synced","revision":%q},"health":{"status":"Degraded"}}}`, comparison, comparison, sha)
	for _, tc := range []struct{ label, from, to, want string }{
		{"exact even when degraded", "", "", "confirmed"},
		{"other comparison", `"Synced","revision":"` + sha, `"OutOfSync","revision":"` + strings.Repeat("b", 40), "mismatch"},
		{"pending", "Synced", "OutOfSync", "pending"},
		{"unknown", "Synced", "Unknown", "incomplete"},
		{"abbreviated", sha, sha[:7], "incomplete"},
		{"wrong app", "\"name\":\"site\"", "\"name\":\"other\"", "incomplete"},
		{"old comparison", `"path":"apps"`, `"path":"other"`, "incomplete"},
		{"multiple sources", `"project"`, `"sources":[{}],"project"`, "ambiguous"},
		{"multiple revisions", `"revision"`, `"revisions":["x"],"revision"`, "ambiguous"},
		{"stale error", `"health"`, `"conditions":[{"type":"ComparisonError"}],"health"`, "incomplete"},
		{"missing revision", sha, "", "incomplete"},
		{"new revision", sha, strings.Repeat("b", 40), "mismatch"},
		{"redirect", "", "", "unavailable"},
		{"malformed", good, "secret upstream failure", "incomplete"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.RequestURI() != "/api/v1/applications/site?appNamespace=argo&project=default" || r.Header.Get("Authorization") != "Bearer sample" {
					t.Error("unexpected request")
				}
				if tc.label == "redirect" {
					http.Redirect(w, r, "/other", 302)
					return
				}
				fmt.Fprint(w, strings.Replace(good, tc.from, tc.to, 1))
			}))
			defer server.Close()
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			client, err := New(Binding{Organization: "o", Service: "s", Environment: "e", Origin: server.URL, Application: "site", Namespace: "argo", Project: "default", Repository: "https://git.example/site", Path: "apps"}, "sample", roots)
			if err != nil {
				t.Fatal(err)
			}
			result := client.Check(t.Context(), sha)
			if result.Result != tc.want || tc.want == "confirmed" && result.Health != "Degraded" {
				t.Fatal(result)
			}
		})
	}
}
