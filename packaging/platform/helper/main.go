// Command launchpad-helper holds the tiny container utilities needed by the
// self-hosted packaging. It uses only the standard library and is separate
// from the Launchpad Go module.
//
//	launchpad-helper get <http-url>             GET a URL; print the body; exit 1 unless 2xx
//	launchpad-helper uid                        print the numeric user ID of this process
//	launchpad-helper forward <listen> <target>  relay TCP to a loopback target
//
// "forward" is a TEMPORARY COMPATIBILITY MECHANISM. launchpad-platform refuses
// to listen on a non-loopback address, so a published container port cannot
// reach it directly. The relay runs in the platform's network namespace and
// only ever dials loopback; it is not a general-purpose proxy and refuses any
// other target. It should be deleted once the application offers an explicit
// opt-in non-loopback listener.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "launchpad-helper:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "get":
		return get(args[1])
	case len(args) == 1 && args[0] == "uid":
		fmt.Println(os.Getuid())
		return nil
	case len(args) == 3 && args[0] == "forward":
		return forward(args[1], args[2])
	}
	return errors.New("usage: launchpad-helper get <url> | uid | forward <listen> <loopback-target>")
}

func get(url string) error {
	client := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Get(url)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if _, err := io.Copy(os.Stdout, io.LimitReader(response.Body, 1<<20)); err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("unexpected status %s", response.Status)
	}
	return nil
}

// relayServer relays accepted TCP connections to one loopback target.
type relayServer struct {
	target       string
	maxConns     int           // simultaneous relayed connections; extras are closed immediately
	idleTimeout  time.Duration // per-direction read inactivity limit
	writeTimeout time.Duration // per-write limit, so a stalled peer cannot pin a goroutine
	dialTimeout  time.Duration
	grace        time.Duration // how long shutdown lets in-flight connections finish

	mu     sync.Mutex
	active map[net.Conn]struct{}
}

func newRelayServer(target string) (*relayServer, error) {
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		return nil, fmt.Errorf("invalid target: %w", err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, errors.New("target must be a loopback IP address")
	}
	return &relayServer{
		target: target, maxConns: 256, idleTimeout: 2 * time.Minute, writeTimeout: 30 * time.Second,
		dialTimeout: 3 * time.Second, grace: 10 * time.Second, active: map[net.Conn]struct{}{},
	}, nil
}

func forward(listen, target string) error {
	server, err := newRelayServer(target)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return server.serve(ctx, listener)
}

// serve accepts until ctx is cancelled, then stops accepting, waits up to the
// grace period for in-flight connections, and closes whatever remains.
func (s *relayServer) serve(ctx context.Context, listener net.Listener) error {
	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	var wg sync.WaitGroup
	slots := make(chan struct{}, s.maxConns)
	var acceptErr error
	for {
		client, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() || errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) {
				time.Sleep(50 * time.Millisecond) // transient (e.g. out of descriptors); keep serving
				continue
			}
			acceptErr = err
			break
		}
		select {
		case slots <- struct{}{}:
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				s.relay(client)
			}()
		default:
			client.Close() // at the connection limit
		}
	}
	listener.Close()
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(s.grace):
		s.closeActive()
		<-finished
	}
	return acceptErr
}

func (s *relayServer) track(conn net.Conn)   { s.mu.Lock(); s.active[conn] = struct{}{}; s.mu.Unlock() }
func (s *relayServer) untrack(conn net.Conn) { s.mu.Lock(); delete(s.active, conn); s.mu.Unlock() }
func (s *relayServer) closeActive() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for conn := range s.active {
		conn.Close()
	}
}

func (s *relayServer) relay(client net.Conn) {
	s.track(client)
	defer s.untrack(client)
	defer client.Close()
	upstream, err := net.DialTimeout("tcp", s.target, s.dialTimeout)
	if err != nil {
		return
	}
	s.track(upstream)
	defer s.untrack(upstream)
	defer upstream.Close()

	// Both directions share one activity clock: a connection is idle only when
	// NEITHER side has sent data for idleTimeout, so a silent client does not
	// cut off a long upstream response.
	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); s.copyHalf(upstream, client, &lastActivity) }()
	go func() { defer wg.Done(); s.copyHalf(client, upstream, &lastActivity) }()
	wg.Wait()
}

// copyHalf copies src to dst until EOF or error. A clean EOF half-closes dst
// (so the peer sees the end of the request but can still send its reply); any
// error or idle expiry closes both ends so the opposite direction unblocks.
func (s *relayServer) copyHalf(dst, src net.Conn, lastActivity *atomic.Int64) {
	buffer := make([]byte, 32*1024)
	for {
		_ = src.SetReadDeadline(time.Now().Add(s.idleTimeout))
		n, readErr := src.Read(buffer)
		if n > 0 {
			lastActivity.Store(time.Now().UnixNano())
			_ = dst.SetWriteDeadline(time.Now().Add(s.writeTimeout))
			if _, err := dst.Write(buffer[:n]); err != nil {
				dst.Close()
				src.Close()
				return
			}
		}
		if readErr == nil {
			continue
		}
		if errors.Is(readErr, io.EOF) {
			if tcp, ok := dst.(*net.TCPConn); ok {
				_ = tcp.CloseWrite()
			}
			return
		}
		var netErr net.Error
		if errors.As(readErr, &netErr) && netErr.Timeout() &&
			time.Since(time.Unix(0, lastActivity.Load())) < s.idleTimeout {
			continue // the other direction was active recently
		}
		dst.Close()
		src.Close()
		return
	}
}
