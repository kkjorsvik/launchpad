// Package argo performs one operator-bound, read-only Application check.
package argo

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/observations"
)

type Binding struct {
	Organization domain.OrganizationID
	Service      domain.ServiceID
	Environment  domain.EnvironmentID
	Origin       string
	Namespace    string
	Project      string
	Application  string
	Repository   string
	Path         string
}

type Client struct {
	binding Binding
	token   string
	http    *http.Client
}

func (c *Client) Binding() Binding { return c.binding }

var name = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

func (b Binding) Validate() error {
	u, err := url.Parse(b.Origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || b.Origin != "https://"+u.Host ||
		!name.MatchString(b.Application) || !name.MatchString(b.Namespace) || !name.MatchString(b.Project) ||
		b.Service == "" || b.Environment == "" || b.Organization == "" || b.Repository == "" || b.Path == "" {
		return errors.New("invalid Argo binding")
	}
	return nil
}

func New(b Binding, token string, roots *x509.CertPool) (*Client, error) {
	if b.Validate() != nil || token == "" {
		return nil, errors.New("invalid provider configuration")
	}
	return &Client{binding: b, token: token, http: &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768},
	}}, nil
}

func (c *Client) Check(ctx context.Context, expected string) domain.ArgoCheck {
	b := c.binding
	out := domain.ArgoCheck{Provider: b.Origin, Application: b.Namespace + "/" + b.Project + "/" + b.Application, Expected: expected, Result: "unavailable"}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.Origin+"/api/v1/applications/"+b.Application+"?appNamespace="+b.Namespace+"&project="+b.Project, nil)
	if err != nil {
		return out
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := c.http.Do(req)
	if err != nil {
		return out
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 {
		out.Result = "denied"
		return out
	}
	if res.StatusCode != 200 {
		return out
	}
	const limit = 2 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return out
	}
	out.Result = "incomplete"
	if len(body) <= limit {
		evaluate(body, b, &out)
	}
	return out
}

type comparison struct {
	Source      map[string]any
	Sources     []json.RawMessage
	Destination map[string]any
}

func evaluate(body []byte, b Binding, out *domain.ArgoCheck) {
	var app struct {
		Metadata struct {
			Name, Namespace   string
			DeletionTimestamp *string
		}
		Spec struct {
			Project string
			comparison
		}
		Status struct {
			Sync struct {
				Status, Revision string
				Revisions        []string
				ComparedTo       comparison
			}
			Health     struct{ Status string }
			Conditions []struct{ Type string }
		}
	}
	if json.Unmarshal(body, &app) != nil || app.Metadata.Name != b.Application || app.Metadata.Namespace != b.Namespace || app.Metadata.DeletionTimestamp != nil || app.Spec.Project != b.Project {
		return
	}
	s := app.Status.Sync
	if len(app.Spec.Sources) > 0 || len(s.Revisions) > 0 || len(s.ComparedTo.Sources) > 0 {
		out.Result = "ambiguous"
		return
	}
	// A sync status can outlive an edit to the Application. Require Argo's
	// comparison to cover the current single source and destination.
	if app.Spec.Source["repoURL"] != b.Repository || app.Spec.Source["path"] != b.Path || app.Spec.Source["chart"] != nil || (app.Spec.Destination["server"] == nil && app.Spec.Destination["name"] == nil) || !reflect.DeepEqual(app.Spec.comparison, s.ComparedTo) {
		return
	}
	switch app.Status.Health.Status {
	case "Healthy", "Suspended", "Progressing", "Missing", "Degraded", "Unknown":
		out.Health = app.Status.Health.Status
	}
	switch s.Status {
	case "Synced", "OutOfSync", "Unknown":
		out.Sync = s.Status
	}
	if !observations.ValidGitOpsCommit(s.Revision) {
		return
	}
	out.Observed = s.Revision
	for _, condition := range app.Status.Conditions {
		switch condition.Type {
		case "ComparisonError", "InvalidSpecError", "UnknownError":
			return
		}
	}
	switch {
	case out.Sync != "Synced" && out.Sync != "OutOfSync":
		return
	case out.Observed != out.Expected:
		out.Result = "mismatch"
	case out.Sync == "OutOfSync":
		out.Result = "pending"
	default:
		out.Result = "confirmed"
	}
}
