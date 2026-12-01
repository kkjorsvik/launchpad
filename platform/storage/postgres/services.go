package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func (store *Store) CreateService(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, owningTeamID domain.TeamID, projectID *domain.ProjectID, environmentIDs []domain.EnvironmentID, slug, name string) (domain.Service, error) {
	slug, name = strings.TrimSpace(slug), strings.TrimSpace(name)
	if !validSlug(slug) || name == "" || owningTeamID == "" {
		return domain.Service{}, errors.New("service slug, name, and owning team are required")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.Service{}, fmt.Errorf("begin service registration: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireServiceRegistrar(ctx, tx, actorID, organizationID, owningTeamID); err != nil {
		return domain.Service{}, err
	}
	if projectID != nil {
		var found domain.ProjectID
		if err := tx.QueryRow(ctx, `SELECT id FROM projects WHERE id=$1 AND organization_id=$2`, *projectID, organizationID).Scan(&found); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.Service{}, domain.ErrNotFound
			}
			return domain.Service{}, fmt.Errorf("check service project scope: %w", err)
		}
	}
	seenEnvironments := make(map[domain.EnvironmentID]struct{}, len(environmentIDs))
	for _, environmentID := range environmentIDs {
		if environmentID == "" {
			return domain.Service{}, errors.New("environment IDs must not be empty")
		}
		if _, exists := seenEnvironments[environmentID]; exists {
			return domain.Service{}, errors.New("environment IDs must be unique")
		}
		seenEnvironments[environmentID] = struct{}{}
		var found domain.EnvironmentID
		if err := tx.QueryRow(ctx, `SELECT id FROM environments WHERE id=$1 AND organization_id=$2 FOR KEY SHARE`, environmentID, organizationID).Scan(&found); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.Service{}, domain.ErrNotFound
			}
			return domain.Service{}, fmt.Errorf("check service environment scope: %w", err)
		}
	}
	id, err := newID("svc")
	if err != nil {
		return domain.Service{}, err
	}
	service := domain.Service{ID: domain.ServiceID(id), OrganizationID: organizationID, OwningTeamID: owningTeamID,
		ProjectID: projectID, Slug: slug, Name: name, CreatedAt: time.Now().UTC()}
	if _, err := tx.Exec(ctx, `INSERT INTO services(id, organization_id, owning_team_id, project_id, slug, name, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, service.ID, organizationID, owningTeamID, projectID, slug, name, service.CreatedAt); err != nil {
		return domain.Service{}, translateConstraintError(err)
	}
	for _, environmentID := range environmentIDs {
		bindingID, err := newID("svcenv")
		if err != nil {
			return domain.Service{}, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO service_environments(id, organization_id, service_id, environment_id, created_at)
			VALUES ($1,$2,$3,$4,$5)`, bindingID, organizationID, service.ID, environmentID, service.CreatedAt); err != nil {
			return domain.Service{}, translateConstraintError(err)
		}
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "service.create", "service", string(service.ID), service.CreatedAt); err != nil {
		return domain.Service{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Service{}, translateConstraintError(err)
	}
	return service, nil
}

func (store *Store) ListServiceReleases(ctx context.Context, organizationID domain.OrganizationID, serviceID domain.ServiceID) ([]domain.Release, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin service release listing: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var scopedService string
	if err := tx.QueryRow(ctx, `SELECT id FROM services WHERE id=$1 AND organization_id=$2`, serviceID, organizationID).Scan(&scopedService); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("check service release scope: %w", err)
	}
	rows, err := tx.Query(ctx, `SELECT id, service_id, source_commit, image_digest, created_by, created_at
		FROM releases WHERE organization_id=$1 AND service_id=$2 ORDER BY created_at DESC, id`, organizationID, serviceID)
	if err != nil {
		return nil, fmt.Errorf("list service releases: %w", err)
	}
	defer rows.Close()
	releases := make([]domain.Release, 0)
	for rows.Next() {
		var release domain.Release
		if err := rows.Scan(&release.ID, &release.ServiceID, &release.SourceCommit, &release.ImageDigest, &release.CreatedBy, &release.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan service release: %w", err)
		}
		releases = append(releases, release)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read service releases: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish service release listing: %w", err)
	}
	return releases, nil
}

