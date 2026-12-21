package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/internal/operator"
	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
)

func main() {
	args := os.Args[1:]
	var ok bool
	switch {
	case len(args) == 2 && args[0] == "--select" && strings.TrimSpace(args[1]) != "":
		ok = baseline(domain.ObservationID(args[1]), false)
	case len(args) == 1 && (args[0] == "--baseline" || args[0] == "--scheduled-baseline"):
		ok = baseline("", args[0] == "--scheduled-baseline")
	case len(args) == 1 && strings.TrimSpace(args[0]) != "" && !strings.HasPrefix(args[0], "-"):
		ok = run(domain.ObservationID(args[0]), os.Stdout, operator.Argo, operator.Kubernetes, false)
	default:
		fmt.Fprintln(os.Stderr, "usage: launchpad-check-deployment OBSERVATION_ID | --select OBSERVATION_ID | --baseline | --scheduled-baseline")
		os.Exit(2)
	}
	if !ok {
		fmt.Fprintln(os.Stderr, "Incomplete check or output failure. Review configuration, scope and database access.")
		os.Exit(1)
	}
}

// Attempt both writes before emitting output. Provider failures are evidence
// when recorded successfully. Never serialize underlying invocation errors.
func run(id domain.ObservationID, w io.Writer, argo func(domain.ObservationID) (domain.ArgoCheck, error), kube func(domain.ObservationID) (domain.RuntimeCheck, error), selected bool) bool {
	a, ae := argo(id)
	k, ke := kube(id)
	out := map[string]any{"argo": a, "kubernetes": k}
	if selected {
		out["baseline_observation_id"] = id
	}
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

func baseline(id domain.ObservationID, scheduled bool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dsn := os.Getenv("LAUNCHPAD_DATABASE_URL")
	db, err := postgres.Open(ctx, dsn)
	// A new devlab Pod can reach DNS before its network policy permits
	// PostgreSQL. Retry only initial network failures, never a check or write.
	for attempt := 1; scheduled && attempt < 5 && err != nil; attempt++ {
		var network *net.OpError
		if !errors.As(err, &network) {
			break
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
		db, err = postgres.Open(ctx, dsn)
	}
	if err != nil {
		return false
	}
	defer db.Close()
	target := operator.Target()
	if id != "" {
		b, err := db.SelectBaseline(ctx, target, id)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Selection rejected. Check scope, current destination, expected GitOps commit and matched OCI artifact.")
			return false
		}
		return json.NewEncoder(os.Stdout).Encode(b) == nil
	}
	skip, err := db.WithBaseline(ctx, target, func(selection postgres.Selection) error {
		checks := operator.Checks{Selection: &selection}
		if !run(selection.Observation(), os.Stdout, checks.Argo, checks.Kubernetes, true) {
			return fmt.Errorf("incomplete baseline check")
		}
		return nil
	})
	if err != nil {
		return false
	}
	if skip == "" {
		return true
	}
	if scheduled {
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"skipped": skip}) == nil
	}
	fmt.Fprintln(os.Stderr, "Baseline check skipped:", skip)
	return false
}
