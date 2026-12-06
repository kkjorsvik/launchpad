package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// The new catalog reads re-evaluate visibility and fetch the returned records
// within one repeatable-read transaction, not from an earlier HTTP check.
func catalogSnapshot(ctx context.Context, tx pgx.Tx, actor domain.UserID, org domain.OrganizationID) (domain.AuthorizationContext, error) {
	s, err := loadAuthorizationContextInTx(ctx, tx, actor, org)
	if err != nil {
		return domain.AuthorizationContext{}, err
	}
	if actor == "" || org == "" || s.User.ID != actor || s.Organization.ID != org ||
		s.User.Status != domain.UserActive || s.Organization.Status != domain.OrganizationActive ||
		len(s.OrganizationMemberships) != 1 {
		return domain.AuthorizationContext{}, domain.ErrAccessDenied
	}
	m := s.OrganizationMemberships[0]
	if m.UserID != actor || m.OrganizationID != org || m.Status != domain.MembershipActive ||
		(m.Role != domain.OrganizationAdmin && m.Role != domain.OrganizationMember) {
		return domain.AuthorizationContext{}, domain.ErrAccessDenied
	}
	return s, nil
}

const catalogReleaseColumns = `id,service_id,source_commit,image_digest,COALESCE(created_by,''),created_at,created_by_machine_id,created_by_credential_id`

func scanCatalogRelease(row pgx.Row) (domain.Release, error) {
	var r domain.Release
	err := row.Scan(&r.ID, &r.ServiceID, &r.SourceCommit, &r.ImageDigest, &r.CreatedBy, &r.CreatedAt, &r.CreatedByMachineID, &r.CreatedByCredentialID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Release{}, domain.ErrNotFound
	}
	return r, err
}

func completeCatalogRelease(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, r *domain.Release) error {
	var err error
	r.Sources, err = loadReleaseSources(ctx, tx, org, r.ServiceID, r.ID)
	if err != nil {
		return err
	}
	r.Artifacts, err = loadReleaseArtifacts(ctx, tx, org, r.ServiceID, r.ID)
	return err
}

func (store *Store) GetVisibleRelease(ctx context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, id domain.ReleaseID) (domain.Release, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return domain.Release{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	s, err := catalogSnapshot(ctx, tx, actor, org)
	if err != nil {
		return domain.Release{}, err
	}
	if domain.Authorize(s, domain.AuthorizationRequest{Capability: domain.CapabilityViewService, ServiceID: service}) != nil {
		return domain.Release{}, domain.ErrNotFound
	}
	r, err := scanCatalogRelease(tx.QueryRow(ctx, `SELECT `+catalogReleaseColumns+` FROM releases WHERE organization_id=$1 AND service_id=$2 AND id=$3`, org, service, id))
	if err != nil {
		return domain.Release{}, err
	}
	if err = completeCatalogRelease(ctx, tx, org, &r); err != nil {
		return domain.Release{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.Release{}, err
	}
	return r, nil
}

func (store *Store) ListVisibleReleasePage(ctx context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, q domain.ReleaseListQuery) (domain.ReleasePage, error) {
	if err := q.Validate(); err != nil {
		return domain.ReleasePage{}, err
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return domain.ReleasePage{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	s, err := catalogSnapshot(ctx, tx, actor, org)
	if err != nil {
		return domain.ReleasePage{}, err
	}
	if domain.Authorize(s, domain.AuthorizationRequest{Capability: domain.CapabilityViewService, ServiceID: service}) != nil {
		return domain.ReleasePage{}, domain.ErrAccessDenied
	}
	// The immutable cursor must actually exist in this service. Never look up
	// another tenant's release, even just to obtain its ordering timestamp.
	var anchor time.Time
	if q.After != "" {
		err = tx.QueryRow(ctx, `SELECT created_at FROM releases WHERE organization_id=$1 AND service_id=$2 AND id=$3`, org, service, q.After).Scan(&anchor)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ReleasePage{}, domain.ErrInvalidReleasePage
		}
		if err != nil {
			return domain.ReleasePage{}, err
		}
	}
	// Use the existing list's exact order: newest first, ID ascending on ties.
	// Limit before loading child records. The extra row detects another page.
	query := `SELECT ` + catalogReleaseColumns + ` FROM releases WHERE organization_id=$1 AND service_id=$2`
	args := []any{org, service, q.Limit + 1}
	if q.After != "" {
		query += ` AND created_at <= $4 AND (created_at < $4 OR id > $5)`
		args = append(args, anchor, q.After)
	}
	rows, err := tx.Query(ctx, query+` ORDER BY created_at DESC,id ASC LIMIT $3`, args...)
	if err != nil {
		return domain.ReleasePage{}, err
	}
	defer rows.Close()
	page := domain.ReleasePage{Items: make([]domain.Release, 0, q.Limit)}
	for rows.Next() {
		r, err := scanCatalogRelease(rows)
		if err != nil {
			return domain.ReleasePage{}, err
		}
		page.Items = append(page.Items, r)
	}
	if err = rows.Err(); err != nil {
		return domain.ReleasePage{}, err
	}
	rows.Close()
	if len(page.Items) > q.Limit {
		page.Items = page.Items[:q.Limit]
		id := page.Items[len(page.Items)-1].ID
		page.NextAfter = &id
	}
	for i := range page.Items {
		if err = completeCatalogRelease(ctx, tx, org, &page.Items[i]); err != nil {
			return domain.ReleasePage{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.ReleasePage{}, err
	}
	return page, nil
}

func (store *Store) ListVisibleCatalogMetadata(ctx context.Context, actor domain.UserID, org domain.OrganizationID) (domain.CatalogMetadata, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return domain.CatalogMetadata{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	s, err := catalogSnapshot(ctx, tx, actor, org)
	if err != nil {
		return domain.CatalogMetadata{}, err
	}
	teams := make(map[domain.TeamID]bool)
	projects := make(map[domain.ProjectID]bool)
	for _, service := range s.Services {
		if domain.Authorize(s, domain.AuthorizationRequest{Capability: domain.CapabilityViewService, ServiceID: service.ID}) != nil {
			continue
		}
		teams[service.OwningTeamID] = true
		if service.ProjectID != nil && *service.ProjectID != "" {
			projects[*service.ProjectID] = true
		}
	}
	out := domain.CatalogMetadata{Teams: make([]domain.Team, 0), Projects: make([]domain.Project, 0)}
	for _, team := range s.Teams {
		if team.OrganizationID == org && teams[team.ID] {
			out.Teams = append(out.Teams, team)
		}
	}
	sort.Slice(out.Teams, func(i, j int) bool { return out.Teams[i].ID < out.Teams[j].ID })
	if len(projects) > 0 {
		ids := make([]string, 0, len(projects))
		for id := range projects {
			ids = append(ids, string(id))
		}
		rows, err := tx.Query(ctx, `SELECT id,organization_id,slug,name,created_at FROM projects WHERE organization_id=$1 AND id=ANY($2::text[]) ORDER BY id`, org, ids)
		if err != nil {
			return domain.CatalogMetadata{}, fmt.Errorf("load catalog project metadata: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var p domain.Project
			if err := rows.Scan(&p.ID, &p.OrganizationID, &p.Slug, &p.Name, &p.CreatedAt); err != nil {
				return domain.CatalogMetadata{}, err
			}
			out.Projects = append(out.Projects, p)
		}
		if err := rows.Err(); err != nil {
			return domain.CatalogMetadata{}, err
		}
		rows.Close()
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.CatalogMetadata{}, err
	}
	return out, nil
}
