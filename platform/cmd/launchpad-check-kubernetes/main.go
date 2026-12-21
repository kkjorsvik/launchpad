// Operator command. Never print database, TLS, credential or provider errors.
package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/kubecheck"
	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
)

func main() {
	if !run() {
		fmt.Fprintln(os.Stderr, "Kubernetes check failed: review operator configuration, deployment scope and database access")
		os.Exit(1)
	}
}

func run() bool {
	if len(os.Args) != 2 {
		return false
	}
	env := os.Getenv
	var roots *x509.CertPool
	if path := env("LAUNCHPAD_KUBE_CA"); path != "" {
		pem, err := os.ReadFile(path)
		roots = x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			return false
		}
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
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := postgres.Open(ctx, env("LAUNCHPAD_DATABASE_URL"))
	if err != nil {
		return false
	}
	defer db.Close()
	check, err := db.CheckRuntime(ctx, domain.ObservationID(os.Args[1]), client)
	return err == nil && json.NewEncoder(os.Stdout).Encode(check) == nil
}
