// Package reporting implements a CLI-only client of Launchpad's machine API.
// It has no infrastructure or deployment execution capabilities.
package reporting

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxResponse = 2 << 20
const (
	ExitOK        = 0
	ExitUsage     = 64
	ExitInvalid   = 65
	ExitConflict  = 73
	ExitTemporary = 75
	ExitAuth      = 77
	ExitInternal  = 70
	ExitCanceled  = 130
)

type failure struct {
	code string
	exit int
}

func (f *failure) Error() string          { return f.code }
func fail(code string, exit int) *failure { return &failure{code, exit} }

type client struct {
	base       string
	credential string
	http       *http.Client
	retries    int
}

func newClient(rawURL, credential string, allowLocal bool, timeout time.Duration, retries int) (*client, *failure) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return nil, fail("invalid_api_url", ExitUsage)
	}
	if u.Scheme != "https" {
		// Only numeric loopback literals, never DNS names or environment proxies.
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || !allowLocal || ip == nil || !ip.IsLoopback() {
			return nil, fail("secure_transport_required", ExitUsage)
		}
	}
	if u.Port() != "" {
		n, e := strconv.Atoi(u.Port())
		if e != nil || n < 1 || n > 65535 {
			return nil, fail("invalid_api_url", ExitUsage)
		}
	}
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    timeout,
		ResponseHeaderTimeout:  timeout,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 64 * 1024,
	}
	return &client{base: strings.TrimSuffix(u.String(), "/"), credential: credential, http: &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, retries: retries}, nil
}

func (c *client) close() { c.http.CloseIdleConnections() }

// Exact request bytes are reused on observation retries. A release POST has
// no server idempotency key; only a pre-write 429 is safe to retry.
func (c *client) request(ctx context.Context, method, path string, body []byte, release bool) ([]byte, int, *failure) {
	for attempt := 0; attempt <= c.retries; attempt++ {
		if ctx.Err() != nil {
			return nil, 0, fail("canceled", ExitCanceled)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
		if err != nil {
			return nil, 0, fail("invalid_request", ExitUsage)
		}
		req.Header.Set("Authorization", "Bearer "+c.credential)
		req.Header.Set("Accept", "application/json")
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, 0, fail("canceled", ExitCanceled)
			}
			if release {
				return nil, 0, fail("release_outcome_unknown", ExitTemporary)
			}
			if attempt == c.retries {
				return nil, 0, fail("network_or_timeout", ExitTemporary)
			}
			if !pause(ctx, backoff(attempt)) {
				return nil, 0, fail("canceled", ExitCanceled)
			}
			continue
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
		resp.Body.Close()
		status := resp.StatusCode
		if ctx.Err() != nil {
			return nil, 0, fail("canceled", ExitCanceled)
		}
		if readErr != nil || len(raw) > maxResponse {
			if release {
				return nil, status, fail("release_outcome_unknown", ExitTemporary)
			}
			if readErr != nil && attempt < c.retries {
				if !pause(ctx, backoff(attempt)) {
					return nil, 0, fail("canceled", ExitCanceled)
				}
				continue
			}
			return nil, status, fail("invalid_response", ExitTemporary)
		}
		if status == http.StatusOK || status == http.StatusCreated {
			// Reject any reflection of the credential or its secret component, even
			// if a compromised/misconfigured endpoint claims success.
			if containsCredential(raw, c.credential) {
				return nil, status, fail("unsafe_response", ExitInternal)
			}
			return raw, status, nil
		}
		code := safeError(raw, c.credential)
		retry := status == 429 && code == "rate_limited"
		if !release && (status == 500 || status == 502 || status == 503 || status == 504) {
			retry = true
		}
		if retry && attempt < c.retries {
			delay := backoff(attempt)
			if status == 429 {
				// Honor Retry-After but refuse unreasonably long delays; never retry early.
				var ok bool
				delay, ok = retryDelay(resp.Header.Get("Retry-After"), delay, time.Now())
				if !ok {
					return nil, status, fail("rate_limited", ExitTemporary)
				}
			}
			if !pause(ctx, delay) {
				return nil, 0, fail("canceled", ExitCanceled)
			}
			continue
		}
		if release && status >= 500 {
			return nil, status, fail("release_outcome_unknown", ExitTemporary)
		}
		return nil, status, statusFailure(status, code)
	}
	return nil, 0, fail("network_or_timeout", ExitTemporary)
}

func backoff(attempt int) time.Duration { return time.Duration(1<<attempt) * 200 * time.Millisecond }
func pause(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
func retryDelay(value string, fallback time.Duration, now time.Time) (time.Duration, bool) {
	if value == "" {
		return fallback, true
	}
	var delay time.Duration
	if n, err := strconv.Atoi(value); err == nil {
		if n < 0 || n > 60 {
			return 0, false
		}
		delay = time.Duration(n) * time.Second
	} else {
		at, err := http.ParseTime(value)
		if err != nil {
			return 0, false
		}
		delay = at.Sub(now)
		if delay > time.Minute {
			return 0, false
		}
	}
	return max(delay, fallback), true
}
func safeError(raw []byte, credential string) string {
	if containsCredential(raw, credential) {
		return "api_error"
	}
	var v struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return "api_error"
	}
	switch v.Error {
	case "invalid_request_body", "invalid_release", "invalid_release_sources", "invalid_release_artifacts", "ambiguous_release_artifacts", "unsupported_artifact_type", "machine_authentication_required", "access_denied", "not_found", "conflict", "repository_unavailable", "repository_commit_unavailable", "repository_source_path_unavailable", "unsupported_repository_host", "source_control_not_configured", "source_control_provider_unavailable", "machine_releases_unavailable", "machine_authentication_unavailable", "deployment_observations_unavailable", "rate_limited", "unsupported_schema", "invalid_observation", "observation_limit_exceeded", "release_mismatch", "run_identity_conflict", "event_conflict", "sequence_conflict", "internal_error":
		return v.Error
	}
	return "api_error"
}
func statusFailure(status int, code string) *failure {
	switch {
	case status == 401 || status == 403:
		return fail(code, ExitAuth)
	case status == 409:
		return fail(code, ExitConflict)
	case status == 429 || status >= 500:
		return fail(code, ExitTemporary)
	case status >= 400 && status < 500:
		return fail(code, ExitInvalid)
	default:
		return fail("unexpected_http_status", ExitInternal)
	}
}

// Inspect decoded JSON strings as well as wire bytes, so escaping a secret
// in a JSON field cannot bypass the guard. Nothing from an error is printed.
func containsCredential(raw []byte, credential string) bool {
	parts := strings.Split(credential, ".")
	if len(parts) != 3 {
		return true
	}
	secret := parts[2]
	if bytes.Contains(raw, []byte(credential)) || bytes.Contains(raw, []byte(secret)) {
		return true
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	for {
		token, err := dec.Token()
		if err != nil {
			return false
		}
		if v, ok := token.(string); ok && (strings.Contains(v, credential) || strings.Contains(v, secret)) {
			return true
		}
	}

}

func readBounded(r io.Reader, limit int) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil || len(raw) > limit {
		return nil, errors.New("input limit")
	}
	return raw, nil
}
