// Operator command. Never print database, TLS, credential or provider errors.
package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/kkjorsvik/launchpad/platform/argo"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
)

func main() {
	if !run() {
		fmt.Fprintln(os.Stderr, "Argo check failed: review operator configuration, deployment scope and database access")
		os.Exit(1)
	}
}

func run() bool {
	if len(os.Args) != 2 {
		return false
	}
	env := os.Getenv
	var roots *x509.CertPool
	if path := env("LAUNCHPAD_ARGO_CA"); path != "" {
		pem, err := os.ReadFile(path)
		roots = x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			return false
		}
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
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	db, err := postgres.Open(ctx, env("LAUNCHPAD_DATABASE_URL"))
	if err != nil {
		return false
	}
	defer db.Close()
	check, err := db.CheckArgo(ctx, domain.ObservationID(os.Args[1]), client)
	if err == postgres.ErrMissingGitOps {
		fmt.Fprintln(os.Stderr, err)
		return false
	}
	return err == nil && json.NewEncoder(os.Stdout).Encode(check) == nil
}
