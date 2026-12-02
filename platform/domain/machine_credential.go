package domain

import (
	"errors"
	"regexp"
	"time"
)

type MachineCredentialID string

var ErrInvalidMachineCredential = errors.New("invalid machine credential settings")

const MaxMachineCredentialLifetime = 90 * 24 * time.Hour
const MaxMachineCredentialGrants = 64

// MachineSource is operator-registered run provenance, not a network endpoint.
type MachineSource struct{ System, Instance string }

var sourcePart = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

func (s MachineSource) Validate() error {
	if !sourcePart.MatchString(s.System) || !sourcePart.MatchString(s.Instance) {
		return ErrInvalidMachineIdentity
	}
	return nil
}

// MachineCredential contains only administrative metadata. Verification
// material is private to persistence; plaintext is returned once on issue.
type MachineCredential struct {
	ID                MachineCredentialID
	OrganizationID    OrganizationID
	MachineIdentityID MachineIdentityID
	GrantIDs          []MachineGrantID
	CreatedBy         UserID
	CreatedAt         time.Time
	ExpiresAt         time.Time
	LastUsedAt        *time.Time
	RevokedBy         *UserID
	RevokedAt         *time.Time
	RotatedFrom       *MachineCredentialID
}

func ValidateMachineCredentialSettings(grants []MachineGrantID, now, expires time.Time) error {
	if len(grants) == 0 || len(grants) > MaxMachineCredentialGrants || !expires.After(now) || expires.After(now.Add(MaxMachineCredentialLifetime)) {
		return ErrInvalidMachineCredential
	}
	seen := make(map[MachineGrantID]bool)
	for _, g := range grants {
		if g == "" || seen[g] {
			return ErrInvalidMachineCredential
		}
		seen[g] = true
	}
	return nil
}

type MachineAuthenticationMethod string

const MachineAuthenticationCredential MachineAuthenticationMethod = "opaque-credential"

// MachinePrincipal is produced by trusted authentication code only. Future
// federation will use the same machine ID and a separate verified method.
type MachinePrincipal struct {
	OrganizationID       OrganizationID
	MachineIdentityID    MachineIdentityID
	AuthenticationMethod MachineAuthenticationMethod
	CredentialID         MachineCredentialID
	Source               MachineSource
}
