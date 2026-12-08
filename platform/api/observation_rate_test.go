package api

import (
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestObservationRateLimiter(t *testing.T) {
	now := time.Unix(100, 0)
	l := newObservationRateLimiter(2, 2, time.Minute, func() time.Time { return now })
	p := domain.MachinePrincipal{OrganizationID: "org", MachineIdentityID: "machine", CredentialID: "first"}
	if ok, _ := l.allow(p); !ok {
		t.Fatal("first request denied")
	}
	p.CredentialID = "rotated"
	if ok, _ := l.allow(p); !ok {
		t.Fatal("second request denied")
	}
	if ok, retry := l.allow(p); ok || retry != 60 {
		t.Fatal("rotation reset window")
	}
	p.OrganizationID = "different"
	if ok, _ := l.allow(p); !ok {
		t.Fatal("independent organization denied")
	}
	p.MachineIdentityID = "other"
	if ok, _ := l.allow(p); ok {
		t.Fatal("unbounded keys")
	}
	now = now.Add(time.Minute)
	if ok, _ := l.allow(p); !ok {
		t.Fatal("expired window not reclaimed")
	}
}
func TestObservationListQuery(t *testing.T) {
	for _, invalid := range []string{"limit=0", "limit=101", "limit=1&limit=2", "stale=1", "state=bogus", "after=not-a-cursor", "since=yesterday", "organization_id=other", "binding_id="} {
		if _, err := parseObservationQuery(invalid); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
	q, err := parseObservationQuery("limit=8&state=disputed&destination_type=aws-ecs&stale=false&service_id=svc_example")
	if err != nil || q.Limit != 8 || q.State != domain.ObservationDisputed || q.Stale == nil || *q.Stale || q.ServiceID != "svc_example" {
		t.Fatalf("query=%+v err=%v", q, err)
	}
}

func TestObservationReceiptAndCorrelationFilters(t *testing.T) {
	q, err := parseObservationQuery("release_match=not_matched&destination_type=kubernetes&since=2026-12-01T00:00:00Z&until=2026-12-02T00:00:00Z")
	if err != nil || q.ReleaseMatch != "not_matched" || q.DestinationType != domain.DestinationKubernetes || q.Since == nil || q.Until == nil {
		t.Fatalf("%+v %v", q, err)
	}
	for _, raw := range []string{"release_match=unknown", "release_match=matched&release_match=unmatched", "until=bad", "since=2026-12-02T00:00:00Z&until=2026-12-01T00:00:00Z", "since=2026-12-01T00:00:00Z&until=2026-12-01T00:00:00Z"} {
		if _, err := parseObservationQuery(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
