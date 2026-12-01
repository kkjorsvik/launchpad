package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/kkjorsvik/launchpad/platform/worker"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Printf("launchpad-worker: %v", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("launchpad-worker", flag.ContinueOnError)
	apiURL := flags.String("api-url", envOr("LAUNCHPAD_WORKER_API_URL", "http://127.0.0.1:8766"), "loopback Launchpad API URL")
	workerID := flags.String("worker-id", envOr("LAUNCHPAD_WORKER_ID", "local-worker"), "worker identifier")
	validateOnly := flags.Bool("validate-only", false, "required safety mode; never runs cloud actions")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: launchpad-worker --validate-only")
	}
	if !*validateOnly {
		return errors.New("refusing to start without --validate-only; this worker has no cloud executor")
	}
	token := os.Getenv("LAUNCHPAD_WORKER_TOKEN")
	client, err := worker.NewClient(*apiURL, token, *workerID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := worker.RunOnce(ctx, client)
	if err != nil {
		if result.JobID != "" {
			fmt.Printf("job=%s status=%s outcome=%s code=%s\n", result.JobID, result.Status, result.Outcome, result.OutcomeCode)
		}
		return err
	}
	if result.Status == "queue_empty" {
		fmt.Println("queue empty; no job claimed")
		return nil
	}
	fmt.Printf("job=%s status=%s outcome=%s code=%s\n", result.JobID, result.Status, result.Outcome, result.OutcomeCode)
	return nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
