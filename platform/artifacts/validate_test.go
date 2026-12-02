package artifacts

import (
	"github.com/kkjorsvik/launchpad/platform/domain"
	"strings"
	"testing"
)

func TestArtifactValidation(t *testing.T) {
	valid := func() domain.ArtifactSpec {
		return domain.ArtifactSpec{Name: "site", Type: domain.ArtifactStaticBundle, Digest: "sha256:" + strings.Repeat("a", 64), MediaType: "application/zip", Locator: map[string]string{"bucket": "test-bucket", "key": "build/site.zip", "version_id": "version-1"}}
	}
	image := domain.ArtifactSpec{Name: "image", Type: domain.ArtifactOCIImage, Digest: "sha256:" + strings.Repeat("b", 64), MediaType: "application/vnd.oci.image.manifest.v1+json", Locator: map[string]string{"registry": "registry.example", "repository": "team/service"}}
	if err := Validate([]domain.ArtifactSpec{valid(), image}); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*domain.ArtifactSpec){
		func(s *domain.ArtifactSpec) { s.Type = "unknown" }, func(s *domain.ArtifactSpec) { s.Digest = "latest" }, func(s *domain.ArtifactSpec) { s.Locator["key"] = "../secret" }, func(s *domain.ArtifactSpec) { s.Locator["version_id"] = "null" }, func(s *domain.ArtifactSpec) { s.Locator["token"] = "canary" }, func(s *domain.ArtifactSpec) { s.MediaType = "text/html" },
	} {
		s := valid()
		mutate(&s)
		if Validate([]domain.ArtifactSpec{s}) == nil {
			t.Fatal("invalid artifact accepted")
		}
	}
	if Validate([]domain.ArtifactSpec{valid(), valid()}) == nil || Validate(nil) == nil {
		t.Fatal("invalid set accepted")
	}
	image.Locator["registry"] = "https://user:pass@registry.example"
	if Validate([]domain.ArtifactSpec{image}) == nil {
		t.Fatal("credential-bearing locator accepted")
	}
}
