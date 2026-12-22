// Package observations validates and projects external deployment evidence. It
// neither invokes deployment providers nor grants deployment authorization.
package observations

import (
	"crypto/sha256"
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kkjorsvik/launchpad/platform/destinations"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

var gitOpsSHA = regexp.MustCompile(`^[a-f0-9]{40}$`)

func ValidGitOpsCommit(s string) bool {
	return gitOpsSHA.MatchString(s) && s != strings.Repeat("0", 40)
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
var code = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)
var artifactName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func CanonicalHeader(h domain.ObservationHeader) (domain.ObservationHeader, error) {
	if h.Attempt == 0 {
		h.Attempt = 1
	}
	if h.Source.Validate() != nil || !identifier.MatchString(h.ExternalRunID) || h.Attempt < 1 || (h.Job != "" && !identifier.MatchString(h.Job)) || h.ServiceID == "" || h.EnvironmentID == "" || (h.Kind != domain.ObservationDeploy && h.Kind != domain.ObservationRollback) {
		return h, domain.ErrInvalidObservation
	}
	if h.PipelineTriggerCommit != "" && (h.Source.System != "woodpecker" || h.ExpectedGitOpsCommit == "" || !ValidGitOpsCommit(h.PipelineTriggerCommit)) {
		return h, domain.ErrInvalidObservation
	}
	if h.ExpectedGitOpsCommit != "" && !ValidGitOpsCommit(h.ExpectedGitOpsCommit) {
		return h, domain.ErrInvalidObservation
	}
	if h.Pipeline != nil && ValidatePipelineReference(h.Source, *h.Pipeline) != nil {
		return h, domain.ErrInvalidObservation
	}
	if h.Binding != nil && (!identifier.MatchString(string(h.Binding.ID)) || h.Binding.Revision < 1) {
		return h, domain.ErrInvalidObservation
	}
	if destinations.Validate(domain.DestinationBindingSettings{DestinationType: h.Destination.Type, Locator: h.Destination.Locator}) != nil {
		return h, domain.ErrInvalidObservation
	}
	var err error
	h.Release, err = canonicalRelease(h.Release)
	if err != nil {
		return h, err
	}
	if h.PreviousRelease != nil {
		previous, err := canonicalRelease(*h.PreviousRelease)
		if err != nil {
			return h, err
		}
		h.PreviousRelease = &previous
	}
	return h, nil
}

func canonicalRelease(r domain.ObservedRelease) (domain.ObservedRelease, error) {
	if (r.ID == "" && len(r.Artifacts) == 0) || (r.ID != "" && !identifier.MatchString(string(r.ID))) || len(r.Artifacts) > 100 || len(r.Sources) > 100 {
		return r, domain.ErrInvalidObservation
	}
	r.Artifacts = append([]domain.ObservedArtifact{}, r.Artifacts...)
	r.Sources = append([]domain.ObservedSource{}, r.Sources...)
	names := map[string]bool{}
	for _, a := range r.Artifacts {
		if !artifactName.MatchString(a.Name) || names[a.Name] || (a.Type != domain.ArtifactOCIImage && a.Type != domain.ArtifactStaticBundle) || domain.ValidateImageDigest(a.Digest) != nil {
			return r, domain.ErrInvalidObservation
		}
		names[a.Name] = true
	}
	for i := range r.Sources {
		s := &r.Sources[i]
		if domain.ValidateReleaseSource(s.Commit) != nil {
			return r, domain.ErrInvalidObservation
		}
		s.Commit = strings.ToLower(s.Commit)
		if s.RepositoryURL != "" {
			if ValidateSourceRepositoryURL(s.RepositoryURL) != nil {
				return r, domain.ErrInvalidObservation
			}
		}
	}
	sort.Slice(r.Artifacts, func(i, j int) bool { return r.Artifacts[i].Name < r.Artifacts[j].Name })
	sort.Slice(r.Sources, func(i, j int) bool {
		a, b := r.Sources[i], r.Sources[j]
		if a.RepositoryURL != b.RepositoryURL {
			return a.RepositoryURL < b.RepositoryURL
		}
		return a.Commit < b.Commit
	})
	return r, nil
}

func CanonicalEvent(e domain.ObservationEventInput) (domain.ObservationEventInput, error) {
	if !identifier.MatchString(e.EventID) || e.Sequence < 1 || e.OccurredAt.IsZero() {
		return e, domain.ErrInvalidObservation
	}
	e.OccurredAt = e.OccurredAt.UTC()
	if e.OccurredAt.Year() < 1 || e.OccurredAt.Year() > 9999 {
		return e, domain.ErrInvalidObservation
	}
	d := &e.Data
	if e.Kind == domain.ObservationStarted || e.Kind == domain.ObservationProgress {
		if d.Result != "" || d.Effect != "" || d.FailureCode != "" || d.ResultingRelease != nil || d.Verification != nil || d.Rollback != nil {
			return e, domain.ErrInvalidObservation
		}
		if (e.Kind == domain.ObservationStarted && d.Stage != "") || (e.Kind == domain.ObservationProgress && !code.MatchString(d.Stage)) {
			return e, domain.ErrInvalidObservation
		}
		return e, nil
	}
	if e.Kind != domain.ObservationFinished || d.Stage != "" {
		return e, domain.ErrInvalidObservation
	}
	if d.FailureCode != "" && !code.MatchString(d.FailureCode) {
		return e, domain.ErrInvalidObservation
	}
	switch d.Result {
	case domain.ObservationSucceeded:
		if d.Effect != domain.EffectChanged || d.FailureCode != "" {
			return e, domain.ErrInvalidObservation
		}
	case domain.ObservationNoChange:
		if d.Effect != domain.EffectUnchanged || d.FailureCode != "" {
			return e, domain.ErrInvalidObservation
		}
	case domain.ObservationRefused:
		if d.Effect != domain.EffectUnchanged || d.FailureCode == "" {
			return e, domain.ErrInvalidObservation
		}
	case domain.ObservationFailed, domain.ObservationCancelled:
		if d.Effect != domain.EffectUnchanged && d.Effect != domain.EffectChanged && d.Effect != domain.EffectUnknown {
			return e, domain.ErrInvalidObservation
		}
		if d.Result == domain.ObservationFailed && d.FailureCode == "" {
			return e, domain.ErrInvalidObservation
		}
	case domain.ObservationRolledBack:
		if d.Effect != domain.EffectRestored || d.FailureCode == "" || d.Rollback == nil || !d.Rollback.Attempted || !d.Rollback.Verified {
			return e, domain.ErrInvalidObservation
		}
	default:
		return e, domain.ErrInvalidObservation
	}
	if d.Rollback != nil {
		if d.Rollback.Verified && (!d.Rollback.Attempted || d.Result != domain.ObservationRolledBack) {
			return e, domain.ErrInvalidObservation
		}
		if d.Rollback.Attempted && !d.Rollback.Verified && (d.Result != domain.ObservationFailed || d.Effect != domain.EffectUnknown) {
			return e, domain.ErrInvalidObservation
		}
	}
	if d.Verification != nil {
		v := d.Verification
		if !code.MatchString(v.Method) || (v.Performed != (v.Passed != nil)) {
			return e, domain.ErrInvalidObservation
		}
	}
	if d.ResultingRelease != nil {
		r, err := canonicalRelease(*d.ResultingRelease)
		if err != nil {
			return e, err
		}
		d.ResultingRelease = &r
	}
	return e, nil
}

// Hash is over canonical typed data. No receipt or authenticated actor claims
// are included. Canonicalization must precede hashing.
func Hash(value any) ([32]byte, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return [32]byte{}, domain.ErrInvalidObservation
	}
	return sha256.Sum256(b), nil
}

func ValidateTime(e domain.ObservationEventInput, received time.Time) error {
	if e.OccurredAt.After(received.Add(24 * time.Hour)) {
		return domain.ErrInvalidObservation
	}
	return nil
}

// ValidateSourceRepositoryURL validates reported repository identity metadata.
// It never accesses the location or establishes source verification.
func ValidateSourceRepositoryURL(raw string) error {
	u, err := url.Parse(raw)
	if len(raw) > 512 || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, "?#") {
		return domain.ErrInvalidObservation
	}
	return nil
}
