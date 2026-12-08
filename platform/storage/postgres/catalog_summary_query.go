package postgres

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

type catalogSummaryCandidate struct {
	service domain.Service
	owner   string
	last    *time.Time
	failed  int64
}

func loadSummaryLastReceipts(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, ids []string, asOf time.Time) (map[domain.ServiceID]*time.Time, error) {
	out := make(map[domain.ServiceID]*time.Time)
	rows, err := tx.Query(ctx, `SELECT o.service_id,max(greatest(o.first_received_at,e.received_at)) FROM deployment_observations o
 LEFT JOIN deployment_observation_events e ON e.organization_id=o.organization_id AND e.run_id=o.id
 WHERE o.organization_id=$1 AND o.service_id=ANY($2::text[]) AND o.first_received_at<$3 GROUP BY o.service_id`, org, ids, asOf)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id domain.ServiceID
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = &at
	}
	return out, rows.Err()
}

func compareCatalogSummary(a, b catalogSummaryCandidate, order domain.ServiceSummarySort) int {
	cmp := 0
	switch order {
	case domain.SummarySortNameAsc, domain.SummarySortNameDesc:
		cmp = strings.Compare(strings.ToLower(a.service.Name), strings.ToLower(b.service.Name))
		if order == domain.SummarySortNameDesc {
			cmp = -cmp
		}
	case domain.SummarySortOwnerAsc, domain.SummarySortOwnerDesc:
		cmp = strings.Compare(a.owner, b.owner)
		if order == domain.SummarySortOwnerDesc {
			cmp = -cmp
		}
	case domain.SummarySortLastReceivedAsc, domain.SummarySortLastReceivedDesc:
		switch {
		case a.last == nil && b.last != nil:
			return 1
		case a.last != nil && b.last == nil:
			return -1
		case a.last != nil && b.last != nil:
			cmp = a.last.Compare(*b.last)
			if order == domain.SummarySortLastReceivedDesc {
				cmp = -cmp
			}
		}
	case domain.SummarySortFailedAsc, domain.SummarySortFailedDesc:
		if a.failed < b.failed {
			cmp = -1
		} else if a.failed > b.failed {
			cmp = 1
		}
		if order == domain.SummarySortFailedDesc {
			cmp = -cmp
		}
	}
	if cmp != 0 {
		return cmp
	}
	return strings.Compare(string(a.service.ID), string(b.service.ID))
}

// Filter only the authorized catalog snapshot. Query the minimal aggregate
// keys for candidates when the requested sort/filter requires them, then
// hydrate full summary records only for the selected page.
func selectCatalogSummaryPage(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, s domain.AuthorizationContext, visible []string, w domain.SummaryWindow, q domain.ServiceSummaryQuery) ([]catalogSummaryCandidate, int64, *domain.ServiceID, map[domain.ServiceID]*time.Time, error) {
	allowed := make(map[domain.ServiceID]bool, len(visible))
	for _, id := range visible {
		allowed[domain.ServiceID(id)] = true
	}
	if q.ServiceID != "" && !allowed[q.ServiceID] {
		return nil, 0, nil, nil, domain.ErrNotFound
	}
	envServices := map[domain.ServiceID]bool{}
	if q.EnvironmentID != "" {
		for _, a := range s.ServiceEnvironments {
			if a.EnvironmentID == q.EnvironmentID {
				envServices[a.ServiceID] = true
			}
		}
	}
	owners := map[domain.TeamID]string{}
	for _, t := range s.Teams {
		owners[t.ID] = strings.ToLower(t.Name)
	}
	search := strings.ToLower(q.Search)
	candidates := make([]catalogSummaryCandidate, 0, len(visible))
	ids := make([]string, 0, len(visible))
	for _, svc := range s.Services {
		if !allowed[svc.ID] || (q.ServiceID != "" && svc.ID != q.ServiceID) || (q.TeamID != "" && svc.OwningTeamID != q.TeamID) || (q.EnvironmentID != "" && !envServices[svc.ID]) {
			continue
		}
		if q.ProjectID == domain.SummaryProjectNone && svc.ProjectID != nil {
			continue
		}
		if q.ProjectID != "" && q.ProjectID != domain.SummaryProjectNone && (svc.ProjectID == nil || *svc.ProjectID != q.ProjectID) {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(svc.Name), search) && !strings.Contains(strings.ToLower(svc.Slug), search) {
			continue
		}
		candidates = append(candidates, catalogSummaryCandidate{service: svc, owner: owners[svc.OwningTeamID]})
		ids = append(ids, string(svc.ID))
	}
	var receipts map[domain.ServiceID]*time.Time
	if q.NeedsReceipts() {
		var err error
		receipts, err = loadSummaryLastReceipts(ctx, tx, org, ids, w.AsOf)
		if err != nil {
			return nil, 0, nil, nil, err
		}
		filtered := candidates[:0]
		ids = ids[:0]
		for _, c := range candidates {
			c.last = receipts[c.service.ID]
			if (q.Reporting == "ever" && c.last == nil) || (q.Reporting == "never" && c.last != nil) {
				continue
			}
			filtered = append(filtered, c)
			ids = append(ids, string(c.service.ID))
		}
		candidates = filtered
	}
	if q.NeedsFailedCounts() && len(ids) > 0 {
		rows, err := tx.Query(ctx, summaryWindowCTE+`SELECT service_id,count(*) FILTER (WHERE run_state='failed') FROM projected GROUP BY service_id`, summaryArgs(org, ids, w)...)
		if err != nil {
			return nil, 0, nil, nil, err
		}
		counts := map[domain.ServiceID]int64{}
		for rows.Next() {
			var id domain.ServiceID
			var n int64
			if err := rows.Scan(&id, &n); err != nil {
				rows.Close()
				return nil, 0, nil, nil, err
			}
			counts[id] = n
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, 0, nil, nil, err
		}
		for i := range candidates {
			candidates[i].failed = counts[candidates[i].service.ID]
		}
	}
	total := int64(len(candidates))
	order := q.EffectiveSort()
	sort.Slice(candidates, func(i, j int) bool { return compareCatalogSummary(candidates[i], candidates[j], order) < 0 })
	anchorID, err := q.CursorAnchor()
	if err != nil {
		return nil, 0, nil, nil, err
	}
	if anchorID != "" {
		var anchor *catalogSummaryCandidate
		for i := range candidates {
			if candidates[i].service.ID == anchorID {
				anchor = &candidates[i]
				break
			}
		}
		if anchor == nil {
			return nil, 0, nil, nil, domain.ErrInvalidOperationalSummary
		}
		// Keyset comparison by the exact same order (including null placement and
		// ID tie-break) at this snapshot. No numeric offset or hidden anchor.
		from := sort.Search(len(candidates), func(i int) bool { return compareCatalogSummary(candidates[i], *anchor, order) > 0 })
		candidates = candidates[from:]
	}
	var next *domain.ServiceID
	if len(candidates) > q.Limit {
		candidates = candidates[:q.Limit]
		cursor := q.EncodeCursor(candidates[len(candidates)-1].service.ID)
		next = &cursor
	}
	return candidates, total, next, receipts, nil
}
