package postgres

import (
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func TestCatalogSummaryOrder(t *testing.T) {
	t1 := time.Unix(1, 0)
	t2 := time.Unix(2, 0)
	fixture := []catalogSummaryCandidate{
		{service: domain.Service{ID: "b", Name: "Same"}, owner: "alpha", last: &t1, failed: 2},
		{service: domain.Service{ID: "a", Name: "SAME"}, owner: "beta", last: &t1, failed: 2},
		{service: domain.Service{ID: "c", Name: "Z"}, owner: "alpha", last: &t2, failed: 1},
		{service: domain.Service{ID: "d", Name: "A"}, owner: "beta", failed: 0},
	}
	tests := map[domain.ServiceSummarySort][]domain.ServiceID{
		domain.SummarySortID:      {"a", "b", "c", "d"},
		domain.SummarySortNameAsc: {"d", "a", "b", "c"}, domain.SummarySortNameDesc: {"c", "a", "b", "d"},
		domain.SummarySortOwnerAsc: {"b", "c", "a", "d"}, domain.SummarySortOwnerDesc: {"a", "d", "b", "c"},
		domain.SummarySortLastReceivedAsc: {"a", "b", "c", "d"}, domain.SummarySortLastReceivedDesc: {"c", "a", "b", "d"},
		domain.SummarySortFailedAsc: {"d", "c", "a", "b"}, domain.SummarySortFailedDesc: {"a", "b", "c", "d"},
	}
	for order, want := range tests {
		items := slices.Clone(fixture)
		sort.Slice(items, func(i, j int) bool { return compareCatalogSummary(items[i], items[j], order) < 0 })
		got := []domain.ServiceID{}
		for _, v := range items {
			got = append(got, v.service.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v != %v", order, got, want)
		}
	}
}