func (store *Store) CreateRelease(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, serviceID domain.ServiceID, sourceCommit, imageDigest string) (domain.Release, error) {
	sourceCommit, imageDigest = strings.ToLower(strings.TrimSpace(sourceCommit)), strings.TrimSpace(imageDigest)
	if domain.ValidateReleaseArtifact(sourceCommit, imageDigest) != nil {
		return domain.Release{}, domain.ErrInvalidReleaseArtifact
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.Release{}, fmt.Errorf("begin release registration: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var owningTeamID domain.TeamID
	if err := tx.QueryRow(ctx, `SELECT owning_team_id FROM services WHERE id=$1 AND organization_id=$2`, serviceID, organizationID).Scan(&owningTeamID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Release{}, domain.ErrNotFound
		}
		return domain.Release{}, fmt.Errorf("load release service owner: %w", err)
	}
	if err := requireServiceRegistrar(ctx, tx, actorID, organizationID, owningTeamID); err != nil {
		return domain.Release{}, err
	}
	var existingID domain.ReleaseID
	if err := tx.QueryRow(ctx, `SELECT id FROM releases WHERE organization_id=$1 AND service_id=$2 AND source_commit=$3 AND image_digest=$4`,
		organizationID, serviceID, sourceCommit, imageDigest).Scan(&existingID); err == nil {
		return domain.Release{}, domain.ErrConflict
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Release{}, fmt.Errorf("check duplicate release: %w", err)
	}
	id, err := newID("rel")
	if err != nil {
		return domain.Release{}, err
	}
	now := time.Now().UTC()
	release := domain.Release{ID: domain.ReleaseID(id), ServiceID: serviceID, SourceCommit: sourceCommit,
		ImageDigest: imageDigest, CreatedBy: actorID, CreatedAt: now}
	if _, err := tx.Exec(ctx, `INSERT INTO releases(id, organization_id, service_id, source_commit, image_digest, created_by, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, release.ID, organizationID, serviceID, sourceCommit, imageDigest, actorID, now); err != nil {
		return domain.Release{}, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "release.create", "release", string(release.ID), now); err != nil {
		return domain.Release{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Release{}, translateConstraintError(err)
	}
	return release, nil
}

func requireServiceRegistrar(ctx context.Context, tx pgx.Tx, actorID domain.UserID, organizationID domain.OrganizationID, teamID domain.TeamID) error {
	var lockedOrganization string
	if err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE id=$1 FOR UPDATE`, organizationID).Scan(&lockedOrganization); err != nil {
		return fmt.Errorf("lock service organization: %w", err)
	}
	var lockedTeam string
	if err := tx.QueryRow(ctx, `SELECT id FROM teams WHERE id=$1 AND organization_id=$2 FOR UPDATE`, teamID, organizationID).Scan(&lockedTeam); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("lock service team: %w", err)
	}
	var userStatus, membershipStatus, organizationRole string
	if err := tx.QueryRow(ctx, `SELECT u.status, m.status, m.role FROM users u JOIN organization_memberships m ON m.user_id=u.id
		WHERE u.id=$1 AND m.organization_id=$2 FOR UPDATE OF m`, actorID, organizationID).
		Scan(&userStatus, &membershipStatus, &organizationRole); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrAccessDenied
		}
		return fmt.Errorf("load service registrar organization membership: %w", err)
	}
	if userStatus != string(domain.UserActive) || membershipStatus != string(domain.MembershipActive) {
		return domain.ErrAccessDenied
	}
	if organizationRole == string(domain.OrganizationAdmin) {
		return nil
	}
	var teamRole, teamStatus string
	if err := tx.QueryRow(ctx, `SELECT role, status FROM team_memberships WHERE organization_id=$1 AND team_id=$2 AND user_id=$3 FOR UPDATE`,
		organizationID, teamID, actorID).Scan(&teamRole, &teamStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrAccessDenied
		}
		return fmt.Errorf("load service registrar team membership: %w", err)
	}
	if teamStatus != string(domain.MembershipActive) || (teamRole != string(domain.TeamOwner) && teamRole != string(domain.TeamDeveloper)) {
		return domain.ErrAccessDenied
	}
	return nil
}
