// Package operator runs explicit deployment checks using trusted process configuration.
package operator

import (
	"context"
	"crypto/x509"
	"errors"
	"os"
	"time"

	"github.com/kkjorsvik/launchpad/platform/argo"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/kubecheck"
	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
)

var errConfig = errors.New("invalid operator configuration")

func roots(path string) (*x509.CertPool, error) {
	if path == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(path)
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(pem) {
		return nil, errConfig
	}
	return pool, nil
}

func Argo(id domain.ObservationID) (domain.ArgoCheck, error) {
	env := os.Getenv
	roots, err := roots(env("LAUNCHPAD_ARGO_CA"))
	if err != nil {
		return domain.ArgoCheck{}, err
	}
	client, err := argo.New(argo.Binding{
		Organization: domain.OrganizationID(env("LAUNCHPAD_ARGO_ORG")),
		Service:      domain.ServiceID(env("LAUNCHPAD_ARGO_SERVICE")),
		Environment:  domain.EnvironmentID(env("LAUNCHPAD_ARGO_ENVIRONMENT")),
		Origin:       env("LAUNCHPAD_ARGO_ORIGIN"),
		Namespace:    env("LAUNCHPAD_ARGO_NAMESPACE"),
		Project:      env("LAUNCHPAD_ARGO_PROJECT"),
		Application:  env("LAUNCHPAD_ARGO_APP"),
		Repository:   env("LAUNCHPAD_ARGO_REPO"),
		Path:         env("LAUNCHPAD_ARGO_PATH"),
	}, env("LAUNCHPAD_ARGO_TOKEN"), roots)
	if err != nil {
		return domain.ArgoCheck{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	db, err := postgres.Open(ctx, env("LAUNCHPAD_DATABASE_URL"))
	if err != nil {
		return domain.ArgoCheck{}, err
	}
	defer db.Close()
	return db.CheckArgo(ctx, id, client)
}

func Kubernetes(id domain.ObservationID) (domain.RuntimeCheck, error) {
	env := os.Getenv
	roots, err := roots(env("LAUNCHPAD_KUBE_CA"))
	if err != nil {
		return domain.RuntimeCheck{}, err
	}
	client, err := kubecheck.New(kubecheck.Binding{
		Organization: domain.OrganizationID(env("LAUNCHPAD_KUBE_ORG")),
		Service:      domain.ServiceID(env("LAUNCHPAD_KUBE_SERVICE")),
		Environment:  domain.EnvironmentID(env("LAUNCHPAD_KUBE_ENVIRONMENT")),
		Destination:  domain.DestinationBindingID(env("LAUNCHPAD_KUBE_BINDING")),
		Cluster:      env("LAUNCHPAD_KUBE_CLUSTER"),
		Namespace:    env("LAUNCHPAD_KUBE_NAMESPACE"),
		Deployment:   env("LAUNCHPAD_KUBE_DEPLOYMENT"),
		Container:    env("LAUNCHPAD_KUBE_CONTAINER"),
	}, env("LAUNCHPAD_KUBE_ORIGIN"), env("LAUNCHPAD_KUBE_TOKEN"), roots)
	if err != nil {
		return domain.RuntimeCheck{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := postgres.Open(ctx, env("LAUNCHPAD_DATABASE_URL"))
	if err != nil {
		return domain.RuntimeCheck{}, err
	}
	defer db.Close()
	return db.CheckRuntime(ctx, id, client)
}
