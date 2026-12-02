package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
)

func (store *Store) ListServiceRepositories(ctx context.Context, organizationID domain.OrganizationID, serviceID domain.ServiceID) ([]domain.ServiceRepository, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin service repository listing: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var scopedService string
	if err := tx.QueryRow(ctx, `SELECT id FROM services WHERE id=$1 AND organization_id=$2`, serviceID, organizationID).Scan(&scopedService); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("check service repository scope: %w", err)
	}
	rows, err := tx.Query(ctx, `SELECT sr.id, sr.service_id, sr.source_path, sr.linked_by, sr.linked_at,
		r.id, r.organization_id, r.canonical_url, r.provider, r.provider_repository_id, r.provider_default_branch, sr.verified_at, r.created_at, COALESCE(sr.provider_connection_id, ''), sr.routing_revision
		FROM service_repositories sr JOIN repositories r ON r.organization_id=sr.organization_id AND r.id=sr.repository_id
		WHERE sr.organization_id=$1 AND sr.service_id=$2 ORDER BY sr.source_path, r.canonical_url`, organizationID, serviceID)
	if err != nil {
		return nil, fmt.Errorf("list service repositories: %w", err)
	}
	defer rows.Close()
	links := make([]domain.ServiceRepository, 0)
	for rows.Next() {
		var link domain.ServiceRepository
		var verifiedAt *time.Time
		if err := rows.Scan(&link.ID, &link.ServiceID, &link.SourcePath, &link.LinkedBy, &link.LinkedAt,
			&link.Repository.ID, &link.Repository.OrganizationID, &link.Repository.CanonicalURL, &link.Repository.Provider,
			&link.Repository.ExternalID, &link.Repository.DefaultBranch, &verifiedAt, &link.Repository.CreatedAt, &link.ProviderConnectionID, &link.RoutingRevision); err != nil {
			return nil, fmt.Errorf("scan service repository: %w", err)
		}
		link.VerifiedAt = verifiedAt
		links = append(links, link)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read service repositories: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish service repository listing: %w", err)
	}
	return links, nil
}

