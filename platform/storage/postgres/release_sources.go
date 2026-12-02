package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

type releaseSourceQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func loadServiceRepositorySources(ctx context.Context, tx pgx.Tx, organizationID domain.OrganizationID, serviceID domain.ServiceID) ([]domain.ReleaseSource, error) {
	rows, err := tx.Query(ctx, `SELECT sr.id, r.id, r.canonical_url, sr.source_path
		FROM service_repositories sr JOIN repositories r
		ON r.organization_id=sr.organization_id AND r.id=sr.repository_id
		WHERE sr.organization_id=$1 AND sr.service_id=$2 ORDER BY sr.id`, organizationID, serviceID)
	if err != nil {
		return nil, fmt.Errorf("load linked release repositories: %w", err)
	}
	defer rows.Close()
	sources := make([]domain.ReleaseSource, 0)
	for rows.Next() {
		var source domain.ReleaseSource
		if err := rows.Scan(&source.ServiceRepositoryID, &source.RepositoryID, &source.RepositoryURL, &source.SourcePath); err != nil {
			return nil, fmt.Errorf("scan linked release repository: %w", err)
		}
		sources = append(sources, source)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read linked release repositories: %w", err)
	}
	return sources, nil
}

func loadReleaseSources(ctx context.Context, queryer releaseSourceQuerier, organizationID domain.OrganizationID, serviceID domain.ServiceID, releaseID domain.ReleaseID) ([]domain.ReleaseSource, error) {
	rows, err := queryer.Query(ctx, `SELECT rs.id, rs.service_repository_id, rs.repository_id, r.canonical_url, rs.source_path, rs.source_commit
		FROM release_sources rs JOIN repositories r ON r.organization_id=rs.organization_id AND r.id=rs.repository_id
		WHERE rs.organization_id=$1 AND rs.service_id=$2 AND rs.release_id=$3 ORDER BY rs.repository_id, rs.source_path`,
		organizationID, serviceID, releaseID)
	if err != nil {
		return nil, fmt.Errorf("load release source records: %w", err)
	}
	defer rows.Close()
	sources := make([]domain.ReleaseSource, 0)
	for rows.Next() {
		var source domain.ReleaseSource
		if err := rows.Scan(&source.ID, &source.ServiceRepositoryID, &source.RepositoryID, &source.RepositoryURL,
			&source.SourcePath, &source.Commit); err != nil {
			return nil, fmt.Errorf("scan release source record: %w", err)
		}
		sources = append(sources, source)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read release source records: %w", err)
	}
	return sources, nil
}

func releaseFingerprint(sourceCommit string, sources []domain.ReleaseSource, imageDigest string) string {
	parts := make([]string, 0, len(sources)+1)
	if len(sources) == 0 {
		parts = append(parts, "legacy:"+sourceCommit)
	} else {
		for _, source := range sources {
			parts = append(parts, string(source.RepositoryID)+":"+source.SourcePath+":"+source.Commit)
		}
		sort.Strings(parts)
	}
	value := strings.Join(parts, "\n") + "\n" + imageDigest
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}
