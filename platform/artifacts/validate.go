// Package artifacts validates immutable artifact identities without accessing
// artifact storage or invoking a build.
package artifacts

import (
	"github.com/kkjorsvik/launchpad/platform/domain"
	"regexp"
	"strings"
)

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
var registryPattern = regexp.MustCompile(`^[a-z0-9]+(?:[.-][a-z0-9]+)*(?::[0-9]{1,5})?$`)
var repositoryPattern = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*$`)
var bucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)
var versionPattern = regexp.MustCompile(`^[A-Za-z0-9_+./=-]+$`)

func Validate(specs []domain.ArtifactSpec) error {
	if len(specs) == 0 || len(specs) > 100 {
		return domain.ErrInvalidReleaseArtifact
	}
	seen := map[string]bool{}
	for _, s := range specs {
		if !namePattern.MatchString(s.Name) || seen[s.Name] || domain.ValidateImageDigest(s.Digest) != nil {
			return domain.ErrInvalidReleaseArtifact
		}
		seen[s.Name] = true
		switch s.Type {
		case domain.ArtifactOCIImage:
			if s.MediaType != "application/vnd.oci.image.manifest.v1+json" && s.MediaType != "application/vnd.oci.image.index.v1+json" && s.MediaType != "application/vnd.docker.distribution.manifest.v2+json" && s.MediaType != "application/vnd.docker.distribution.manifest.list.v2+json" {
				return domain.ErrInvalidReleaseArtifact
			}
			if len(s.Locator) != 2 || len(s.Locator["registry"]) > 253 || !registryPattern.MatchString(s.Locator["registry"]) || len(s.Locator["repository"]) > 255 || !repositoryPattern.MatchString(s.Locator["repository"]) {
				return domain.ErrInvalidReleaseArtifact
			}
		case domain.ArtifactStaticBundle:
			if s.MediaType != "application/zip" && s.MediaType != "application/gzip" {
				return domain.ErrInvalidReleaseArtifact
			}
			if len(s.Locator) != 3 || !bucketPattern.MatchString(s.Locator["bucket"]) || len(s.Locator["key"]) > 1024 || !keyPattern.MatchString(s.Locator["key"]) || len(s.Locator["version_id"]) > 1024 || !versionPattern.MatchString(s.Locator["version_id"]) || s.Locator["version_id"] == "null" {
				return domain.ErrInvalidReleaseArtifact
			}
			for _, segment := range strings.Split(s.Locator["key"], "/") {
				if segment == "" || segment == "." || segment == ".." {
					return domain.ErrInvalidReleaseArtifact
				}
			}
		default:
			return domain.ErrInvalidReleaseArtifact
		}
	}
	return nil
}

// LegacyImage preserves exactly what older callers know; never infer registry
// or media type from a digest.
func LegacyImage(digest string) domain.ArtifactSpec {
	return domain.ArtifactSpec{Name: "image", Type: domain.ArtifactOCIImage, Digest: digest, Locator: map[string]string{}}
}
