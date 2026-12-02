// Package providers describes compiled provider implementations. Registration is
// explicit and immutable. Runtime construction is capability-specific; credential
// resolution is restricted to the operator-owned allowlist.
package providers

import (
	"strconv"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol/githubapp"
)

var _ sourcecontrol.Verifier = (*githubapp.Client)(nil)

type registration struct {
	constructSourceVerifier func(domain.ProviderConnectionSettings, []byte) (sourcecontrol.Verifier, error)
	implementation          any
	validate                func(domain.ProviderConnectionSettings) error
}

// A typed nil is sufficient for interface discovery. No provider methods are
// invoked here. Future capabilities must have their own small interfaces.
var registry = map[domain.ProviderType]registration{
	"github": {implementation: (*githubapp.Client)(nil), validate: validateGitHub, constructSourceVerifier: func(s domain.ProviderConnectionSettings, key []byte) (sourcecontrol.Verifier, error) {
		return githubapp.NewWithPrivateKey(s.Configuration["app_id"], key)
	}},
}

func Capabilities(providerType domain.ProviderType) []domain.ProviderCapability {
	result := make([]domain.ProviderCapability, 0)
	registered, ok := registry[providerType]
	if !ok {
		return result
	}
	if _, ok := registered.implementation.(sourcecontrol.Verifier); ok {
		result = append(result, domain.ProviderCapabilitySourceVerification)
	}
	return result
}

func Validate(settings domain.ProviderConnectionSettings) error {
	registered, ok := registry[settings.ProviderType]
	if !ok {
		return domain.ErrUnsupportedProviderType
	}
	if err := settings.Validate(); err != nil {
		return err
	}
	return registered.validate(settings)
}

func validateGitHub(settings domain.ProviderConnectionSettings) error {
	// This matches the existing github.com-only adapter. Arbitrary URLs could
	// contain credentials and are not supported by that adapter anyway.
	if len(settings.Configuration) != 2 || settings.Configuration["endpoint"] != "https://api.github.com" {
		return domain.ErrInvalidProviderConnection
	}
	appID := settings.Configuration["app_id"]
	id, err := strconv.ParseInt(appID, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != appID {
		return domain.ErrInvalidProviderConnection
	}
	if len(settings.CredentialReferences) != 1 {
		return domain.ErrInvalidProviderConnection
	}
	ref, ok := settings.CredentialReferences["private_key"]
	if !ok || ref.Validate() != nil {
		return domain.ErrInvalidProviderConnection
	}
	return nil
}
