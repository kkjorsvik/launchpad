package observations

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func event(id string, seq int32, kind domain.ObservationEventKind, at time.Time, data domain.ObservationEventData) domain.ObservationEvent {
	return domain.ObservationEvent{ObservationEventInput: domain.ObservationEventInput{EventID: id, Sequence: seq, Kind: kind, OccurredAt: at, Data: data}, ReceivedAt: at.Add(time.Minute)}
}
func hasFlag(p domain.ObservationProjection, flag string) bool {
	for _, f := range p.Flags {
		if f == flag {
			return true
		}
	}
	return false
}

func TestProjectionPermutationAndDispute(t *testing.T) {
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	events := []domain.ObservationEvent{
		event("start", 1, domain.ObservationStarted, at, domain.ObservationEventData{}),
		event("progress", 2, domain.ObservationProgress, at.Add(time.Minute), domain.ObservationEventData{Stage: "rollout"}),
		event("failed", 4, domain.ObservationFinished, at.Add(2*time.Minute), domain.ObservationEventData{Result: domain.ObservationFailed, Effect: domain.EffectUnknown, FailureCode: "health", Rollback: &domain.ObservationRollbackClaim{Attempted: true}}),
		event("success", 3, domain.ObservationFinished, at.Add(3*time.Minute), domain.ObservationEventData{Result: domain.ObservationSucceeded, Effect: domain.EffectChanged}),
	}
	h := domain.ObservationHeader{}
	c := domain.ObservationCorrelation{}
	expected := Project(h, c, events, at, at.Add(time.Hour), 0)
	if expected.State != domain.ObservationDisputed || expected.Terminal.EventID != "success" || !hasFlag(expected, "rollback_failed") || !hasFlag(expected, "terminal_detail_differs") {
		t.Fatalf("projection=%+v", expected)
	}
	var permute func(int)
	permute = func(i int) {
		if i == len(events) {
			got := Project(h, c, events, at, at.Add(time.Hour), 0)
			if !reflect.DeepEqual(got, expected) {
				t.Fatal("arrival order changed projection")
			}
			return
		}
		for j := i; j < len(events); j++ {
			events[i], events[j] = events[j], events[i]
			permute(i + 1)
			events[i], events[j] = events[j], events[i]
		}
	}
	permute(0)
}

func TestDelayedEventsAndStale(t *testing.T) {
	at := time.Now().UTC()
	h := domain.ObservationHeader{}
	c := domain.ObservationCorrelation{}
	progress := event("progress", 2, domain.ObservationProgress, at, domain.ObservationEventData{Stage: "rollout"})
	p := Project(h, c, []domain.ObservationEvent{progress}, at, at.Add(24*time.Hour), 0)
	if p.State != domain.ObservationInProgress || !p.Stale || !hasFlag(p, "sequence_gap") || !hasFlag(p, "missing_start") {
		t.Fatalf("incomplete=%+v", p)
	}
	if Project(h, c, []domain.ObservationEvent{progress}, at, at.Add(time.Hour), 2*time.Hour).Stale {
		t.Fatal("custom stale threshold ignored")
	}
	terminal := event("finished", 3, domain.ObservationFinished, at.Add(time.Hour), domain.ObservationEventData{Result: domain.ObservationRolledBack, Effect: domain.EffectRestored, FailureCode: "health", Rollback: &domain.ObservationRollbackClaim{Attempted: true, Verified: true}})
	p = Project(h, c, []domain.ObservationEvent{terminal, progress}, at, at.Add(30*time.Hour), 0)
	if p.State != domain.ObservationRolledBack || p.Stale || !hasFlag(p, "missing_start") {
		t.Fatalf("terminal=%+v", p)
	}
	start := event("start", 1, domain.ObservationStarted, at.Add(-time.Hour), domain.ObservationEventData{})
	start.ReceivedAt = at.Add(30 * time.Hour)
	p = Project(h, c, []domain.ObservationEvent{terminal, progress, start}, at, at.Add(30*time.Hour), 0)
	if p.State != domain.ObservationRolledBack || hasFlag(p, "missing_start") || hasFlag(p, "sequence_gap") || !hasFlag(p, "late_report") {
		t.Fatalf("late start=%+v", p)
	}
	duplicate := terminal
	duplicate.EventID = "duplicate"
	duplicate.Sequence = 4
	p = Project(h, c, []domain.ObservationEvent{terminal, progress, start, duplicate}, at, at.Add(30*time.Hour), 0)
	if p.State != domain.ObservationRolledBack || !hasFlag(p, "duplicate_terminal") {
		t.Fatal("duplicate terminal changed state")
	}
}

