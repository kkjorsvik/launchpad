package operator

import (
	"context"
	"os"
	"strconv"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
	"github.com/kkjorsvik/launchpad/platform/woodpecker"
)

func Woodpecker(id domain.ObservationID) (domain.WoodpeckerCheck, error) {
	env := func(key string) string { return os.Getenv("LAUNCHPAD_WOODPECKER_" + key) }
	ca, err := roots(env("CA"))
	if err != nil {
		return domain.WoodpeckerCheck{}, errConfig
	}
	repo, err := strconv.ParseInt(env("REPO_ID"), 10, 64)
	if err != nil {
		return domain.WoodpeckerCheck{}, errConfig
	}
	c, err := woodpecker.New(woodpecker.Binding{
		Organization: domain.OrganizationID(env("ORG")),
		Service:      domain.ServiceID(env("SERVICE")),
		Environment:  domain.EnvironmentID(env("ENVIRONMENT")),
		Instance:     env("INSTANCE"),
		Origin:       env("ORIGIN"),
		Repository:   env("REPO"),
		RepositoryID: repo,
		Job:          env("JOB"),
		GitOpsPush:   env("LANE") == "gitops-push",
		DirectPush:   env("LANE") == "direct-push-no-overrides",
	}, env("TOKEN"), ca)
	if err != nil {
		return domain.WoodpeckerCheck{}, errConfig
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	db, err := postgres.Open(ctx, os.Getenv("LAUNCHPAD_DATABASE_URL"))
	if err != nil {
		return domain.WoodpeckerCheck{}, err
	}
	defer db.Close()
	return db.CheckWoodpecker(ctx, id, c)
}
