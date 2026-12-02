package domain

import (
	"errors"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
)

type ProviderConnectionID string
type ProviderType string
type ProviderCapability string

const ProviderCapabilitySourceVerification ProviderCapability = "source-verification"

var ErrInvalidProviderConnection = errors.New("invalid provider connection")
var ErrUnsupportedProviderType = errors.New("unsupported provider type")

// CredentialReference identifies externally held material. It never resolves it.
// Only env names and clean absolute file paths are accepted in this increment.
type CredentialReference string

var environmentReference = regexp.MustCompile(`^env:[A-Z_][A-Z0-9_]{0,127}$`)
var fileReference = regexp.MustCompile(`^file:/[A-Za-z0-9_./-]+$`)

func (r CredentialReference) Validate() error {
	value := string(r)
	if environmentReference.MatchString(value) {
		return nil
	}
	if len(value) <= 1024 && fileReference.MatchString(value) {
		target := strings.TrimPrefix(value, "file:")
		if target != "/" && path.Clean(target) == target {
			return nil
		}
	}
	return ErrInvalidProviderConnection
}

// ProviderConnectionSettings contains only administrator-owned integration
// settings, never application requirements or capability assertions. Provider
// packages validate their own configuration and credential slot allowlists.
type ProviderConnectionSettings struct {
	Name                 string
	ProviderType         ProviderType
	Enabled              bool
	Configuration        map[string]string
	CredentialReferences map[string]CredentialReference
}

func (s ProviderConnectionSettings) Validate() error {
	if strings.TrimSpace(s.Name) != s.Name || s.Name == "" || len(s.Name) > 120 || s.ProviderType == "" {
		return ErrInvalidProviderConnection
	}
	for _, c := range s.Name {
		if unicode.IsControl(c) {
			return ErrInvalidProviderConnection
		}
	}
	for _, ref := range s.CredentialReferences {
		if err := ref.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// ProviderConnection identity and ownership never change. Capabilities are
// deliberately absent: they are derived from compiled implementations on read.
type ProviderConnection struct {
	Revision       int64
	ID             ProviderConnectionID
	OrganizationID OrganizationID
	ProviderConnectionSettings
	CreatedBy UserID
	UpdatedBy UserID
	CreatedAt time.Time
	UpdatedAt time.Time
}
