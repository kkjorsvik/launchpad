package main

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/kkjorsvik/launchpad/platform/operational"
)

const shutdownGrace = 20 * time.Second

// Keep raw errors available to internal callers/tests but log only fixed
// startup/lifecycle stages. Database, OIDC and network errors can carry
// configured URLs, untrusted server values or credential material.
type stageError struct {
	stage string
	err   error
}

func (e *stageError) Error() string { return e.stage + " failed" }
func (e *stageError) Unwrap() error { return e.err }
func atStage(stage string, err error) error {
	if err == nil {
		return nil
	}
	return &stageError{stage, err}
}
func errorStage(err error) string {
	var e *stageError
	if errors.As(err, &e) {
		return e.stage
	}
	return "configuration"
}

type safeServerLog struct{ logger *slog.Logger }

func (w safeServerLog) Write(p []byte) (int, error) {
	// net/http diagnostics can contain arbitrary panics or request values.
	// Access middleware records sanitized panic events and status separately.
	w.logger.Warn("http_transport_error")
	return len(p), nil
}

func newAPIServer(address string, handler http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Addr: address, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 16 * 1024,
		ErrorLog:       log.New(safeServerLog{logger}, "", 0),
	}
}
func newMetricsServer(address string, handler http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second,
		MaxHeaderBytes: 4 * 1024, ErrorLog: log.New(safeServerLog{logger}, "", 0)}
}

type serverTarget struct {
	server   *http.Server
	listener net.Listener
}

func openRuntimeListeners(app, metrics *http.Server) ([]serverTarget, error) {
	mainListener, err := net.Listen("tcp", app.Addr)
	if err != nil {
		return nil, atStage("api_listener", err)
	}
	targets := []serverTarget{{app, mainListener}}
	if metrics != nil {
		l, err := net.Listen("tcp", metrics.Addr)
		if err != nil {
			_ = mainListener.Close()
			return nil, atStage("metrics_listener", err)
		}
		targets = append(targets, serverTarget{metrics, l})
	}
	return targets, nil
}

// Signal cancellation starts draining, but does not cancel active request
// contexts. Close cancels them only if the common graceful deadline expires.
func runRuntime(ctx context.Context, targets []serverTarget, rt *operational.Runtime, logger *slog.Logger, grace time.Duration) error {
	if len(targets) == 0 {
		return atStage("api_listener", errors.New("missing listener"))
	}
	requestCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	errCh := make(chan error, len(targets))
	for _, target := range targets {
		target.server.BaseContext = func(net.Listener) context.Context { return requestCtx }
		go func(t serverTarget) { errCh <- t.server.Serve(t.listener) }(target)
	}
	metricsAddress := ""
	if len(targets) > 1 {
		metricsAddress = targets[1].listener.Addr().String()
	}
	logger.Info("server_started", "api_address", targets[0].listener.Addr().String(), "metrics_enabled", len(targets) > 1, "metrics_address", metricsAddress)
	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errCh:
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
	}
	rt.Drain()
	logger.Info("server_draining")
	deadline, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	var shutdownErr error
	// Shut down the API first. The isolated metrics listener remains available
	// during API drain, but shares the same total shutdown deadline.
	for _, target := range targets {
		if err := target.server.Shutdown(deadline); err != nil {
			shutdownErr = err
			cancelRequests()
			_ = target.server.Close()
		}
	}
	if shutdownErr != nil {
		logger.Warn("server_shutdown_forced")
		return atStage("shutdown", shutdownErr)
	}
	logger.Info("server_stopped")
	if serveErr != nil {
		return atStage("http_server", serveErr)
	}
	return nil
}

// Assert our sanitized transport writer's interface at compile time.
var _ io.Writer = safeServerLog{}
