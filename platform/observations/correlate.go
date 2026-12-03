package observations

import (
	"reflect"
	"sort"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func artifactKeys(artifacts []domain.ObservedArtifact) []string {
	keys := make([]string, 0, len(artifacts))
	for _, a := range artifacts {
		keys = append(keys, string(a.Type)+":"+a.Digest)
	}
	sort.Strings(keys)
	return keys
}
func registeredKeys(artifacts []domain.ReleaseArtifact) []string {
	keys := make([]string, 0, len(artifacts))
	for _, a := range artifacts {
		keys = append(keys, string(a.Type)+":"+a.Digest)
	}
	sort.Strings(keys)
	return keys
}
func subset(a, b []string) bool {
	if len(a) > len(b) {
		return false
	}
	i := 0
	for _, key := range b {
		if i < len(a) && a[i] == key {
			i++
		}
	}
	return i == len(a)
}

// sourceMatch compares exact multiplicities. URL-less claims match remaining
// commits only when unambiguous; legacy releases have only a primary commit.
func sourceMatch(claims []domain.ObservedSource, r domain.Release) (bool, bool) {
	if len(claims) == 0 {
		return false, false
	}
	if len(r.Sources) == 0 {
		return len(claims) == 1 && claims[0].RepositoryURL == "" && claims[0].Commit == strings.ToLower(r.SourceCommit), len(claims) != 1 || claims[0].Commit != strings.ToLower(r.SourceCommit)
	}
	if len(claims) != len(r.Sources) {
		return false, true
	}
	used := make([]bool, len(r.Sources))
	for _, claim := range claims {
		if claim.RepositoryURL == "" {
			continue
		}
		found := -1
		for i, s := range r.Sources {
			if !used[i] && s.RepositoryURL == claim.RepositoryURL && strings.EqualFold(s.Commit, claim.Commit) {
				found = i
				break
			}
		}
		if found < 0 {
			return false, true
		}
		used[found] = true
	}
	for _, claim := range claims {
		if claim.RepositoryURL != "" {
			continue
		}
		found := -1
		for i, s := range r.Sources {
			if !used[i] && strings.EqualFold(s.Commit, claim.Commit) {
				if found >= 0 {
					return false, false
				}
				found = i
			}
		}
		if found < 0 {
			return false, true
		}
		used[found] = true
	}
	return true, false
}

// Correlate uses only already scoped immutable catalog records. Exact artifact
// and source matches outrank artifact-only candidates. Partial artifact sets
// are evidence of possible correlation, never a linked release.
func Correlate(ref domain.ObservedRelease, candidates []domain.Release) (domain.ObservationCorrelation, error) {
	result := domain.ObservationCorrelation{ReleaseMatch: domain.ObservationUnmatched, ArtifactIDs: []domain.ReleaseArtifactID{}}
	type match struct {
		r                             domain.Release
		exact, source, sourceMismatch bool
	}
	matches := []match{}
	partial := false
	keys := artifactKeys(ref.Artifacts)
	for _, r := range candidates {
		if ref.ID != "" && r.ID != ref.ID {
			continue
		}
		actual := registeredKeys(r.Artifacts)
		exact := len(keys) > 0 && reflect.DeepEqual(keys, actual)
		source, sourceMismatch := sourceMatch(ref.Sources, r)
		if ref.ID != "" {
			if (len(keys) > 0 && !exact) || sourceMismatch {
				return result, domain.ErrObservationReleaseMismatch
			}
			matches = append(matches, match{r, true, source, sourceMismatch})
			continue
		}
		if exact {
			matches = append(matches, match{r, true, source, sourceMismatch})
		} else if len(keys) > 0 && len(actual) > 0 && (subset(keys, actual) || subset(actual, keys)) {
			partial = true
		}
	}
	if len(matches) == 0 {
		if partial {
			result.ReleaseMatch = domain.ObservationArtifactsOnly
		}
		return result, nil
	}
	selected := matches
	full := []match{}
	for _, m := range matches {
		if m.source {
			full = append(full, m)
		}
	}
	if len(full) > 0 {
		selected = full
	}
	if len(selected) != 1 {
		result.ReleaseMatch = domain.ObservationAmbiguous
		return result, nil
	}
	m := selected[0]
	id := m.r.ID
	result.ReleaseID = &id
	result.SourceMismatch = m.sourceMismatch
	result.ReleaseMatch = domain.ObservationArtifactsOnly
	if len(keys) == 0 {
		result.ReleaseMatch = domain.ObservationReferenceOnly
	}
	if m.source && len(keys) > 0 {
		result.ReleaseMatch = domain.ObservationMatched
	}
	// A naked explicit ID is a reference, not an independently matched digest.
	if len(keys) > 0 {
		for _, a := range m.r.Artifacts {
			result.ArtifactIDs = append(result.ArtifactIDs, a.ID)
		}
		sort.Slice(result.ArtifactIDs, func(i, j int) bool { return result.ArtifactIDs[i] < result.ArtifactIDs[j] })
	}
	return result, nil
}
