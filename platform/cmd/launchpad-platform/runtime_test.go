package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/operational"
)

func TestRuntimeGracefulShutdown(t *testing.T) {
	for _, forced := range []bool{false, true} {
		name := "drain"
		if forced {
			name = "force"
		}
		t.Run(name, func(t *testing.T) {
			logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
			rt := operational.New(func(context.Context) error { return nil }, nil, logger)
			started := make(chan struct{})
			finish := make(chan struct{})
			canceled := make(chan struct{})
			handler := rt.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(started)
				select {
				case <-finish:
					_, _ = w.Write([]byte("complete"))
				case <-r.Context().Done():
					close(canceled)
				}
			}))
			app := newAPIServer("127.0.0.1:0", handler, logger)
			metrics := newMetricsServer("127.0.0.1:0", rt.MetricsHandler(), logger)
			targets, err := openRuntimeListeners(app, metrics)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			grace := 2 * time.Second
			if forced {
				grace = 100 * time.Millisecond
			}
			go func() { done <- runRuntime(ctx, targets, rt, logger, grace) }()
			result := make(chan string, 1)
			// One connection per request, closed afterwards. With keep-alive, the client can
			// dial a second connection while an idle one is being returned to its pool and
			// never use it. The server counts such a connection as new, not idle, so
			// Shutdown waits for it until the grace period ends, and the drain case then
			// fails with a forced shutdown on slow or single-CPU machines.
			client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
			readyResponse, err := client.Get("http://" + targets[0].listener.Addr().String() + "/ready")
			if err != nil {
				t.Fatal("readiness unavailable at startup")
			}
			readyResponse.Body.Close()
			if readyResponse.StatusCode != 200 {
				t.Fatal("readiness failed")
			}

			go func() {
				response, e := client.Get("http://" + targets[0].listener.Addr().String() + "/work")
				if e != nil {
					result <- ""
					return
				}
				defer response.Body.Close()
				raw, _ := io.ReadAll(response.Body)
				result <- string(raw)
			}()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("request did not start")
			}
			cancel()
			if !forced {
				// The request must not observe signal cancellation; its response can
				// complete while the server is draining.
				// The isolated metrics listener must stay available and
				// report unready during the graceful drain.
				until := time.Now().Add(time.Second)
				unready := false
				for time.Now().Before(until) {
					resp, err := client.Get("http://" + targets[1].listener.Addr().String() + "/metrics")
					if err == nil {
						raw, _ := io.ReadAll(resp.Body)
						resp.Body.Close()
						if strings.Contains(string(raw), "launchpad_ready 0\n") {
							unready = true
							break
						}
					}
					time.Sleep(5 * time.Millisecond)
				}
				if !unready {
					t.Fatal("metrics readiness not cleared during drain")
				}

				select {
				case <-canceled:
					t.Fatal("request canceled before drain")
				case <-time.After(25 * time.Millisecond):
				}
				close(finish)
				if got := <-result; got != "complete" {
					t.Fatal("response lost during drain")
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			} else {
				select {
				case err := <-done:
					if err == nil || errorStage(err) != "shutdown" {
						t.Fatal("forced shutdown not reported")
					}
				case <-time.After(time.Second):
					t.Fatal("shutdown exceeded deadline")
				}
				select {
				case <-canceled:
				case <-time.After(time.Second):
					t.Fatal("request not canceled")
				}
				<-result
			}
			for _, target := range targets {
				if resp, err := client.Get("http://" + target.listener.Addr().String()); err == nil {
					resp.Body.Close()
					t.Fatal("listener still open")
				}
			}
		})
	}
}

func TestSanitizedTransportAndStartupErrors(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	marker := "private-configuration-marker"
	writer := safeServerLog{logger}
	if n, err := writer.Write([]byte(marker)); err != nil || n != len(marker) {
		t.Fatal("writer failed")
	}
	if strings.Contains(logs.String(), marker) || !strings.Contains(logs.String(), "http_transport_error") {
		t.Fatal("transport details leaked")
	}
	err := atStage("database", errors.New(marker))
	if strings.Contains(err.Error(), marker) || errorStage(err) != "database" {
		t.Fatal("startup details exposed")
	}
	t.Setenv("LAUNCHPAD_LISTEN_ADDR", "127.0.0.1:8766")
	t.Setenv("LAUNCHPAD_METRICS_LISTEN_ADDR", "0.0.0.0:8767")
	if err := serve(); err == nil || errorStage(err) != "metrics_configuration" {
		t.Fatal("public metrics bind accepted")
	}
}
