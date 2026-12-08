package api

import "testing"

func TestReportingDiagnosticsQuery(t *testing.T) {
	q, err := parseReportingDiagnosticsQuery("service_id=svc_1&environment_id=env_1&limit=100&after=cred_1")
	if err != nil || q.Limit != 100 || q.ServiceID != "svc_1" || q.EnvironmentID != "env_1" || q.After != "cred_1" {
		t.Fatalf("%+v %v", q, err)
	}
	for _, raw := range []string{"", "service_id=svc_1", "service_id=&environment_id=env_1", "service_id=svc_1&environment_id=env_1&limit=0", "service_id=svc_1&environment_id=env_1&limit=101", "service_id=svc_1&environment_id=env_1&after=foo%2Fbar", "service_id=svc_1&environment_id=env_1&organization_id=x", "service_id=svc_1&service_id=svc_2&environment_id=env_1", "service_id=%ZZ&environment_id=env_1"} {
		if _, err := parseReportingDiagnosticsQuery(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
func TestReportingDiagnosticsHumanBoundary(t *testing.T) {
	path := "/v1/machine-identities/machine_1/reporting-diagnostics?service_id=svc_1&environment_id=env_1"
	for _, token := range []string{"", "lpm1.synthetic", workerToken} {
		f := newFixture(t)
		w := f.do(req{method: "GET", path: path, header: map[string]string{"Authorization": "Bearer " + token}})
		if w.Code != 401 || f.repo.loadCount() != 0 {
			t.Fatalf("status %d", w.Code)
		}
	}
	f := newFixture(t)
	if w := f.do(req{method: "GET", path: path, user: userViewer}); w.Code != 403 {
		t.Fatalf("member status %d", w.Code)
	}
	if w := f.do(req{method: "GET", path: path, user: userAdmin}); w.Code != 503 {
		t.Fatalf("unsupported repo status %d", w.Code)
	}
}
