package domain

import (
	"errors"
	"regexp"
)

var (
	commitHashPattern  = regexp.MustCompile(`^(?:[a-fA-F0-9]{40}|[a-fA-F0-9]{64})$`)
	imageDigestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
)

var ErrInvalidReleaseArtifact = errors.New("release requires a full commit hash and sha256 image digest")

// ValidateReleaseArtifact checks that a release points to an immutable source
// revision and OCI image digest. It does not verify that either artifact exists.
func ValidateReleaseArtifact(sourceCommit, imageDigest string) error {
	if !commitHashPattern.MatchString(sourceCommit) || !imageDigestPattern.MatchString(imageDigest) {
		return ErrInvalidReleaseArtifact
	}
	return nil
}
