package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/internal/operator"
	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
)

func main() {
	if len(os.Args) != 2 || strings.TrimSpace(os.Args[1]) == "" {
		fmt.Fprintln(os.Stderr, "usage: launchpad-check-deployment OBSERVATION_ID")
		os.Exit(2)
	}
	if !run(domain.ObservationID(os.Args[1]), os.Stdout, operator.Argo, operator.Kubernetes) {
		fmt.Fprintln(os.Stderr, "Incomplete check or output failure. Review configuration, scope and database access.")
		os.Exit(1)
	}
}

// Attempt both writes before emitting output. Provider failures are evidence
// when recorded successfully. Never serialize underlying invocation errors.
func run(id domain.ObservationID, w io.Writer, argo func(domain.ObservationID) (domain.ArgoCheck, error), kube func(domain.ObservationID) (domain.RuntimeCheck, error)) bool {
	a, ae := argo(id)
	k, ke := kube(id)
	out := map[string]any{"argo": a, "kubernetes": k}
	if ae != nil {
		reason := "check_failed"
		if ae == postgres.ErrMissingGitOps {
			reason = "missing_expected_gitops_commit"
		}
		out["argo"] = map[string]string{"error": reason}
	}
	if ke != nil {
		out["kubernetes"] = map[string]string{"error": "check_failed"}
	}
	return json.NewEncoder(w).Encode(out) == nil && ae == nil && ke == nil
}