func TestEventValidationAndCanonicalHash(t *testing.T) {
	at := time.Now().UTC()
	valid := domain.ObservationEventInput{EventID: "done", Sequence: 1, Kind: domain.ObservationFinished, OccurredAt: at, Data: domain.ObservationEventData{Result: domain.ObservationRolledBack, Effect: domain.EffectRestored, FailureCode: "health", Rollback: &domain.ObservationRollbackClaim{Attempted: true, Verified: true}}}
	canonical, err := CanonicalEvent(valid)
	if err != nil {
		t.Fatal(err)
	}
	copy := valid
	copy.OccurredAt = at.In(time.FixedZone("offset", 3600))
	normalized, err := CanonicalEvent(copy)
	if err != nil {
		t.Fatal(err)
	}
	one, _ := Hash(canonical)
	two, _ := Hash(normalized)
	if one != two {
		t.Fatal("equivalent timestamps hashed differently")
	}
	for _, mutate := range []func(*domain.ObservationEventInput){
		func(e *domain.ObservationEventInput) { e.Sequence = 0 }, func(e *domain.ObservationEventInput) { e.Data.Rollback = nil }, func(e *domain.ObservationEventInput) { e.Data.FailureCode = "" }, func(e *domain.ObservationEventInput) { e.Data.Effect = domain.EffectUnknown }, func(e *domain.ObservationEventInput) { e.Kind = domain.ObservationStarted }, func(e *domain.ObservationEventInput) { e.Data.FailureCode = "secret value" },
	} {
		bad := valid
		mutate(&bad)
		if _, err := CanonicalEvent(bad); err == nil {
			t.Fatal("invalid terminal accepted")
		}
	}
	if err := ValidateTime(valid, at.Add(-25*time.Hour)); err == nil {
		t.Fatal("far future timestamp accepted")
	}
}

func TestReleaseCorrelation(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	commit := strings.Repeat("b", 40)
	artifact := domain.ReleaseArtifact{ID: "artifact", ArtifactSpec: domain.ArtifactSpec{Name: "image", Type: domain.ArtifactOCIImage, Digest: digest}}
	r := domain.Release{ID: "release", SourceCommit: commit, Artifacts: []domain.ReleaseArtifact{artifact}}
	ref := domain.ObservedRelease{Sources: []domain.ObservedSource{{Commit: commit}}, Artifacts: []domain.ObservedArtifact{{Name: "different-label", Type: domain.ArtifactOCIImage, Digest: digest}}}
	c, err := Correlate(ref, []domain.Release{r})
	if err != nil || c.ReleaseMatch != domain.ObservationMatched || c.ReleaseID == nil || *c.ReleaseID != r.ID || len(c.ArtifactIDs) != 1 {
		t.Fatalf("match=%+v err=%v", c, err)
	}
	second := r
	second.ID = "other"
	second.SourceCommit = strings.Repeat("c", 40)
	c, err = Correlate(ref, []domain.Release{second, r})
	if err != nil || c.ReleaseID == nil || *c.ReleaseID != r.ID {
		t.Fatal("exact source did not disambiguate")
	}
	ref.Sources = nil
	c, err = Correlate(ref, []domain.Release{second, r})
	if err != nil || c.ReleaseMatch != domain.ObservationAmbiguous || c.ReleaseID != nil {
		t.Fatal("ambiguous match linked")
	}
	only, err := Correlate(domain.ObservedRelease{ID: r.ID}, []domain.Release{r})
	if err != nil || only.ReleaseMatch != domain.ObservationReferenceOnly || only.ReleaseID == nil || len(only.ArtifactIDs) != 0 {
		t.Fatal("bare reference overclaimed match")
	}
	ref.ID = r.ID
	ref.Artifacts[0].Digest = "sha256:" + strings.Repeat("d", 64)
	if _, err := Correlate(ref, []domain.Release{r}); err != domain.ErrObservationReleaseMismatch {
		t.Fatal("explicit mismatch accepted")
	}
	ref.ID = "unknown"
	c, err = Correlate(ref, []domain.Release{r})
	if err != nil || c.ReleaseMatch != domain.ObservationUnmatched {
		t.Fatal("unknown ID substituted")
	}
}
