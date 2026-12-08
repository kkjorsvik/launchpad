package providers

import (
	"context"
	"errors"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

// ConnectionLoader is an internal organization-scoped runtime read, not a
// management endpoint. Callers must first authorize service access.
type ConnectionLoader interface {
	LoadProviderConnection(context.Context, domain.OrganizationID, domain.ProviderConnectionID) (domain.ProviderConnection, error)
}

type Runtime struct {
	store       ConnectionLoader
	credentials *EnvCredentials
	legacy      sourcecontrol.Verifier
}

func NewRuntime(store ConnectionLoader, credentials *EnvCredentials, legacy sourcecontrol.Verifier) *Runtime {
	return &Runtime{store: store, credentials: credentials, legacy: legacy}
}

// SourceVerifier constructs a fresh client per verification operation. No client
// or token cache survives this session; updates/rotation affect the next call.
func (r *Runtime) SourceVerifier(ctx context.Context, org domain.OrganizationID, link domain.ServiceRepository) (sourcecontrol.Verifier, domain.SourceVerificationState, error) {
	state := domain.SourceVerificationState{ConnectionID: link.ProviderConnectionID, RoutingRevision: link.RoutingRevision}
	if link.Repository.OrganizationID != org {
		return nil, state, sourcecontrol.ErrNotConfigured
	}
	if link.ProviderConnectionID == "" {
		if r.legacy == nil {
			return nil, state, sourcecontrol.ErrNotConfigured
		}
		return r.legacy, state, nil
	}
	if r.store == nil {
		return nil, state, sourcecontrol.ErrNotConfigured
	}
	c, err := r.store.LoadProviderConnection(ctx, org, link.ProviderConnectionID)
	if err != nil || c.ID != link.ProviderConnectionID || c.OrganizationID != org || !c.Enabled || c.Revision < 1 {
		return nil, state, sourcecontrol.ErrNotConfigured
	}
	if err := Validate(c.ProviderConnectionSettings); err != nil {
		return nil, state, sourcecontrol.ErrNotConfigured
	}
	registered := registry[c.ProviderType]
	if registered.constructSourceVerifier == nil {
		return nil, state, sourcecontrol.ErrNotConfigured
	}
	key, err := r.credentials.resolve(c, registered.credentialSlot)
	if err != nil {
		return nil, state, sourcecontrol.ErrNotConfigured
	}
	defer clear(key)
	verifier, err := registered.constructSourceVerifier(c.ProviderConnectionSettings, key)
	if err != nil {
		return nil, state, sourcecontrol.ErrNotConfigured
	}
	state.ConnectionRevision = c.Revision
	return &currentVerifier{runtime: r, connection: c, verifier: verifier}, state, nil
}

// Recheck before and after each remote operation. Persistence performs an
// additional transactional route/revision check before accepting the result.
type currentVerifier struct {
	runtime    *Runtime
	connection domain.ProviderConnection
	verifier   sourcecontrol.Verifier
}

func (v *currentVerifier) current(ctx context.Context) error {
	c, err := v.runtime.store.LoadProviderConnection(ctx, v.connection.OrganizationID, v.connection.ID)
	if err != nil || !c.Enabled || c.ID != v.connection.ID || c.OrganizationID != v.connection.OrganizationID || c.Revision != v.connection.Revision {
		return sourcecontrol.ErrNotConfigured
	}
	return nil
}
func (v *currentVerifier) VerifyRepository(ctx context.Context, url, path string) (sourcecontrol.RepositoryVerification, error) {
	if err := v.current(ctx); err != nil {
		return sourcecontrol.RepositoryVerification{}, err
	}
	result, err := v.verifier.VerifyRepository(ctx, url, path)
	if err != nil {
		return sourcecontrol.RepositoryVerification{}, safeProviderError(err)
	}
	if err := v.current(ctx); err != nil {
		return sourcecontrol.RepositoryVerification{}, err
	}
	return result, nil
}
func (v *currentVerifier) VerifyCommit(ctx context.Context, url, commit string) error {
	if err := v.current(ctx); err != nil {
		return err
	}
	if err := v.verifier.VerifyCommit(ctx, url, commit); err != nil {
		return safeProviderError(err)
	}
	return v.current(ctx)
}
func safeProviderError(err error) error {
	for _, safe := range []error{sourcecontrol.ErrNotConfigured, sourcecontrol.ErrUnsupportedRepository, sourcecontrol.ErrRepositoryUnavailable, sourcecontrol.ErrSourcePathUnavailable, sourcecontrol.ErrCommitUnavailable} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	return sourcecontrol.ErrProviderUnavailable
}
