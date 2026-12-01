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
