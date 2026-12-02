package sourcecontrol

import (
	"context"
	"errors"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

var (
	ErrNotConfigured         = errors.New("source control provider is not configured")
	ErrUnsupportedRepository = errors.New("repository host is not supported")
	ErrRepositoryUnavailable = errors.New("repository is unavailable to the configured installation")
	ErrSourcePathUnavailable = errors.New("repository source directory is unavailable")
	ErrCommitUnavailable     = errors.New("commit is unavailable in the repository")
	ErrProviderUnavailable   = errors.New("source control provider is unavailable")
)

type RepositoryVerification struct {
	VerificationState *domain.SourceVerificationState
	Provider          string
	ExternalID        string
	DefaultBranch     string
	VerifiedAt        time.Time
}

type Verifier interface {
	VerifyRepository(context.Context, string, string) (RepositoryVerification, error)
	VerifyCommit(context.Context, string, string) error
}
