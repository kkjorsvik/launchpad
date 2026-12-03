package operational

import (
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// PoolStats is a numeric snapshot only. No database configuration or SQL is
// available to the exporter.
type PoolStats struct {
	Max, Total, Acquired, Idle, Constructing  int32
	Acquires, EmptyAcquires, CanceledAcquires int64
	AcquireDuration                           time.Duration
}

var statusNames = [...]string{"200", "201", "2xx_other", "3xx", "401", "403", "409", "429", "4xx_other", "500", "503", "5xx_other", "other"}

func statusIndex(code int) int {
	switch code {
	case 200:
		return 0
	case 201:
		return 1
	case 401:
		return 4
	case 403:
		return 5
	case 409:
		return 6
	case 429:
		return 7
	case 500:
		return 9
	case 503:
		return 10
	}
	switch code / 100 {
	case 2:
		return 2
	case 3:
		return 3
	case 4:
		return 8
	case 5:
		return 11
	default:
		return 12
	}
}

var readinessResults = [...]string{"ready", "unavailable", "timeout", "draining"}
var durationBounds = [...]time.Duration{5 * time.Millisecond, 25 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, time.Second, 5 * time.Second, 30 * time.Second}

type durationMetric struct {
	Count   uint64
	Nanos   uint64
	Buckets [len(durationBounds)]uint64
}
type snapshot struct {
	Inflight  int64
	Requests  [routeCount][len(statusNames)]uint64
	Durations [routeCount]durationMetric
	Readiness [len(readinessResults)]uint64
	Ready     bool
	Draining  bool
	LastProbe int64
}
type Metrics struct {
	mu     sync.Mutex
	values snapshot
	pool   func() PoolStats
}

func newMetrics(pool func() PoolStats) *Metrics { return &Metrics{pool: pool} }
func (m *Metrics) begin()                       { m.mu.Lock(); m.values.Inflight++; m.mu.Unlock() }
func (m *Metrics) finish(r route, status int, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values.Inflight--
	m.values.Requests[r][statusIndex(status)]++
	h := &m.values.Durations[r]
	h.Count++
	h.Nanos += uint64(max(d, 0))
	for i, b := range durationBounds {
		if d <= b {
			h.Buckets[i]++
		}
	}
}
func (m *Metrics) recordReadiness(result string, ready bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, name := range readinessResults {
		if name == result {
			m.values.Readiness[i]++
			break
		}
	}
	m.values.Ready = ready && !m.values.Draining
	m.values.LastProbe = time.Now().Unix()
}
func (m *Metrics) setDraining() {
	m.mu.Lock()
	m.values.Draining = true
	m.values.Ready = false
	m.mu.Unlock()
}
func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.EscapedPath() != "/metrics" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(405)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	m.mu.Lock()
	s := m.values
	m.mu.Unlock()
	m.render(w, s)
}
func (m *Metrics) render(w io.Writer, s snapshot) {
	fmt.Fprintln(w, "# TYPE launchpad_http_requests_total counter")
	for r, name := range routeNames {
		for i, status := range statusNames {
			fmt.Fprintf(w, "launchpad_http_requests_total{route=%q,status=%q} %d\n", name, status, s.Requests[r][i])
		}
	}
	fmt.Fprintln(w, "# TYPE launchpad_http_request_duration_seconds histogram")
	for r, name := range routeNames {
		h := s.Durations[r]
		for i, b := range durationBounds {
			fmt.Fprintf(w, "launchpad_http_request_duration_seconds_bucket{route=%q,le=%q} %d\n", name, fmt.Sprint(b.Seconds()), h.Buckets[i])
		}
		fmt.Fprintf(w, "launchpad_http_request_duration_seconds_bucket{route=%q,le=\"+Inf\"} %d\n", name, h.Count)
		fmt.Fprintf(w, "launchpad_http_request_duration_seconds_sum{route=%q} %.9f\n", name, float64(h.Nanos)/float64(time.Second))
		fmt.Fprintf(w, "launchpad_http_request_duration_seconds_count{route=%q} %d\n", name, h.Count)
	}
	fmt.Fprintf(w, "# TYPE launchpad_http_inflight gauge\nlaunchpad_http_inflight %d\n", s.Inflight)
	ready := 0
	if s.Ready {
		ready = 1
	}
	fmt.Fprintf(w, "# TYPE launchpad_ready gauge\nlaunchpad_ready %d\n# TYPE launchpad_readiness_last_check_timestamp_seconds gauge\nlaunchpad_readiness_last_check_timestamp_seconds %d\n", ready, s.LastProbe)
	fmt.Fprintln(w, "# TYPE launchpad_readiness_checks_total counter")
	for i, result := range readinessResults {
		fmt.Fprintf(w, "launchpad_readiness_checks_total{result=%q} %d\n", result, s.Readiness[i])
	}
	// Release/observation registration outcomes are represented by the specific
	// HTTP route+status series above (201 created, 200 observation replay, etc.).
	// They count HTTP responses, not committed rows or deployment outcomes.
	if m.pool != nil {
		p := m.pool()
		fmt.Fprintln(w, "# TYPE launchpad_db_connections gauge")
		for _, v := range []struct {
			name  string
			count int32
		}{{"max", p.Max}, {"total", p.Total}, {"acquired", p.Acquired}, {"idle", p.Idle}, {"constructing", p.Constructing}} {
			fmt.Fprintf(w, "launchpad_db_connections{state=%q} %d\n", v.name, v.count)
		}
		fmt.Fprintf(w, "# TYPE launchpad_db_acquires_total counter\nlaunchpad_db_acquires_total %d\n", p.Acquires)
		fmt.Fprintf(w, "# TYPE launchpad_db_empty_acquires_total counter\nlaunchpad_db_empty_acquires_total %d\n", p.EmptyAcquires)
		fmt.Fprintf(w, "# TYPE launchpad_db_canceled_acquires_total counter\nlaunchpad_db_canceled_acquires_total %d\n", p.CanceledAcquires)
		fmt.Fprintf(w, "# TYPE launchpad_db_acquire_duration_seconds_total counter\nlaunchpad_db_acquire_duration_seconds_total %.9f\n", p.AcquireDuration.Seconds())
	}
}
