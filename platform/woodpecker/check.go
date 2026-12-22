// Package woodpecker reads a single reviewed push lane.
package woodpecker

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/observations"
)

type Binding struct {
	Organization                      domain.OrganizationID
	Service                           domain.ServiceID
	Environment                       domain.EnvironmentID
	Instance, Origin, Repository, Job string
	RepositoryID                      int64
	DirectPush, GitOpsPush            bool
}

type Client struct {
	binding Binding
	token   string
	http    *http.Client
}

func (c *Client) Binding() Binding { return c.binding }

var repoName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}/[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}$`)
var originPath = regexp.MustCompile(`^(/[a-zA-Z0-9_-]+)*$`)

func New(b Binding, token string, roots *x509.CertPool) (*Client, error) {
	u, err := url.Parse(b.Origin)
	source := domain.MachineSource{System: "woodpecker", Instance: b.Instance}
	if err != nil || len(b.Origin) > 512 || u.Scheme != "https" || u.Hostname() == "" || b.Origin != "https://"+u.Host+u.Path || !originPath.MatchString(u.Path) ||
		b.Organization == "" || b.Service == "" || b.Environment == "" || source.Validate() != nil || b.Job == "" || len(b.Job) > 128 || b.DirectPush == b.GitOpsPush || b.RepositoryID <= 0 || !repoName.MatchString(b.Repository) || token == "" {
		return nil, errors.New("invalid Woodpecker configuration")
	}
	return &Client{binding: b, token: token, http: &http.Client{Timeout: 4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768},
	}}, nil
}

func (c *Client) get(ctx context.Context, path string, dst any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.binding.Origin+"/api/repos/"+path, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	r, err := c.http.Do(req)
	if err != nil {
		return false
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return false
	}
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	return err == nil && len(raw) <= limit && json.Unmarshal(raw, dst) == nil
}

func (c *Client) Check(ctx context.Context, h domain.ObservationHeader, expected string) domain.WoodpeckerCheck {
	b := c.binding
	out := domain.WoodpeckerCheck{Provider: b.Origin, Repository: b.Repository, RepositoryID: b.RepositoryID}
	finish := func(result, reason string) domain.WoodpeckerCheck {
		out.Result = result
		out.Reason = reason
		return out
	}
	if h.Source.System != "woodpecker" || h.Source.Instance != b.Instance || (h.Job != b.Job && !(b.GitOpsPush && h.Job == "")) || h.ServiceID != b.Service || h.EnvironmentID != b.Environment {
		return finish("mismatched", "lane")
	}
	ref := h.Pipeline
	if ref == nil {
		return finish("ambiguous", "missing_reference")
	}
	if ref.Repository != b.Repository {
		return finish("mismatched", "repository")
	}
	n, err := strconv.ParseInt(ref.Number, 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != ref.Number {
		return finish("mismatched", "number")
	}
	out.Number = ref.Number
	// prepare hashes the configured job even when the optional job field is absent.
	key := sha256.Sum256([]byte(ref.Repository + ":" + ref.Number + ":" + b.Job))
	if h.ExternalRunID != fmt.Sprintf("%x", key) {
		return finish("mismatched", "run_id")
	}
	if h.Attempt != 1 {
		return finish("ambiguous", "attempt")
	}
	if b.GitOpsPush {
		if !observations.ValidGitOpsCommit(h.ExpectedGitOpsCommit) {
			return finish("ambiguous", "source")
		}
		expected = h.PipelineTriggerCommit
	} else if h.ExpectedGitOpsCommit != "" || h.PipelineTriggerCommit != "" {
		return finish("ambiguous", "source")
	}
	if !observations.ValidGitOpsCommit(expected) {
		return finish("ambiguous", "source")
	}
	out.Expected = expected
	id := strconv.FormatInt(b.RepositoryID, 10)
	var repo struct {
		ID   int64
		Name string `json:"full_name"`
	}
	if !c.get(ctx, id, &repo) || repo.ID <= 0 || repo.Name == "" {
		return finish("unavailable", "repository_read")
	}
	if repo.ID != b.RepositoryID || repo.Name != b.Repository {
		return finish("mismatched", "repository")
	}
	var p struct {
		ID, Number            int64
		Parent                *int64
		Commit, Event, Status string
		Reruns                *int64 `json:"rerun_count"`
	}
	if !c.get(ctx, id+"/pipelines/"+ref.Number, &p) || p.ID <= 0 || p.Number <= 0 || p.Status == "" {
		return finish("unavailable", "pipeline_read")
	}
	if p.Number != n {
		return finish("mismatched", "number")
	}
	out.PipelineID = p.ID
	out.Reruns = p.Reruns
	if p.Reruns == nil || *p.Reruns != 0 || p.Parent == nil || *p.Parent != 0 {
		return finish("ambiguous", "restart")
	}
	if p.Event != "push" || !observations.ValidGitOpsCommit(p.Commit) {
		return finish("ambiguous", "source")
	}
	out.Commit = p.Commit
	if p.Commit != expected {
		return finish("mismatched", "commit")
	}
	// Never copy a status from a different or uncertain attempt.
	switch p.Status {
	case "success", "failure":
		out.Status = p.Status
		return finish("confirmed", "matched")
	case "pending", "running", "blocked":
		out.Status = p.Status
		return finish("pending", "in_progress")
	default:
		return finish("ambiguous", "unknown_status")
	}
}
