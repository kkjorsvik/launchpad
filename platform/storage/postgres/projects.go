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

func (store *Store) ListProjects(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID) ([]domain.Project, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin project listing: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, false); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT id, organization_id, slug, name, created_at FROM projects WHERE organization_id=$1 ORDER BY slug`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()
	projects := make([]domain.Project, 0)
	for rows.Next() {
		var project domain.Project
		if err := rows.Scan(&project.ID, &project.OrganizationID, &project.Slug, &project.Name, &project.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan project: %w", err)
		}
		projects = append(projects, project)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read projects: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish project listing: %w", err)
	}
	return projects, nil
}

func (store *Store) CreateProject(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, slug, name string) (domain.Project, error) {
	slug, name = strings.TrimSpace(slug), strings.TrimSpace(name)
	if !validSlug(slug) || name == "" {
		return domain.Project{}, errors.New("project slug and name are invalid")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.Project{}, fmt.Errorf("begin project creation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, true); err != nil {
		return domain.Project{}, err
	}
	id, err := newID("prj")
	if err != nil {
		return domain.Project{}, err
	}
	project := domain.Project{ID: domain.ProjectID(id), OrganizationID: organizationID, Slug: slug, Name: name, CreatedAt: time.Now().UTC()}
	if _, err := tx.Exec(ctx, `INSERT INTO projects(id, organization_id, slug, name, created_at) VALUES ($1,$2,$3,$4,$5)`, project.ID, organizationID, slug, name, project.CreatedAt); err != nil {
		return domain.Project{}, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "project.create", "project", string(project.ID), project.CreatedAt); err != nil {
		return domain.Project{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Project{}, translateConstraintError(err)
	}
	return project, nil
}
