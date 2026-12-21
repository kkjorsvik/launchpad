// Package kubecheck reads a single deployment and its controller-owned pods.
package kubecheck

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

type Binding struct {
	Organization domain.OrganizationID
	Service      domain.ServiceID
	Environment  domain.EnvironmentID
	Destination  domain.DestinationBindingID
	Cluster      string
	Namespace    string
	Deployment   string
	Container    string
}

type Client struct {
	binding       Binding
	origin, token string
	http          *http.Client
}

func (c *Client) Origin() string   { return c.origin }
func (c *Client) Binding() Binding { return c.binding }

var label = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
var cluster = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func (b Binding) Validate(origin string) error {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || origin != "https://"+u.Host ||
		b.Organization == "" || b.Service == "" || b.Environment == "" || b.Destination == "" || !cluster.MatchString(b.Cluster) ||
		!label.MatchString(b.Namespace) || !label.MatchString(b.Deployment) || !label.MatchString(b.Container) {
		return errors.New("invalid Kubernetes binding")
	}
	return nil
}

func New(b Binding, origin, token string, roots *x509.CertPool) (*Client, error) {
	if b.Validate(origin) != nil || token == "" {
		return nil, errors.New("invalid provider configuration")
	}
	return &Client{binding: b, origin: origin, token: token, http: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, MaxResponseHeaderBytes: 32768, DisableKeepAlives: true},
	}}, nil
}

// No redirects, retries, discovery, pagination or response bodies in errors.
func (c *Client) get(ctx context.Context, path string, target any) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.origin+path, nil)
	if err != nil {
		return "unavailable"
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := c.http.Do(req)
	if err != nil {
		return "unavailable"
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return "denied"
	}
	if res.StatusCode != 200 {
		return "unavailable"
	}
	const limit = 4 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit || json.Unmarshal(body, target) != nil {
		return "incomplete_response"
	}
	return ""
}

type metadata struct {
	Name, Namespace, UID, ResourceVersion string
	Generation                            int64
	DeletionTimestamp                     *string
	OwnerReferences                       []struct {
		Kind, UID, Name, APIVersion string
		Controller                  bool
	}
}
type deployment struct {
	Metadata metadata
	Spec     struct {
		Replicas *int
		Template struct {
			Spec struct {
				Containers []struct{ Name, Image string }
			}
		}
	}
	Status struct {
		ObservedGeneration                                          int64
		Replicas, UpdatedReplicas, ReadyReplicas, AvailableReplicas int
	}
}
type replicaSet struct{ Metadata metadata }
type pod struct {
	Metadata metadata
	Status   struct {
		Phase             string
		ContainerStatuses []struct {
			Name, ImageID string
			State         struct{ Running, Waiting, Terminated *struct{} }
		}
	}
}
type list[T any] struct {
	Metadata struct{ Continue string }
	Items    []T
}

func (l list[T]) complete() bool {
	return l.Items != nil && l.Metadata.Continue == "" && len(l.Items) <= 100
}

func (c *Client) Empty() domain.RuntimeCheck {
	b := c.binding
	return domain.RuntimeCheck{Cluster: b.Cluster, Namespace: b.Namespace, Deployment: b.Deployment, Container: b.Container, Result: "inconclusive"}
}

// Check uses one deadline for all reads. A second Deployment read detects
// concurrent changes to its generation, identity or rollout status.
func (c *Client) Check(ctx context.Context, expected string) domain.RuntimeCheck {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out := c.Empty()
	out.Expected = expected
	apps := "/apis/apps/v1/namespaces/" + out.Namespace
	path := apps + "/deployments/" + out.Deployment
	var d, after deployment
	var sets list[replicaSet]
	var pods list[pod]
	for _, read := range []struct {
		path   string
		target any
	}{
		{path, &d}, {apps + "/replicasets?limit=100", &sets}, {"/api/v1/namespaces/" + out.Namespace + "/pods?limit=100", &pods}, {path, &after},
	} {
		if reason := c.get(ctx, read.path, read.target); reason != "" {
			out.Reason = reason
			if reason != "incomplete_response" {
				out.Result = "unavailable"
			}
			return out
		}
	}
	if !sets.complete() || !pods.complete() {
		out.Reason = "incomplete_inventory"
		return out
	}
	if d.Metadata.ResourceVersion == "" || d.Metadata.ResourceVersion != after.Metadata.ResourceVersion || d.Metadata.UID != after.Metadata.UID {
		out.Reason = "deployment_changed"
		return out
	}
	evaluate(&out, d, sets.Items, pods.Items)
	return out
}
