package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/kkjorsvik/launchpad/platform/internal/operator"
	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
)

func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: launchpad-evaluate-policy")
		os.Exit(2)
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Evaluation incomplete. Check database access, selected baseline, operator target and output.")
		os.Exit(1)
	}
}
func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := postgres.Open(ctx, os.Getenv("LAUNCHPAD_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	decision, err := db.EvaluatePolicy(ctx, operator.Target())
	if errors.Is(err, postgres.ErrPolicyDisabled) {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"status": "disabled", "configuration_revision": decision.ConfigurationRevision})
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(decision)
}
