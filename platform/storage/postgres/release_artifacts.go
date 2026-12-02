package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func loadReleaseArtifacts(ctx context.Context, q releaseSourceQuerier, org domain.OrganizationID, service domain.ServiceID, id domain.ReleaseID) ([]domain.ReleaseArtifact, error) {
	rows, err := q.Query(ctx, `SELECT id,name,artifact_type,digest,media_type,locator FROM release_artifacts WHERE organization_id=$1 AND service_id=$2 AND release_id=$3 ORDER BY name`, org, service, id)
	if err != nil {
		return nil, fmt.Errorf("load release artifacts: %w", err)
	}
	defer rows.Close()
	result := make([]domain.ReleaseArtifact, 0)
	for rows.Next() {
		var a domain.ReleaseArtifact
		if err := rows.Scan(&a.ID, &a.Name, &a.Type, &a.Digest, &a.MediaType, &a.Locator); err != nil {
			return nil, fmt.Errorf("scan release artifact: %w", err)
		}
		result = append(result, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read release artifacts: %w", err)
	}
	return result, nil
}

// Versioned, order-independent fingerprint for typed sets. Single images
// retain the existing digest-based identity for API compatibility.
func typedReleaseFingerprint(commit string, sources []domain.ReleaseSource, specs []domain.ArtifactSpec) string {
	ordered := append([]domain.ArtifactSpec(nil), specs...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Name < ordered[j].Name })
	encoded, _ := json.Marshal(ordered)
	sum := sha256.Sum256([]byte("typed-artifacts-v1:" + releaseFingerprint(commit, sources, "") + ":" + string(encoded)))
	return hex.EncodeToString(sum[:])
}
