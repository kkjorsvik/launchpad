package observations

import (
	"reflect"
	"sort"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

// Project is a pure function of the persisted event set and explicit clock.
// Receipt metadata affects advisory flags only, never terminal state.
func Project(h domain.ObservationHeader, c domain.ObservationCorrelation, events []domain.ObservationEvent, first, now time.Time, staleAfter time.Duration) domain.ObservationProjection {
	if staleAfter <= 0 {
		staleAfter = domain.DefaultObservationStaleAfter
	}
	p := domain.ObservationProjection{State: domain.ObservationInProgress, EventCount: len(events), LastReceivedAt: first, Flags: []string{}}
	flags := map[string]bool{}
	terminals := make([]domain.ObservationEvent, 0)
	maxSequence := int32(0)
	for _, e := range events {
		if e.Sequence > maxSequence {
			maxSequence = e.Sequence
		}
		if e.ReceivedAt.After(p.LastReceivedAt) {
			p.LastReceivedAt = e.ReceivedAt
		}
		if e.OccurredAt.After(e.ReceivedAt.Add(5 * time.Minute)) {
			flags["source_time_in_future"] = true
		}
		if e.ReceivedAt.Sub(e.OccurredAt) > 15*time.Minute {
			flags["late_report"] = true
		}
		if e.BindingChanged {
			flags["binding_changed_during_run"] = true
		}
		if e.Kind == domain.ObservationStarted && (p.StartedAt == nil || e.OccurredAt.Before(*p.StartedAt)) {
			t := e.OccurredAt
			p.StartedAt = &t
		}
		if e.Kind == domain.ObservationFinished {
			terminals = append(terminals, e)
			if e.Data.Rollback != nil && e.Data.Rollback.Attempted && !e.Data.Rollback.Verified {
				flags["rollback_failed"] = true
			}
			if resultMismatch(e.Data, h.Release) {
				flags["result_release_mismatch"] = true
			}
		}
	}
	if p.StartedAt == nil && len(events) > 0 {
		flags["missing_start"] = true
	}
	if int64(maxSequence) != int64(len(events)) {
		flags["sequence_gap"] = true
	}
	if len(terminals) == 0 {
		p.Stale = !first.IsZero() && !now.Before(first.Add(staleAfter))
	} else {
		sort.Slice(terminals, func(i, j int) bool {
			if terminals[i].Sequence != terminals[j].Sequence {
				return terminals[i].Sequence < terminals[j].Sequence
			}
			return terminals[i].EventID < terminals[j].EventID
		})
		selected := terminals[0]
		p.Terminal = &selected
		p.State = selected.Data.Result
		t := selected.OccurredAt
		p.FinishedAt = &t
		for _, e := range terminals[1:] {
			if e.Data.Result != selected.Data.Result {
				p.State = domain.ObservationDisputed
			}
			if !reflect.DeepEqual(e.Data, selected.Data) {
				flags["terminal_detail_differs"] = true
			}
		}
		if len(terminals) > 1 && p.State != domain.ObservationDisputed {
			flags["duplicate_terminal"] = true
		}
	}
	if c.ReleaseMatch == domain.ObservationUnmatched {
		flags["release_unmatched"] = true
	}
	if c.ReleaseMatch == domain.ObservationAmbiguous {
		flags["release_ambiguous"] = true
	}
	if c.SourceMismatch {
		flags["release_source_mismatch"] = true
	}
	if c.BindingMatch == domain.ObservationMismatch {
		flags["destination_mismatch"] = true
	}
	if c.BindingMatch == domain.ObservationNoBinding {
		flags["binding_missing"] = true
	}
	if c.BindingDisabled {
		flags["binding_disabled"] = true
	}
	for flag := range flags {
		p.Flags = append(p.Flags, flag)
	}
	sort.Strings(p.Flags)
	return p
}

func resultMismatch(d domain.ObservationEventData, target domain.ObservedRelease) bool {
	if d.Result != domain.ObservationSucceeded && d.Result != domain.ObservationNoChange {
		return false
	}
	if d.ResultingRelease == nil {
		return false
	}
	result := *d.ResultingRelease
	if target.ID != "" && result.ID != "" && target.ID != result.ID {
		return true
	}
	if len(target.Artifacts) > 0 && len(result.Artifacts) > 0 && !reflect.DeepEqual(artifactKeys(target.Artifacts), artifactKeys(result.Artifacts)) {
		return true
	}
	if len(target.Sources) > 0 && len(result.Sources) > 0 {
		commits := func(ref domain.ObservedRelease) []string {
			keys := make([]string, 0, len(ref.Sources))
			for _, s := range ref.Sources {
				keys = append(keys, s.Commit)
			}
			sort.Strings(keys)
			return keys
		}
		return !reflect.DeepEqual(commits(target), commits(result))
	}
	return false
}
