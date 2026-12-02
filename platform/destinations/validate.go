// Package destinations validates non-secret destination identities. It performs
// no provider calls and does not declare execution capabilities.
package destinations

import (
	"regexp"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

var (
	account      = regexp.MustCompile(`^[0-9]{12}$`)
	region       = regexp.MustCompile(`^[a-z]{2}(?:-[a-z0-9]+){1,3}-[0-9]{1,2}$`)
	resourceName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)
)

// Validate applies a closed schema for each supported destination type.
func Validate(s domain.DestinationBindingSettings) error {
	if s.ExecutionConnectionID != nil && *s.ExecutionConnectionID == "" {
		return domain.ErrInvalidDestinationBinding
	}
	switch s.DestinationType {
	case domain.DestinationECS:
		if len(s.Locator) != 4 || !account.MatchString(s.Locator["account_id"]) || !region.MatchString(s.Locator["region"]) || !resourceName.MatchString(s.Locator["cluster"]) || !resourceName.MatchString(s.Locator["service"]) {
			return domain.ErrInvalidDestinationBinding
		}
	default:
		return domain.ErrInvalidDestinationBinding
	}
	return nil
}
