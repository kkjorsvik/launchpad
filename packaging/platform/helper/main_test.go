package main

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// startUpstream runs handler for each connection accepted on a loopback port.
func startUpstream(t *testing.T, handler func(net.Conn)) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); handler(conn) }()
		}
	}()
	return listener.Addr().String()
}

// startRelay serves a relay to target and returns its address and a stop func
// that cancels the context and waits for serve to return.
func startRelay(t *testing.T, target string, tune func(*relayServer)) (string, func()) {
	t.Helper()
	server, err := newRelayServer(target)
	if err != nil {
		t.Fatal(err)
	}
	if tune != nil {
		tune(server)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.serve(ctx, listener) }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("serve did not return after shutdown")
			}
		})
	}
	t.Cleanup(stop)
	return listener.Addr().String(), stop
}

func readAllWithin(t *testing.T, conn net.Conn, limit time.Duration) string {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(limit))
	data, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("read: %v (got %q)", err, data)
	}
	return string(data)
}

func TestRejectsNonLoopbackTarget(t *testing.T) {
	for _, target := range []string{"10.0.0.1:80", "example.com:80", "0.0.0.0:80", "nonsense"} {
		if _, err := newRelayServer(target); err == nil {
			t.Errorf("target %q was accepted", target)
		}
	}
	if _, err := newRelayServer("127.0.0.1:8766"); err != nil {
		t.Errorf("loopback target rejected: %v", err)
	}
	if _, err := newRelayServer("[::1]:8766"); err != nil {
		t.Errorf("IPv6 loopback target rejected: %v", err)
	}
}

func TestRelaysBothDirections(t *testing.T) {
	upstream := startUpstream(t, func(conn net.Conn) { _, _ = io.Copy(conn, conn) })
	address, _ := startRelay(t, upstream, nil)
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 4)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(conn, buffer); err != nil || string(buffer) != "ping" {
		t.Fatalf("echo = %q, %v", buffer, err)
	}
}

// A client that half-closes after sending its request must still receive the
// whole response (the upstream only replies after it sees the client's EOF).
func TestHalfCloseKeepsResponseFlowing(t *testing.T) {
	upstream := startUpstream(t, func(conn net.Conn) {
		request, _ := io.ReadAll(conn) // returns only after the client's EOF
		_, _ = conn.Write([]byte("reply:" + string(request)))
	})
	address, _ := startRelay(t, upstream, nil)
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("hello"))
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if got := readAllWithin(t, conn, 3*time.Second); got != "reply:hello" {
		t.Fatalf("response = %q", got)
	}
}

func TestUpstreamUnavailableClosesClient(t *testing.T) {
	probe, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := probe.Addr().String()
	probe.Close() // nothing listens here now
	address, _ := startRelay(t, dead, nil)
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if got := readAllWithin(t, conn, 3*time.Second); got != "" {
		t.Fatalf("unexpected data %q", got)
	}
}

func TestUpstreamDisconnectClosesClient(t *testing.T) {
	upstream := startUpstream(t, func(conn net.Conn) { _, _ = conn.Write([]byte("bye")) })
	address, _ := startRelay(t, upstream, nil)
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if got := readAllWithin(t, conn, 3*time.Second); got != "bye" {
		t.Fatalf("got %q", got)
	}
}

func TestClientAbortReleasesUpstream(t *testing.T) {
	released := make(chan struct{})
	upstream := startUpstream(t, func(conn net.Conn) {
		_, _ = io.Copy(io.Discard, conn) // ends when the relay closes its side
		close(released)
	})
	address, _ := startRelay(t, upstream, nil)
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte("x"))
	conn.(*net.TCPConn).SetLinger(0) // reset instead of a clean close
	conn.Close()
	select {
	case <-released:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream connection was not released after the client aborted")
	}
}

func TestConnectionLimit(t *testing.T) {
	upstream := startUpstream(t, func(conn net.Conn) { _, _ = io.Copy(conn, conn) })
	address, _ := startRelay(t, upstream, func(s *relayServer) { s.maxConns = 1 })
	first, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	// Make sure the first connection is established through the relay.
	_, _ = first.Write([]byte("a"))
	_ = first.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(first, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	second, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if got := readAllWithin(t, second, 3*time.Second); got != "" {
		t.Fatalf("connection over the limit was relayed: %q", got)
	}
	// The first connection is unaffected, and its slot is reusable once closed.
	_, _ = first.Write([]byte("b"))
	if _, err := io.ReadFull(first, make([]byte, 1)); err != nil {
		t.Fatalf("first connection broken by the limit: %v", err)
	}
	first.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		third, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = third.Write([]byte("c"))
		_ = third.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		_, err = io.ReadFull(third, make([]byte, 1))
		third.Close()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("slot was not released after the first connection closed")
		}
	}
}

func TestIdleConnectionIsClosed(t *testing.T) {
	upstream := startUpstream(t, func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) })
	address, _ := startRelay(t, upstream, func(s *relayServer) { s.idleTimeout = 150 * time.Millisecond })
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	start := time.Now()
	if got := readAllWithin(t, conn, 3*time.Second); got != "" {
		t.Fatalf("unexpected data %q", got)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("idle connection lingered for %v", time.Since(start))
	}
}

// A silent client must not cut off an upstream that is still sending.
func TestUpstreamActivityKeepsConnectionAlive(t *testing.T) {
	upstream := startUpstream(t, func(conn net.Conn) {
		for i := 0; i < 8; i++ {
			time.Sleep(100 * time.Millisecond)
			if _, err := conn.Write([]byte("x")); err != nil {
				return
			}
		}
	})
	address, _ := startRelay(t, upstream, func(s *relayServer) { s.idleTimeout = 250 * time.Millisecond })
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if got := readAllWithin(t, conn, 5*time.Second); len(got) != 8 {
		t.Fatalf("received %d of 8 bytes", len(got))
	}
}

func TestShutdownStopsAcceptingAndClosesStragglers(t *testing.T) {
	upstream := startUpstream(t, func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) })
	address, stop := startRelay(t, upstream, func(s *relayServer) { s.grace = 200 * time.Millisecond })
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("x"))
	time.Sleep(100 * time.Millisecond) // let the relay establish the upstream leg
	started := time.Now()
	stop() // must return after the grace period even though the connection is still open
	if time.Since(started) > 3*time.Second {
		t.Fatalf("shutdown took %v", time.Since(started))
	}
	if got := readAllWithin(t, conn, 2*time.Second); got != "" {
		t.Fatalf("unexpected data %q", got)
	}
	if c, err := net.DialTimeout("tcp", address, 500*time.Millisecond); err == nil {
		c.Close()
		t.Fatal("relay still accepting after shutdown")
	}
}
