// Command launchpad-helper holds the two tiny container utilities needed by
// the self-hosted packaging. It uses only the standard library and is separate
// from the Launchpad Go module.
//
//	launchpad-helper get <http-url>             GET a URL; print the body; exit 1 unless 2xx
//	launchpad-helper forward <listen> <target>  relay TCP to a loopback target
//
// "forward" exists because launchpad-platform refuses to listen on a
// non-loopback address, so a published container port cannot reach it directly.
// The relay runs in the platform's network namespace and only ever dials
// loopback; it is not a general-purpose proxy and refuses any other target.
package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

const (
	maxConnections = 256
	idleTimeout    = 2 * time.Minute
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "launchpad-helper:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 2 && args[0] == "get" {
		return get(args[1])
	}
	if len(args) == 3 && args[0] == "forward" {
		return forward(args[1], args[2])
	}
	return fmt.Errorf("usage: launchpad-helper get <url> | forward <listen> <loopback-target>")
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

func forward(listen, target string) error {
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		return fmt.Errorf("invalid target: %w", err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("target must be a loopback IP address")
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	slots := make(chan struct{}, maxConnections)
	for {
		client, err := listener.Accept()
		if err != nil {
			return err
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				relay(client, target)
			}()
		default:
			client.Close()
		}
	}
}

func relay(client net.Conn, target string) {
	defer client.Close()
	upstream, err := net.DialTimeout("tcp", target, 3*time.Second)
	if err != nil {
		return
	}
	defer upstream.Close()
	done := make(chan struct{}, 2)
	pipe := func(dst, src net.Conn) {
		buffer := make([]byte, 32*1024)
		for {
			_ = src.SetReadDeadline(time.Now().Add(idleTimeout))
			n, err := src.Read(buffer)
			if n > 0 {
				if _, werr := dst.Write(buffer[:n]); werr != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		done <- struct{}{}
	}
	go pipe(upstream, client)
	go pipe(client, upstream)
	<-done
}
