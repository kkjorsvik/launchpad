package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/kkjorsvik/launchpad/platform/artifacts"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// TypedReleaseRepository registers releases that carry typed artifacts. It is
// separate from ManagementRepository so existing adapters keep serving the
// legacy image-only route unchanged.
type TypedReleaseRepository interface {
	CreateReleaseWithArtifacts(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, string, []domain.ReleaseSourceRegistration, []domain.ArtifactSpec) (domain.Release, error)
}

// 100 artifacts with maximal locators exceed the 16 KiB default used by other
// management requests, so typed release registration may use up to 128 KiB.
// Requests that do not use the typed form keep the original 16 KiB cap.
const (
	releaseBodyLimit       = 128 * 1024
	releaseLegacyBodyLimit = 16 * 1024
)

// createReleaseInput accepts exactly one of two artifact forms:
//
//   - legacy: "image_digest" (one OCI image, no metadata beyond the digest);
//   - typed:  "artifacts" (1-100 named, typed, immutable artifacts).
//
// Pointers distinguish "absent" from "present but empty": supplying both forms,
// even when they agree, is rejected rather than reconciled.
type createReleaseInput struct {
	SourceCommit string `json:"source_commit"`
	Sources      []struct {
		ServiceRepositoryID domain.ServiceRepositoryID `json:"service_repository_id"`
		Commit              string                     `json:"commit"`
	} `json:"sources"`
	ImageDigest *string              `json:"image_digest"`
	Artifacts   *[]releaseArtifactIn `json:"artifacts"`
}

// releaseArtifactIn is the closed client-supplied artifact description. The
// artifact ID is server-assigned and cannot be provided.
type releaseArtifactIn struct {
	Name      string              `json:"name"`
	Type      domain.ArtifactType `json:"type"`
	Digest    string              `json:"digest"`
	MediaType string              `json:"media_type"`
	Locator   map[string]string   `json:"locator"`
}

type releaseArtifactResponse struct {
	ID        domain.ReleaseArtifactID `json:"id"`
	Name      string                   `json:"name"`
	Type      domain.ArtifactType      `json:"type"`
	Digest    string                   `json:"digest"`
	MediaType string                   `json:"media_type"`
	Locator   map[string]string        `json:"locator"`
}

func formatReleaseArtifacts(release domain.Release) []releaseArtifactResponse {
	response := make([]releaseArtifactResponse, 0, len(release.Artifacts))
	for _, artifact := range release.Artifacts {
		locator := artifact.Locator
		if locator == nil {
			locator = map[string]string{} // legacy artifacts have an unknown, empty locator
		}
		response = append(response, releaseArtifactResponse{ID: artifact.ID, Name: artifact.Name, Type: artifact.Type,
			Digest: artifact.Digest, MediaType: artifact.MediaType, Locator: locator})
	}
	return response
}

// artifactSpecs converts client input to domain specs and validates it with the
// domain's own rules (closed locator schemas: no credentials, query strings,
// signed URLs or traversal). The returned code is the API error to report.
func artifactSpecs(input []releaseArtifactIn) ([]domain.ArtifactSpec, string) {
	specs := make([]domain.ArtifactSpec, 0, len(input))
	for _, in := range input {
		switch in.Type {
		case domain.ArtifactOCIImage, domain.ArtifactStaticBundle:
		default:
			return nil, "unsupported_artifact_type"
		}
		locator := make(map[string]string, len(in.Locator))
		for key, value := range in.Locator {
			locator[key] = value
		}
		specs = append(specs, domain.ArtifactSpec{Name: in.Name, Type: in.Type, Digest: in.Digest, MediaType: in.MediaType, Locator: locator})
	}
	if artifacts.Validate(specs) != nil {
		return nil, "invalid_release_artifacts"
	}
	return specs, ""
}

// releaseMatchesSpecs is defense in depth against an adapter that returns a
// release other than the one requested.
func releaseMatchesSpecs(release domain.Release, serviceID domain.ServiceID, specs []domain.ArtifactSpec) bool {
	if release.ServiceID != serviceID || release.ID == "" || len(release.Artifacts) != len(specs) {
		return false
	}
	want := make(map[string]domain.ArtifactSpec, len(specs))
	for _, spec := range specs {
		want[spec.Name] = spec
	}
	for _, artifact := range release.Artifacts {
		spec, ok := want[artifact.Name]
		if !ok || artifact.ID == "" || artifact.Type != spec.Type || artifact.Digest != spec.Digest || artifact.MediaType != spec.MediaType {
			return false
		}
		delete(want, artifact.Name)
	}
	return len(want) == 0
}

// releaseExecutable reports whether Launchpad's existing (validate-only)
// deployment path understands the release: exactly one OCI image, which is the
// only shape that has a compatibility image digest. Other typed releases are
// catalog records only; no execution exists for them.
func releaseExecutable(release domain.Release) bool { return release.ImageDigest != "" }

// decodeJSONBodyLimit is decodeJSONBody with an explicit size cap.
func decodeJSONBodyLimit(w http.ResponseWriter, r *http.Request, destination any, limit int64) bool {
	_, ok := decodeJSONBodyMeasured(w, r, destination, limit)
	return ok
}

// decodeJSONBodyMeasured also reports the request body size, so a handler can
// apply a tighter cap to request shapes that never need the larger one.
func decodeJSONBodyMeasured(w http.ResponseWriter, r *http.Request, destination any, limit int64) (int, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_body")
		return 0, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_body")
		return 0, false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_request_body")
		return 0, false
	}
	return len(raw), true
}
