package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/internal/operator"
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
	check, err := operator.Argo(domain.ObservationID(os.Args[1]))
	if err == postgres.ErrMissingGitOps {
		fmt.Fprintln(os.Stderr, err)
		return false
	}
	return err == nil && json.NewEncoder(os.Stdout).Encode(check) == nil
}
