package domain

type ReleaseArtifactID string
type ArtifactType string

const (
	ArtifactOCIImage     ArtifactType = "oci-image"
	ArtifactStaticBundle ArtifactType = "static-bundle"
)

// ArtifactSpec is immutable release input. Locator contains only identity,
// never credentials or signed URLs. Legacy images have unknown locator/media.
type ArtifactSpec struct {
	Name      string
	Type      ArtifactType
	Digest    string
	MediaType string
	Locator   map[string]string
}

type ReleaseArtifact struct {
	ID ReleaseArtifactID
	ArtifactSpec
}
