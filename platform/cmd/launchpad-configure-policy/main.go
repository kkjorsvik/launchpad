package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/internal/operator"
	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
)

type options struct {
	action     string
	expected   int64
	argo, kube time.Duration
}

func parse(args []string) (options, bool) {
	var o options
	if len(args) == 0 {
		return o, false
	}
	o.action = args[0]
	if o.action == "history" {
		return o, len(args) == 1
	}
	if o.action != "enable" && o.action != "disable" {
		return o, false
	}
	fs := flag.NewFlagSet("policy", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Int64Var(&o.expected, "expected-revision", -1, "current revision")
	if o.action == "enable" {
		fs.DurationVar(&o.argo, "argo", postgres.DefaultFreshness, "Argo CD freshness")
		fs.DurationVar(&o.kube, "kubernetes", postgres.DefaultFreshness, "Kubernetes freshness")
	}
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || o.expected < 0 {
		return o, false
	}
	if o.action == "enable" && (!postgres.ValidFreshness(o.argo) || !postgres.ValidFreshness(o.kube)) {
		return o, false
	}
	return o, true
}

func main() {
	o, ok := parse(os.Args[1:])
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: launchpad-configure-policy history | enable --expected-revision N [--argo 30m] [--kubernetes 30m] | disable --expected-revision N\nFreshness must be whole seconds from 1s through 24h.")
		os.Exit(2)
	}
	if err := run(o); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			fmt.Fprintln(os.Stderr, "Configuration conflict. Read history and retry with the current revision.")
		} else {
			fmt.Fprintln(os.Stderr, "Configuration incomplete. Check operator access, selected target and output.")
		}
		os.Exit(1)
	}
}

func run(o options) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := postgres.Open(ctx, os.Getenv("LAUNCHPAD_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	t := operator.Target()
	var out any
	if o.action == "history" {
		out, err = db.PolicyHistory(ctx, t)
	} else {
		out, err = db.ConfigurePolicy(ctx, t, o.expected, o.action == "enable", o.argo, o.kube)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}
