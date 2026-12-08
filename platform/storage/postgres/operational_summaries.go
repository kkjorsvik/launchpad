package postgres

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// Every summary query receives authorized IDs obtained from the existing
// evaluator within the same repeatable-read transaction. No caller-supplied
// service filter is ever used as an authorization decision.
func summarySnapshot(ctx context.Context, tx pgx.Tx, actor domain.UserID, org domain.OrganizationID, r domain.SummaryRange) (domain.AuthorizationContext, []string, domain.SummaryWindow, error) {
	s, err := catalogSnapshot(ctx, tx, actor, org)
	if errors.Is(err, domain.ErrNotFound) {
		err = domain.ErrAccessDenied
	}
	if err != nil {
		return s, nil, domain.SummaryWindow{}, err
	}
	ids := make([]string, 0, len(s.Services))
	for _, svc := range s.Services {
		if domain.Authorize(s, domain.AuthorizationRequest{Capability: domain.CapabilityViewService, ServiceID: svc.ID}) == nil {
			ids = append(ids, string(svc.ID))
		}
	}
	var now time.Time
	if err = tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return s, nil, domain.SummaryWindow{}, err
	}
	w, err := domain.NewSummaryWindow(r, now)
	return s, ids, w, err
}

// This terminal-set rule is the same as observation_reads.go and
// observations.Project: no finished result is in progress, one distinct
// result is that outcome, conflicting terminal results are disputed.
const summaryStateJoin = ` CROSS JOIN LATERAL (
 SELECT CASE count(DISTINCT payload->'Data'->>'Result') FILTER (WHERE kind='finished')
 WHEN 0 THEN 'in_progress' WHEN 1 THEN min(payload->'Data'->>'Result') FILTER (WHERE kind='finished') ELSE 'disputed' END AS run_state,
 greatest(o.first_received_at,max(received_at)) AS last_received_at
 FROM deployment_observation_events e WHERE e.organization_id=o.organization_id AND e.run_id=o.id
 ) p `
const summaryColumns = `o.id,o.service_id,o.environment_id,o.first_received_at,p.last_received_at,p.run_state,
 (p.run_state='in_progress' AND o.first_received_at<=$3::timestamptz),o.source_system,o.reported_header->'Destination'->>'Type',
 o.release_id,o.release_match,o.binding_id,o.binding_revision,o.binding_match`

func scanSummaryObservation(row pgx.Row) (domain.SummaryObservation, error) {
	var o domain.SummaryObservation
	err := row.Scan(&o.ID, &o.ServiceID, &o.EnvironmentID, &o.FirstReceivedAt, &o.LastReceivedAt, &o.State, &o.Stale, &o.SourceSystem, &o.DestinationType, &o.ReleaseID, &o.ReleaseMatch, &o.BindingID, &o.BindingRevision, &o.BindingMatch)
	return o, err
}
func summaryArgs(org domain.OrganizationID, ids []string, w domain.SummaryWindow) []any {
	return []any{org, ids, w.Since, w.AsOf, w.AsOf.Add(-domain.DefaultObservationStaleAfter)}
}

const summaryWindowCTE = `WITH projected AS MATERIALIZED (
 SELECT o.service_id,o.first_received_at,o.source_system,o.reported_header->'Destination'->>'Type' AS destination_type,
 o.release_match,p.run_state,(p.run_state='in_progress' AND o.first_received_at<=$5::timestamptz) AS stale
 FROM deployment_observations o` + summaryStateJoin + `
 WHERE o.organization_id=$1 AND o.service_id=ANY($2::text[]) AND o.first_received_at >= $3 AND o.first_received_at < $4
 ) `