func (store *Store) RecordServiceRepositoryVerification(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID,
	serviceID domain.ServiceID, linkID domain.ServiceRepositoryID, verification sourcecontrol.RepositoryVerification) (domain.ServiceRepository, error) {
	if verification.Provider == "" || verification.ExternalID == "" || verification.DefaultBranch == "" || verification.VerifiedAt.IsZero() {
		return domain.ServiceRepository{}, errors.New("repository verification metadata is incomplete")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.ServiceRepository{}, fmt.Errorf("begin repository verification record: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var owningTeamID domain.TeamID
	if err := tx.QueryRow(ctx, `SELECT owning_team_id FROM services WHERE id=$1 AND organization_id=$2`, serviceID, organizationID).Scan(&owningTeamID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ServiceRepository{}, domain.ErrNotFound
		}
		return domain.ServiceRepository{}, fmt.Errorf("load repository verification service owner: %w", err)
	}
	if err := requireServiceRegistrar(ctx, tx, actorID, organizationID, owningTeamID); err != nil {
		return domain.ServiceRepository{}, err
	}
	var repositoryID domain.RepositoryID
	if err := tx.QueryRow(ctx, `SELECT repository_id FROM service_repositories WHERE id=$1 AND organization_id=$2 AND service_id=$3 FOR UPDATE`,
		linkID, organizationID, serviceID).Scan(&repositoryID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ServiceRepository{}, domain.ErrNotFound
		}
		return domain.ServiceRepository{}, fmt.Errorf("load repository verification link: %w", err)
	}
	if err := checkSourceVerification(ctx, tx, organizationID, serviceID, linkID, verification.VerificationState); err != nil {
		return domain.ServiceRepository{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE repositories SET provider=$3, provider_repository_id=$4, provider_default_branch=$5
		WHERE organization_id=$1 AND id=$2`, organizationID, repositoryID, verification.Provider, verification.ExternalID,
		verification.DefaultBranch); err != nil {
		return domain.ServiceRepository{}, translateConstraintError(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE service_repositories SET verified_at=$4
		WHERE organization_id=$1 AND service_id=$2 AND id=$3`, organizationID, serviceID, linkID, verification.VerifiedAt.UTC()); err != nil {
		return domain.ServiceRepository{}, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "service.repository.verify", "service_repository", string(linkID), verification.VerifiedAt.UTC()); err != nil {
		return domain.ServiceRepository{}, err
	}
	var link domain.ServiceRepository
	var verifiedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT sr.id, sr.service_id, sr.source_path, sr.linked_by, sr.linked_at,
		r.id, r.organization_id, r.canonical_url, r.provider, r.provider_repository_id, r.provider_default_branch, sr.verified_at, r.created_at, COALESCE(sr.provider_connection_id, ''), sr.routing_revision
		FROM service_repositories sr JOIN repositories r ON r.organization_id=sr.organization_id AND r.id=sr.repository_id
		WHERE sr.organization_id=$1 AND sr.service_id=$2 AND sr.id=$3`, organizationID, serviceID, linkID).
		Scan(&link.ID, &link.ServiceID, &link.SourcePath, &link.LinkedBy, &link.LinkedAt,
			&link.Repository.ID, &link.Repository.OrganizationID, &link.Repository.CanonicalURL, &link.Repository.Provider,
			&link.Repository.ExternalID, &link.Repository.DefaultBranch, &verifiedAt, &link.Repository.CreatedAt, &link.ProviderConnectionID, &link.RoutingRevision); err != nil {
		return domain.ServiceRepository{}, fmt.Errorf("reload verified repository link: %w", err)
	}
	link.VerifiedAt = verifiedAt
	if err := tx.Commit(ctx); err != nil {
		return domain.ServiceRepository{}, translateConstraintError(err)
	}
	return link, nil
}

func (store *Store) LinkServiceRepository(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, serviceID domain.ServiceID, canonicalURL, sourcePath string) (domain.ServiceRepository, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.ServiceRepository{}, fmt.Errorf("begin service repository link: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var owningTeamID domain.TeamID
	if err := tx.QueryRow(ctx, `SELECT owning_team_id FROM services WHERE id=$1 AND organization_id=$2`, serviceID, organizationID).Scan(&owningTeamID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ServiceRepository{}, domain.ErrNotFound
		}
		return domain.ServiceRepository{}, fmt.Errorf("load repository link service owner: %w", err)
	}
	if err := requireServiceRegistrar(ctx, tx, actorID, organizationID, owningTeamID); err != nil {
		return domain.ServiceRepository{}, err
	}
	now := time.Now().UTC()
	repositoryID, err := newID("repo")
	if err != nil {
		return domain.ServiceRepository{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO repositories(id, organization_id, canonical_url, created_at) VALUES ($1,$2,$3,$4) ON CONFLICT (organization_id, canonical_url) DO NOTHING`, repositoryID, organizationID, canonicalURL, now); err != nil {
		return domain.ServiceRepository{}, translateConstraintError(err)
	}
	var repository domain.Repository
	if err := tx.QueryRow(ctx, `SELECT id, organization_id, canonical_url, created_at FROM repositories WHERE organization_id=$1 AND canonical_url=$2 FOR KEY SHARE`, organizationID, canonicalURL).
		Scan(&repository.ID, &repository.OrganizationID, &repository.CanonicalURL, &repository.CreatedAt); err != nil {
		return domain.ServiceRepository{}, fmt.Errorf("load linked repository: %w", err)
	}
	linkID, err := newID("svcrepo")
	if err != nil {
		return domain.ServiceRepository{}, err
	}
	link := domain.ServiceRepository{ID: domain.ServiceRepositoryID(linkID), Repository: repository, ServiceID: serviceID,
		SourcePath: sourcePath, LinkedBy: actorID, LinkedAt: now}
	if _, err := tx.Exec(ctx, `INSERT INTO service_repositories(id, organization_id, service_id, repository_id, source_path, linked_by, linked_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, link.ID, organizationID, serviceID, repository.ID, sourcePath, actorID, now); err != nil {
		return domain.ServiceRepository{}, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "service.repository.link", "service_repository", string(link.ID), now); err != nil {
		return domain.ServiceRepository{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ServiceRepository{}, translateConstraintError(err)
	}
	return link, nil
}

func (store *Store) UnlinkServiceRepository(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, serviceID domain.ServiceID, linkID domain.ServiceRepositoryID) error {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return fmt.Errorf("begin service repository unlink: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var owningTeamID domain.TeamID
	if err := tx.QueryRow(ctx, `SELECT owning_team_id FROM services WHERE id=$1 AND organization_id=$2`, serviceID, organizationID).Scan(&owningTeamID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("load repository unlink service owner: %w", err)
	}
	if err := requireServiceRegistrar(ctx, tx, actorID, organizationID, owningTeamID); err != nil {
		return err
	}
	var deletedID string
	if err := tx.QueryRow(ctx, `DELETE FROM service_repositories WHERE id=$1 AND organization_id=$2 AND service_id=$3 RETURNING id`, linkID, organizationID, serviceID).Scan(&deletedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("remove service repository link: %w", err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "service.repository.unlink", "service_repository", deletedID, time.Now().UTC()); err != nil {
		return err
	}
	return translateConstraintError(tx.Commit(ctx))
}
