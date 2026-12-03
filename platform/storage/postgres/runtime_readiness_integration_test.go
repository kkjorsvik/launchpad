//go:build integration

package postgres

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kkjorsvik/launchpad/platform/operational"
)

func TestRuntimeReadinessWithPostgresPoolExhaustion(t *testing.T) {
	store := integrationStore(t)
	rt := operational.New(store.Ping, store.PoolStats, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	h := rt.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "{\"ok\":true}\n") }))
	request := func(handler http.Handler, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	if got := request(h, "/ready"); got.Code != 200 {
		t.Fatal("initial readiness")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conns := make([]*pgxpool.Conn, 0)
	defer func() {
		for _, c := range conns {
			c.Release()
		}
	}()
	maxConns := store.PoolStats().Max
	for i := int32(0); i < maxConns; i++ {
		c, err := store.pool.Acquire(ctx)
		if err != nil {
			t.Fatal("acquire isolated pool connection")
		}
		conns = append(conns, c)
	}
	if request(h, "/health").Code != 200 {
		t.Fatal("liveness depends on database")
	}
	start := time.Now()
	got := request(h, "/ready")
	if got.Code != 503 || got.Body.String() != "{\"ready\":false}\n" || time.Since(start) > 2*time.Second {
		t.Fatal("unbounded readiness with exhausted pool")
	}
	for _, c := range conns {
		c.Release()
	}
	conns = nil
	if request(h, "/ready").Code != 200 {
		t.Fatal("readiness did not recover")
	}
	metrics := request(rt.MetricsHandler(), "/metrics").Body.String()
	if !strings.Contains(metrics, `launchpad_readiness_checks_total{result="timeout"} 1`) || !strings.Contains(metrics, "launchpad_db_canceled_acquires_total 1") {
		t.Fatal("missing pool saturation metrics")
	}
}
