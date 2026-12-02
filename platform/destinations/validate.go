// Package destinations validates non-secret destination identities. It performs
// no provider calls and does not declare execution capabilities.
package destinations

import (
	"regexp"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

var (
	account       = regexp.MustCompile(`^[0-9]{12}$`)
	region        = regexp.MustCompile(`^[a-z]{2}(?:-[a-z0-9]+){1,3}-[0-9]{1,2}$`)
	resourceName  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)
	dnsLabel      = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	prefixSegment = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	ipv4Shape     = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$`)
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
	case domain.DestinationKubernetes:
		if len(s.Locator) != 4 || !validDNSName(s.Locator["cluster_id"], 253) || ipv4Shape.MatchString(s.Locator["cluster_id"]) || !dnsLabel.MatchString(s.Locator["namespace"]) || !validDNSName(s.Locator["workload_name"], 253) || !validWorkloadKind(s.Locator["workload_kind"]) {
			return domain.ErrInvalidDestinationBinding
		}
	case domain.DestinationS3:
		prefix, hasPrefix := s.Locator["prefix"]
		if len(s.Locator) != 4 || !account.MatchString(s.Locator["account_id"]) || !region.MatchString(s.Locator["region"]) || !validBucket(s.Locator["bucket"]) || !hasPrefix || !validPrefix(prefix) {
			return domain.ErrInvalidDestinationBinding
		}
	default:
		return domain.ErrInvalidDestinationBinding
	}
	return nil
}

// validDNSName accepts a conservative DNS-subdomain identifier, without
// normalization. Cluster IDs are assigned by operators, not resolved as hosts.
func validDNSName(value string, max int) bool {
	if len(value) == 0 || len(value) > max {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func validWorkloadKind(kind string) bool {
	switch kind {
	case "deployment", "statefulset", "daemonset", "cronjob":
		return true
	default:
		return false
	}
}

func validBucket(value string) bool {
	// Restrict to ordinary DNS-compatible bucket identities, excluding special
	// bucket/access-point aliases and reserved naming families.
	if len(value) < 3 || !validDNSName(value, 63) || ipv4Shape.MatchString(value) {
		return false
	}
	for _, prefix := range []string{"xn--", "sthree-", "amzn-s3-demo-"} {
		if strings.HasPrefix(value, prefix) {
			return false
		}
	}
	for _, suffix := range []string{"-s3alias", "--ol-s3", ".mrap", "--x-s3", "--table-s3"} {
		if strings.HasSuffix(value, suffix) {
			return false
		}
	}
	return true
}

// A prefix denotes a directory boundary, not an arbitrary object-key prefix.
// Empty is bucket root; otherwise no trailing slash or empty/dot segments.
func validPrefix(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 1022 {
		return false
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "." || segment == ".." || !prefixSegment.MatchString(segment) {
			return false
		}
	}
	return true
}
