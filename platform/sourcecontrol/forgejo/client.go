// Package forgejo implements the small read-only source verification subset
// common to Forgejo and Gitea. The configured installation is authoritative;
// repository URLs are never used as HTTP destinations.
package forgejo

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
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

const maxResponseBytes = 2 << 20

var segmentPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,200}$`)
var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var commitPattern = regexp.MustCompile(`^(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`)

// ValidateBaseURL requires a canonical, HTTPS installation root (possibly
// under a clean subpath), not an API URL or a URL containing secrets.
// The operator allowlist binds the exact same string before token resolution.
func ValidateBaseURL(raw string) error {
	if _, err := parseBase(raw); err != nil {
		return sourcecontrol.ErrNotConfigured
	}
	return nil
}
func parseBase(raw string) (*url.URL, error) {
	bad := sourcecontrol.ErrNotConfigured
	if len(raw) > 512 || raw == "" || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "?#%\\") {
		return nil, bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawPath != "" || u.Path == "/" || strings.HasSuffix(u.Path, "/") {
		return nil, bad
	}
	host := u.Hostname()
	if host != strings.ToLower(host) {
		return nil, bad
	}
	if net.ParseIP(host) == nil {
		if len(host) > 253 {
			return nil, bad
		}
		for _, label := range strings.Split(host, ".") {
			if !dnsLabel.MatchString(label) {
				return nil, bad
			}
		}
	}
	canonicalHost := host
	if strings.Contains(host, ":") {
		canonicalHost = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return nil, bad
		}
		canonicalHost += ":" + port
	}
	if u.Host != canonicalHost {
		return nil, bad
	}
	if u.Path != "" {
		if !strings.HasPrefix(u.Path, "/") {
			return nil, bad
		}
		for _, part := range strings.Split(strings.TrimPrefix(u.Path, "/"), "/") {
			if !safeSegment(part) {
				return nil, bad
			}
		}
	}
	if u.String() != raw {
		return nil, bad
	}
	return u, nil
}
func safeSegment(s string) bool { return s != "." && s != ".." && segmentPattern.MatchString(s) }

type Client struct {
	provider string
	base     *url.URL
	token    string
	http     *http.Client
}

// New uses the process's system/private CA trust (SSL_CERT_FILE/SSL_CERT_DIR
// on Unix). A fresh transport ignores ambient HTTP proxies, refuses all
// redirects and has no option to disable TLS certificate verification.
func New(provider, baseURL string, token []byte) (*Client, error) {
	if provider != "forgejo" && provider != "gitea" {
		return nil, sourcecontrol.ErrNotConfigured
	}
	base, err := parseBase(baseURL)
	if err != nil {
		return nil, err
	}
	if len(token) == 0 || len(token) > 4096 {
		return nil, sourcecontrol.ErrNotConfigured
	}
	for _, b := range token {
		if b < 0x21 || b > 0x7e {
			return nil, sourcecontrol.ErrNotConfigured
		}
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     true,
	}
	return &Client{provider: provider, base: base, token: string(token), http: &http.Client{
		Transport: transport, Timeout: 12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Match the exact origin and installation prefix; only owner/repository
// components are accepted. Do not follow repository aliases/redirects.
func (c *Client) repositoryPath(raw string) (string, string, error) {
	bad := sourcecontrol.ErrUnsupportedRepository
	if len(raw) > 1024 || strings.ContainsAny(raw, "?#%\\") {
		return "", "", bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != c.base.Host || u.User != nil || u.Opaque != "" || u.RawPath != "" {
		return "", "", bad
	}
	prefix := c.base.Path + "/"
	if !strings.HasPrefix(u.Path, prefix) {
		return "", "", bad
	}
	rest := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(u.Path, prefix), "/"), ".git")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || !safeSegment(parts[0]) || !safeSegment(parts[1]) {
		return "", "", bad
	}
	return parts[0], parts[1], nil
}

func (c *Client) endpoint(owner, repo, suffix string) string {
	return c.base.String() + "/api/v1/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + suffix
}

var errTargetUnavailable = errors.New("source target unavailable")
var errInvalidCommit = errors.New("source commit unavailable")

func (c *Client) get(ctx context.Context, endpoint string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return sourcecontrol.ErrProviderUnavailable
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "token "+c.token)
	res, err := c.http.Do(req)
	if err != nil {
		return sourcecontrol.ErrProviderUnavailable
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusForbidden:
		if res.Header.Get("Retry-After") != "" || res.Header.Get("X-RateLimit-Remaining") == "0" {
			return sourcecontrol.ErrProviderUnavailable
		}
		return errTargetUnavailable
	case http.StatusNotFound:
		return errTargetUnavailable
	case http.StatusUnprocessableEntity:
		return errInvalidCommit
	case http.StatusOK:
	default:
		return sourcecontrol.ErrProviderUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes || json.Unmarshal(body, target) != nil {
		return sourcecontrol.ErrProviderUnavailable
	}
	return nil
}
func targetError(err, target error) error {
	if errors.Is(err, errTargetUnavailable) {
		return target
	}
	return sourcecontrol.ErrProviderUnavailable
}
func (c *Client) VerifyRepository(ctx context.Context, repositoryURL, sourcePath string) (sourcecontrol.RepositoryVerification, error) {
	owner, repo, err := c.repositoryPath(repositoryURL)
	if err != nil {
		return sourcecontrol.RepositoryVerification{}, err
	}
	// Validate the untrusted source path before any network request.
	suffix, err := directorySuffix(sourcePath)
	if err != nil {
		return sourcecontrol.RepositoryVerification{}, err
	}
	var metadata struct {
		ID            int64  `json:"id"`
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
	}
	if err = c.get(ctx, c.endpoint(owner, repo, ""), &metadata); err != nil {
		return sourcecontrol.RepositoryVerification{}, targetError(err, sourcecontrol.ErrRepositoryUnavailable)
	}
	if metadata.ID <= 0 || !strings.EqualFold(metadata.FullName, owner+"/"+repo) || metadata.DefaultBranch == "" || len(metadata.DefaultBranch) > 512 {
		return sourcecontrol.RepositoryVerification{}, sourcecontrol.ErrProviderUnavailable
	}
	for _, r := range metadata.DefaultBranch {
		if unicode.IsControl(r) {
			return sourcecontrol.RepositoryVerification{}, sourcecontrol.ErrProviderUnavailable
		}
	}
	if suffix != "" {
		query := url.Values{"ref": {metadata.DefaultBranch}}
		var raw json.RawMessage
		if err = c.get(ctx, c.endpoint(owner, repo, suffix)+"?"+query.Encode(), &raw); err != nil {
			return sourcecontrol.RepositoryVerification{}, targetError(err, sourcecontrol.ErrSourcePathUnavailable)
		}
		if err = verifyDirectoryResponse(raw, sourcePath); err != nil {
			return sourcecontrol.RepositoryVerification{}, err
		}
	}
	// Provider repository IDs are instance-local. Namespace by the pinned
	// canonical installation root, not by credential/connection (which can rotate).
	return sourcecontrol.RepositoryVerification{Provider: c.provider, ExternalID: c.base.String() + "#" + strconv.FormatInt(metadata.ID, 10), DefaultBranch: metadata.DefaultBranch, VerifiedAt: time.Now().UTC()}, nil
}
func directorySuffix(sourcePath string) (string, error) {
	if sourcePath == "" || sourcePath == "." {
		return "", nil
	}
	if len(sourcePath) > 512 || strings.ContainsAny(sourcePath, "\\%?#") {
		return "", sourcecontrol.ErrSourcePathUnavailable
	}
	suffix := "/contents"
	for _, part := range strings.Split(sourcePath, "/") {
		if part == "" || part == "." || part == ".." {
			return "", sourcecontrol.ErrSourcePathUnavailable
		}
		for _, r := range part {
			if unicode.IsControl(r) {
				return "", sourcecontrol.ErrSourcePathUnavailable
			}
		}
		suffix += "/" + url.PathEscape(part)
	}
	return suffix, nil
}
func verifyDirectoryResponse(raw json.RawMessage, path string) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return sourcecontrol.ErrProviderUnavailable
	}
	type entry struct {
		Type string `json:"type"`
		Path string `json:"path"`
	}
	if trimmed[0] == '[' {
		var entries []entry
		if json.Unmarshal(trimmed, &entries) != nil {
			return sourcecontrol.ErrProviderUnavailable
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Path, path+"/") {
				return sourcecontrol.ErrProviderUnavailable
			}
			switch e.Type {
			case "file", "dir", "symlink", "submodule":
			default:
				return sourcecontrol.ErrProviderUnavailable
			}
		}
		return nil
	}
	var e entry
	if trimmed[0] != '{' || json.Unmarshal(trimmed, &e) != nil {
		return sourcecontrol.ErrProviderUnavailable
	}
	if e.Type == "dir" && e.Path == path {
		return nil
	}
	switch e.Type {
	case "file", "symlink", "submodule":
		return sourcecontrol.ErrSourcePathUnavailable
	}
	return sourcecontrol.ErrProviderUnavailable
}
func (c *Client) VerifyCommit(ctx context.Context, repositoryURL, commit string) error {
	owner, repo, err := c.repositoryPath(repositoryURL)
	if err != nil {
		return err
	}
	// Prevent branch/tag/abbreviated-ref resolution from proving immutability.
	if !commitPattern.MatchString(commit) {
		return sourcecontrol.ErrCommitUnavailable
	}
	var result struct {
		SHA string `json:"sha"`
	}
	// The common git/commits endpoint resolves refs; compare the exact full SHA.
	// Avoid unnecessarily requesting diffs/signature verification/file lists.
	query := url.Values{"stat": {"false"}, "verification": {"false"}, "files": {"false"}}
	if err = c.get(ctx, c.endpoint(owner, repo, "/git/commits/"+url.PathEscape(commit))+"?"+query.Encode(), &result); err != nil {
		if errors.Is(err, errInvalidCommit) {
			return sourcecontrol.ErrCommitUnavailable
		}
		return targetError(err, sourcecontrol.ErrCommitUnavailable)
	}
	if !commitPattern.MatchString(result.SHA) || !strings.EqualFold(result.SHA, commit) {
		return sourcecontrol.ErrCommitUnavailable
	}
	return nil
}
