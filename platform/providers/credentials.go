package providers

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol/forgejo"
)

var ErrCredentialUnavailable = errors.New("provider credential unavailable")
var ErrInvalidCredentialPolicy = errors.New("invalid provider credential policy")

const maxCredentialBytes = 64 << 10

// CredentialGrant is operator-owned configuration, never an API or DB record.
// An exact connection and slot binding prevents cross-tenant/provider reuse.
type CredentialGrant struct {
	OrganizationID domain.OrganizationID       `json:"organization_id"`
	ConnectionID   domain.ProviderConnectionID `json:"connection_id"`
	ProviderType   domain.ProviderType         `json:"provider_type"`
	Slot           string                      `json:"slot"`
	Reference      domain.CredentialReference  `json:"reference"`
	BaseURL        string                      `json:"base_url,omitempty"`
}

// EnvCredentials is an immutable allowlist. It intentionally has no filesystem
// access or general secret-manager interface. An empty policy denies everything.
type EnvCredentials struct{ grants map[CredentialGrant]struct{} }

func NewEnvCredentials(policy string) (*EnvCredentials, error) {
	result := &EnvCredentials{grants: make(map[CredentialGrant]struct{})}
	if policy == "" {
		return result, nil
	}
	if len(policy) > 64<<10 {
		return nil, ErrInvalidCredentialPolicy
	}
	decoder := json.NewDecoder(strings.NewReader(policy))
	decoder.DisallowUnknownFields()
	var grants []CredentialGrant
	if err := decoder.Decode(&grants); err != nil {
		return nil, ErrInvalidCredentialPolicy
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, ErrInvalidCredentialPolicy
	}
	for _, g := range grants {
		registered, ok := registry[g.ProviderType]
		if g.OrganizationID == "" || g.ConnectionID == "" || !ok || registered.credentialSlot != g.Slot || g.Reference.Validate() != nil || !strings.HasPrefix(string(g.Reference), "env:") || (registered.pinsBaseURL && forgejo.ValidateBaseURL(g.BaseURL) != nil) || (!registered.pinsBaseURL && g.BaseURL != "") {
			return nil, ErrInvalidCredentialPolicy
		}
		if _, exists := result.grants[g]; exists {
			return nil, ErrInvalidCredentialPolicy
		}
		result.grants[g] = struct{}{}
	}
	return result, nil
}

func (r *EnvCredentials) resolve(c domain.ProviderConnection, slot string) ([]byte, error) {
	if r == nil || !c.Enabled {
		return nil, ErrCredentialUnavailable
	}
	ref := c.CredentialReferences[slot]
	grant := CredentialGrant{OrganizationID: c.OrganizationID, ConnectionID: c.ID, ProviderType: c.ProviderType, Slot: slot, Reference: ref}
	if registered, ok := registry[c.ProviderType]; ok && registered.pinsBaseURL {
		grant.BaseURL = c.Configuration["base_url"]
	}
	if _, ok := r.grants[grant]; !ok {
		return nil, ErrCredentialUnavailable
	}
	// No LookupEnv occurs before the exact authorization check above.
	value, ok := os.LookupEnv(strings.TrimPrefix(string(ref), "env:"))
	if !ok || len(value) == 0 || len(value) > maxCredentialBytes {
		return nil, ErrCredentialUnavailable
	}
	return []byte(value), nil
}
