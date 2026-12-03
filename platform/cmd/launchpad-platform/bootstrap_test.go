package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
)

func TestBootstrapDatabaseWait(t *testing.T) {
	transient := errors.New("database not ready")
	calls := 0
	store := &postgres.Store{}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := awaitBootstrapStore(ctx, time.Millisecond, func(context.Context) (*postgres.Store, error) {
		calls++
		if calls < 3 {
			return nil, transient
		}
		return store, nil
	})
	if got != store || err != nil || calls != 3 {
		t.Fatal("did not recover from transient connection errors")
	}
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if _, err := awaitBootstrapStore(ctx, time.Hour, func(context.Context) (*postgres.Store, error) {
		return nil, transient
	}); !errors.Is(err, transient) {
		t.Fatal("did not return on cancellation")
	}
}
