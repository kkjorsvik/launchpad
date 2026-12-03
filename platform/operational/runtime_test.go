package operational

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}
func TestReadinessLivenessRecoveryAndDrain(t *testing.T) {
	var available atomic.Bool
	available.Store(true)
	var calls atomic.Int32
	rt := New(func(ctx context.Context) error {
		calls.Add(1)
		if available.Load() {
			return nil
		}
		return errors.New("private connection configuration")
	}, nil, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	h := rt.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "{\"ok\":true}\n") }))
	for _, step := range []struct {
		available bool
		want      int
		body      string
	}{
		{true, 200, "{\"ready\":true}\n"}, {false, 503, "{\"ready\":false}\n"}, {true, 200, "{\"ready\":true}\n"},
	} {
		available.Store(step.available)
		live := get(h, "/health")
		if live.Code != 200 || live.Body.String() != "{\"ok\":true}\n" {
			t.Fatal("liveness changed")
		}
		ready := get(h, "/ready")
		if ready.Code != step.want || ready.Body.String() != step.body || ready.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("readiness=%d", ready.Code)
		}
	}
	if calls.Load() != 3 {
		t.Fatal("liveness contacted database")
	}
	rt.Drain()
	if w := get(h, "/ready"); w.Code != 503 || calls.Load() != 3 {
		t.Fatal("draining accepted readiness")
	}
	metrics := get(rt.MetricsHandler(), "/metrics").Body.String()
	for _, s := range []string{"launchpad_ready 0", `launchpad_readiness_checks_total{result="ready"} 2`, `launchpad_readiness_checks_total{result="unavailable"} 1`, `launchpad_readiness_checks_total{result="draining"} 1`} {
		if !strings.Contains(metrics, s) {
			t.Fatalf("missing %s", s)
		}
	}
}
func TestReadinessBoundedTimeoutAndConcurrency(t *testing.T) {
	var concurrent, peak atomic.Int32
	rt := New(func(ctx context.Context) error {
		n := concurrent.Add(1)
		defer concurrent.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		<-ctx.Done()
		return ctx.Err()
	}, nil, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	rt.timeout = 50 * time.Millisecond
	h := rt.Handler(http.NotFoundHandler())
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Go(func() {
			if w := get(h, "/ready"); w.Code != 503 {
				t.Error("unexpected readiness")
			}
		})
	}
	wg.Wait()
	if time.Since(start) > time.Second || peak.Load() > 2 {
		t.Fatal("unbounded readiness")
	}
	if !strings.Contains(get(rt.MetricsHandler(), "/metrics").Body.String(), `launchpad_readiness_checks_total{result="timeout"} 12`) {
		t.Fatal("timeout counter")
	}
}

func TestAccessLoggingAndMetricsRedaction(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	rt := New(func(context.Context) error { return nil }, func() PoolStats {
		return PoolStats{Max: 8, Total: 3, Acquired: 2, Idle: 1, Acquires: 5, EmptyAcquires: 2, CanceledAcquires: 1, AcquireDuration: time.Second}
	}, logger)
	var seenID string
	h := rt.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenID = RequestID(r.Context())
		if _, ok := r.Context().Deadline(); !ok {
			t.Error("missing request deadline")
		}
		switch r.URL.Path {
		case "/v1/deployment-observations":
			w.WriteHeader(201)
		case "/auth/callback":
			w.WriteHeader(303)
		case "/panic":
			panic("private panic value")
		default:
			w.WriteHeader(409)
		}
	}))
	// Synthetic marker deliberately present in every untrusted data channel.
	marker := "private-input-marker"
	var ids = map[string]bool{}
	for _, request := range []struct {
		method, path string
		status       int
	}{
		{"POST", "/v1/machine/services/" + marker + "/releases?query=" + marker, 409},
		{"POST", "/v1/deployment-observations", 201},
		{"GET", "/auth/callback?code=" + marker, 303},
		{marker, "/" + marker, 409},
		{"GET", "/panic", 500},
	} {
		r := httptest.NewRequest(request.method, request.path, strings.NewReader(marker))
		r.Header.Set("Authorization", "Bearer "+marker)
		r.Header.Set("Cookie", marker)
		r.Header.Set("X-Request-ID", marker)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		id := w.Header().Get("X-Request-ID")
		if w.Code != request.status || id != seenID || !regexp.MustCompile("^[a-f0-9]{32}$").MatchString(id) || ids[id] {
			t.Fatal("bad request identity/status")
		}
		ids[id] = true
	}
	if strings.Contains(logs.String(), marker) || strings.Contains(logs.String(), "private panic value") {
		t.Fatal("sensitive input logged")
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 5 {
		t.Fatal("missing access logs")
	}
	for _, line := range lines {
		var item map[string]any
		if json.Unmarshal([]byte(line), &item) != nil || item["msg"] != "http_request" || item["duration_ms"] == nil || item["status"] == nil || !ids[item["request_id"].(string)] {
			t.Fatal("invalid structured log")
		}
	}
	metrics := get(rt.MetricsHandler(), "/metrics").Body.String()
	if strings.Contains(metrics, marker) {
		t.Fatal("untrusted label")
	}
	for _, s := range []string{
		`launchpad_http_requests_total{route="machine_release_registration",status="409"} 1`,
		`launchpad_http_requests_total{route="observation_reporting",status="201"} 1`,
		`launchpad_http_requests_total{route="other",status="500"} 1`,
		`launchpad_http_request_duration_seconds_count{route="observation_reporting"} 1`,
		`launchpad_db_connections{state="max"} 8`,
		`launchpad_db_connections{state="acquired"} 2`,
		"launchpad_db_canceled_acquires_total 1", "launchpad_http_inflight 0"} {
		if !strings.Contains(metrics, s) {
			t.Fatalf("missing metrics: %s", s)
		}
	}
	if get(h, "/metrics").Code == 200 {
		t.Fatal("metrics exposed on API listener")
	}
}

func TestPanicAfterCommittedResponseAbortsSafely(t *testing.T) {
	var logs bytes.Buffer
	rt := New(nil, nil, slog.New(slog.NewJSONHandler(&logs, nil)))
	h := rt.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201); panic("secret panic") }))
	defer func() {
		if got := recover(); got != http.ErrAbortHandler {
			t.Fatal("unsafe panic recovery")
		}
		if strings.Contains(logs.String(), "secret panic") || !strings.Contains(logs.String(), `"panicked":true`) {
			t.Fatal("unsafe panic log")
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
}