func (store *Store) DashboardSummary(ctx context.Context, actor domain.UserID, org domain.OrganizationID, r domain.SummaryRange) (domain.DashboardSummary, error) {
	var out domain.DashboardSummary
	if _, err := r.Duration(); err != nil {
		return out, err
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, ids, w, err := summarySnapshot(ctx, tx, actor, org, r)
	if err != nil {
		return out, err
	}
	out = domain.DashboardSummary{Window: w, VisibleServices: int64(len(ids)), RecentActivity: []domain.SummaryObservation{}, ByDay: []domain.SummaryDay{}, BySourceSystem: []domain.SummaryBucket{}, ByDestinationType: []domain.SummaryBucket{}}
	err = tx.QueryRow(ctx, `SELECT
 (SELECT count(DISTINCT environment_id) FROM service_environments WHERE organization_id=$1 AND service_id=ANY($2::text[])),
 (SELECT count(*) FROM destination_bindings WHERE organization_id=$1 AND service_id=ANY($2::text[])),
 (SELECT count(*) FROM services s WHERE organization_id=$1 AND id=ANY($2::text[]) AND NOT EXISTS
 (SELECT 1 FROM deployment_observations o WHERE o.organization_id=s.organization_id AND o.service_id=s.id AND o.first_received_at<$3))`, org, ids, w.AsOf).Scan(&out.AssociatedEnvironments, &out.RegisteredDestinations, &out.NeverReportedServices)
	if err != nil {
		return out, err
	}
	// One bounded aggregate result set: finite states/matches/types/days plus
	// top 20 reporting systems. The other bucket is calculated from the total.
	rows, err := tx.Query(ctx, summaryWindowCTE+`
 SELECT 'state',run_state,stale,count(*) FROM projected GROUP BY run_state,stale
 UNION ALL SELECT 'match',release_match,false,count(*) FROM projected GROUP BY release_match
 UNION ALL SELECT 'day',to_char(first_received_at AT TIME ZONE 'UTC','YYYY-MM-DD'),false,count(*) FROM projected GROUP BY 2
 UNION ALL SELECT 'destination',destination_type,false,count(*) FROM projected GROUP BY destination_type
 UNION ALL SELECT 'source',source_system,false,n FROM
 (SELECT source_system,count(*) AS n FROM projected GROUP BY source_system ORDER BY n DESC,source_system COLLATE "C" LIMIT $6) top_sources`, append(summaryArgs(org, ids, w), domain.SummarySourceLimit)...)
	if err != nil {
		return out, err
	}
	days := map[string]int64{}
	var sourceCount int64
	for rows.Next() {
		var kind, key string
		var stale bool
		var n int64
		if err = rows.Scan(&kind, &key, &stale, &n); err != nil {
			rows.Close()
			return out, err
		}
		switch kind {
		case "state":
			err = out.Observations.Add(domain.ObservationResult(key), stale, n)
		case "match":
			err = out.ReleaseCorrelation.Add(domain.ObservationMatch(key), n)
		case "day":
			days[key] = n
		case "source":
			out.BySourceSystem = append(out.BySourceSystem, domain.SummaryBucket{Key: key, Count: n})
			sourceCount += n
		case "destination":
			out.ByDestinationType = append(out.ByDestinationType, domain.SummaryBucket{Key: key, Count: n})
		}
		if err != nil {
			rows.Close()
			return out, err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	out.OtherSourceSystemCount = out.Observations.Total - sourceCount
	for day := w.Since.Truncate(24 * time.Hour); day.Before(w.AsOf); day = day.Add(24 * time.Hour) {
		key := day.Format("2006-01-02")
		out.ByDay = append(out.ByDay, domain.SummaryDay{Day: key, Count: days[key]})
	}
	sort.Slice(out.BySourceSystem, func(i, j int) bool {
		a, b := out.BySourceSystem[i], out.BySourceSystem[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Key < b.Key
	})
	sort.Slice(out.ByDestinationType, func(i, j int) bool { return out.ByDestinationType[i].Key < out.ByDestinationType[j].Key })
	rows, err = tx.Query(ctx, `SELECT `+summaryColumns+` FROM (
 SELECT * FROM deployment_observations WHERE organization_id=$1 AND service_id=ANY($2::text[])
 AND first_received_at >= $4 AND first_received_at < $5 ORDER BY first_received_at DESC,id DESC LIMIT $6
 ) o`+summaryStateJoin+` ORDER BY o.first_received_at DESC,o.id DESC`, org, ids, w.AsOf.Add(-domain.DefaultObservationStaleAfter), w.Since, w.AsOf, domain.SummaryRecentLimit)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		o, e := scanSummaryObservation(rows)
		if e != nil {
			rows.Close()
			return out, e
		}
		out.RecentActivity = append(out.RecentActivity, o)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}

func (store *Store) ServiceOperationalSummaries(ctx context.Context, actor domain.UserID, org domain.OrganizationID, q domain.ServiceSummaryQuery) (domain.ServiceSummaryPage, error) {
	var out domain.ServiceSummaryPage
	if err := q.Validate(); err != nil {
		return out, err
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	s, visible, w, err := summarySnapshot(ctx, tx, actor, org, q.Range)
	if err != nil {
		return out, err
	}
	out = domain.ServiceSummaryPage{Window: w, Items: []domain.ServiceOperationalSummary{}}
	sort.Strings(visible)
	allowed := map[string]bool{}
	for _, id := range visible {
		allowed[id] = true
	}
	if q.After != "" && !allowed[string(q.After)] {
		return out, domain.ErrInvalidOperationalSummary
	}
	if q.ServiceID != "" && !allowed[string(q.ServiceID)] {
		return out, domain.ErrNotFound
	}
	ids := make([]string, 0, q.Limit+1)
	for _, id := range visible {
		if id > string(q.After) && (q.ServiceID == "" || id == string(q.ServiceID)) {
			ids = append(ids, id)
			if len(ids) > q.Limit {
				break
			}
		}
	}
	if len(ids) > q.Limit {
		ids = ids[:q.Limit]
		next := domain.ServiceID(ids[len(ids)-1])
		out.NextAfter = &next
	}
	svcByID := map[domain.ServiceID]domain.Service{}
	for _, svc := range s.Services {
		svcByID[svc.ID] = svc
	}
	index := map[domain.ServiceID]int{}
	for _, id := range ids {
		svc := svcByID[domain.ServiceID(id)]
		index[svc.ID] = len(out.Items)
		out.Items = append(out.Items, domain.ServiceOperationalSummary{
			Service:      domain.SummaryService{ID: svc.ID, Name: svc.Name, Slug: svc.Slug, OwningTeamID: svc.OwningTeamID, ProjectID: svc.ProjectID, Revision: svc.Revision},
			Environments: []domain.SummaryEnvironment{}, NeverReported: true})
	}
	if len(ids) == 0 {
		return out, tx.Commit(ctx)
	}
	// Environments and current bindings in one query. No locator/provider/auth
	// details are selected; historical observations carry their original reference.
	rows, err := tx.Query(ctx, `SELECT se.service_id,e.id,e.name,e.slug,b.id,r.revision,r.destination_type,r.enabled
 FROM service_environments se JOIN environments e ON e.organization_id=se.organization_id AND e.id=se.environment_id
 LEFT JOIN destination_bindings b ON b.organization_id=se.organization_id AND b.service_id=se.service_id AND b.environment_id=se.environment_id
 LEFT JOIN destination_binding_revisions r ON r.organization_id=b.organization_id AND r.binding_id=b.id AND r.revision=b.current_revision
 WHERE se.organization_id=$1 AND se.service_id=ANY($2::text[]) ORDER BY se.service_id,e.id`, org, ids)
	if err != nil {
		return out, err
	}
	type pair struct {
		svc domain.ServiceID
		env domain.EnvironmentID
	}
	envIndex := map[pair]int{}
	for rows.Next() {
		var svc domain.ServiceID
		var e domain.SummaryEnvironment
		var bid *domain.DestinationBindingID
		var rev *int64
		var typ *domain.DestinationType
		var enabled *bool
		if err = rows.Scan(&svc, &e.ID, &e.Name, &e.Slug, &bid, &rev, &typ, &enabled); err != nil {
			rows.Close()
			return out, err
		}
		if bid != nil && rev != nil && typ != nil && enabled != nil {
			e.Destination = &domain.SummaryDestination{ID: *bid, Revision: *rev, Type: *typ, Enabled: *enabled}
		}
		item := &out.Items[index[svc]]
		envIndex[pair{svc, e.ID}] = len(item.Environments)
		item.Environments = append(item.Environments, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	// Query only one newest immutable release per selected service.
	rows, err = tx.Query(ctx, `SELECT DISTINCT ON(service_id) service_id,id,created_at,source_commit FROM releases
 WHERE organization_id=$1 AND service_id=ANY($2::text[]) AND created_at<$3 ORDER BY service_id,created_at DESC,id ASC`, org, ids, w.AsOf)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var svc domain.ServiceID
		var rel domain.SummaryRelease
		if err = rows.Scan(&svc, &rel.ID, &rel.CreatedAt, &rel.SourceCommit); err != nil {
			rows.Close()
			return out, err
		}
		out.Items[index[svc]].LatestRegisteredRelease = &rel
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	// Latest per environment is independent of the selected range, ordered by
	// first receipt (not caller clock or last activity of an older run).
	rows, err = tx.Query(ctx, `SELECT `+summaryColumns+` FROM (
 SELECT DISTINCT ON(service_id,environment_id) * FROM deployment_observations
 WHERE organization_id=$1 AND service_id=ANY($2::text[]) AND first_received_at<$4
 ORDER BY service_id,environment_id,first_received_at DESC,id DESC
 ) o`+summaryStateJoin+` ORDER BY o.service_id,o.environment_id`, org, ids, w.AsOf.Add(-domain.DefaultObservationStaleAfter), w.AsOf)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		o, e := scanSummaryObservation(rows)
		if e != nil {
			rows.Close()
			return out, e
		}
		k := pair{o.ServiceID, o.EnvironmentID}
		i, ok := envIndex[k]
		if !ok {
			rows.Close()
			return out, domain.ErrInvalidObservation
		}
		out.Items[index[o.ServiceID]].Environments[i].LatestReportedDeployment = &o
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.Query(ctx, `SELECT o.service_id,max(greatest(o.first_received_at,e.received_at)) FROM deployment_observations o
 LEFT JOIN deployment_observation_events e ON e.organization_id=o.organization_id AND e.run_id=o.id
 WHERE o.organization_id=$1 AND o.service_id=ANY($2::text[]) AND o.first_received_at<$3 GROUP BY o.service_id`, org, ids, w.AsOf)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var svc domain.ServiceID
		var at time.Time
		if err = rows.Scan(&svc, &at); err != nil {
			rows.Close()
			return out, err
		}
		item := &out.Items[index[svc]]
		item.LastReceivedAt = &at
		item.NeverReported = false
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.Query(ctx, summaryWindowCTE+`SELECT service_id,run_state,stale,release_match,count(*) FROM projected GROUP BY service_id,run_state,stale,release_match`, summaryArgs(org, ids, w)...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var svc domain.ServiceID
		var state domain.ObservationResult
		var stale bool
		var match domain.ObservationMatch
		var n int64
		if err = rows.Scan(&svc, &state, &stale, &match, &n); err != nil {
			rows.Close()
			return out, err
		}
		item := &out.Items[index[svc]]
		if err = item.Observations.Add(state, stale, n); err == nil {
			err = item.ReleaseCorrelation.Add(match, n)
		}
		if err != nil {
			rows.Close()
			return out, err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}
