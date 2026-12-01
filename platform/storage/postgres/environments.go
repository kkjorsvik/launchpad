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

func (store *Store) ListEnvironments(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID) ([]domain.Environment, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin environment listing: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, false); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT id, organization_id, slug, name, approval_policy, created_at
		FROM environments WHERE organization_id=$1 ORDER BY slug`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("list environments: %w", err)
	}
	defer rows.Close()
	environments := make([]domain.Environment, 0)
	for rows.Next() {
		var environment domain.Environment
		var policy string
		if err := rows.Scan(&environment.ID, &environment.OrganizationID, &environment.Slug, &environment.Name, &policy, &environment.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan environment: %w", err)
		}
		environment.ApprovalPolicy = domain.DeploymentApprovalPolicy(policy)
		environments = append(environments, environment)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read environments: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish environment listing: %w", err)
	}
	return environments, nil
}

func (store *Store) CreateEnvironment(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, slug, name string, policy domain.DeploymentApprovalPolicy) (domain.Environment, error) {
	slug, name = strings.TrimSpace(slug), strings.TrimSpace(name)
	if !validSlug(slug) || name == "" || !validApprovalPolicy(policy) {
		return domain.Environment{}, errors.New("environment slug, name, and approval policy are invalid")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.Environment{}, fmt.Errorf("begin environment creation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, true); err != nil {
		return domain.Environment{}, err
	}
	id, err := newID("env")
	if err != nil {
		return domain.Environment{}, err
	}
	environment := domain.Environment{ID: domain.EnvironmentID(id), OrganizationID: organizationID,
		Slug: slug, Name: name, ApprovalPolicy: policy, CreatedAt: time.Now().UTC()}
	if _, err := tx.Exec(ctx, `INSERT INTO environments(id, organization_id, slug, name, approval_policy, created_at)
		VALUES ($1,$2,$3,$4,$5,$6)`, environment.ID, organizationID, slug, name, policy, environment.CreatedAt); err != nil {
		return domain.Environment{}, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "environment.create", "environment", string(environment.ID), environment.CreatedAt); err != nil {
		return domain.Environment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Environment{}, translateConstraintError(err)
	}
	return environment, nil
}

func validApprovalPolicy(policy domain.DeploymentApprovalPolicy) bool {
	return policy == domain.ApprovalNotRequired || policy == domain.ApprovalRequired ||
		policy == domain.ApprovalRequiredByDifferentUser
}
