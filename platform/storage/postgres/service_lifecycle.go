package postgres

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// Service lifecycle mutations use the organization's existing write lock,
// authoritative authorization snapshot and a common optimistic revision. The
// service ID/slug/owner/project and all prior associations stay unchanged.
func (store *Store) UpdateServiceMetadata(ctx context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, update domain.ServiceMetadataUpdate) (domain.ServiceState, error) {
	if err := update.Validate(); err != nil {
		return domain.ServiceState{}, err
	}
	return store.mutateServiceLifecycle(ctx, actor, org, service, update.ExpectedRevision, strings.TrimSpace(update.Name), "")
}

func (store *Store) AddServiceEnvironment(ctx context.Context, actor domain.UserID, org domain.OrganizationID, service domain.ServiceID, addition domain.ServiceEnvironmentAddition) (domain.ServiceState, error) {
	if err := addition.Validate(); err != nil {
		return domain.ServiceState{}, err
	}
	return store.mutateServiceLifecycle(ctx, actor, org, service, addition.ExpectedRevision, "", addition.EnvironmentID)
}

func (store *Store) mutateServiceLifecycle(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.ServiceID, expected int64, name string, environment domain.EnvironmentID) (domain.ServiceState, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.ServiceState{}, translateConstraintError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var locked string
	if err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE id=$1 FOR UPDATE`, org).Scan(&locked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ServiceState{}, domain.ErrAccessDenied
		}
		return domain.ServiceState{}, translateConstraintError(err)
	}
	// User status is global across organizations; protect it in addition to
	// the existing organization lock used by membership/grant mutations.
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id=$1 FOR SHARE`, actor).Scan(&locked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ServiceState{}, domain.ErrAccessDenied
		}
		return domain.ServiceState{}, translateConstraintError(err)
	}
	snapshot, err := catalogSnapshot(ctx, tx, actor, org)
	if err != nil {
		return domain.ServiceState{}, translateConstraintError(err)
	}
	if domain.Authorize(snapshot, domain.AuthorizationRequest{Capability: domain.CapabilityManageService, ServiceID: id}) != nil {
		return domain.ServiceState{}, domain.ErrAccessDenied
	}
	if environment != "" {
		// Associating an existing service can activate existing environment
		// grants for this pair. Require environment.configure as well as
		// service.manage (currently administrator-only).
		if domain.Authorize(snapshot, domain.AuthorizationRequest{Capability: domain.CapabilityConfigureEnv}) != nil {
			return domain.ServiceState{}, domain.ErrAccessDenied
		}
		if domain.Authorize(snapshot, domain.AuthorizationRequest{Capability: domain.CapabilityConfigureEnv, EnvironmentID: environment}) != nil {
			return domain.ServiceState{}, domain.ErrNotFound
		}
	}
	idx := -1
	for i, service := range snapshot.Services {
		if service.ID == id && service.OrganizationID == org {
			idx = i
			break
		}
	}
	if idx < 0 {
		return domain.ServiceState{}, domain.ErrAccessDenied
	}
	service := snapshot.Services[idx]
	if service.Revision != expected {
		return domain.ServiceState{}, domain.ErrConflict
	}
	changed := name != "" && name != service.Name
	if environment != "" {
		changed = true
		for _, binding := range snapshot.ServiceEnvironments {
			if binding.ServiceID == id && binding.EnvironmentID == environment {
				changed = false
				break
			}
		}
	}
	if !changed {
		if err := tx.Commit(ctx); err != nil {
			return domain.ServiceState{}, translateConstraintError(err)
		}
		return domain.ProjectServiceState(snapshot, service), nil
	}
	if service.Revision == math.MaxInt64 {
		return domain.ServiceState{}, domain.ErrConflict
	}
	now := time.Now().UTC()
	action, targetKind, targetID := "service.rename", "service", string(id)
	if environment != "" {
		bindingID, err := newID("svcenv")
		if err != nil {
			return domain.ServiceState{}, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO service_environments(id,organization_id,service_id,environment_id,created_at) VALUES($1,$2,$3,$4,$5)`, bindingID, org, id, environment, now); err != nil {
			return domain.ServiceState{}, translateConstraintError(err)
		}
		snapshot.ServiceEnvironments = append(snapshot.ServiceEnvironments, domain.ServiceEnvironment{ID: domain.ServiceEnvironmentID(bindingID), ServiceID: id, EnvironmentID: environment, CreatedAt: now})
		sort.Slice(snapshot.ServiceEnvironments, func(i, j int) bool { return snapshot.ServiceEnvironments[i].ID < snapshot.ServiceEnvironments[j].ID })
		action, targetKind, targetID = "service.environment.add", "service_environment", bindingID
	} else {
		service.Name = name
	}
	tag, err := tx.Exec(ctx, `UPDATE services SET name=$3,revision=revision+1 WHERE organization_id=$1 AND id=$2 AND revision=$4`, org, id, service.Name, expected)
	if err != nil {
		return domain.ServiceState{}, translateConstraintError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ServiceState{}, domain.ErrConflict
	}
	service.Revision++
	snapshot.Services[idx] = service
	if err := insertAudit(ctx, tx, org, actor, action, targetKind, targetID, now); err != nil {
		return domain.ServiceState{}, translateConstraintError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ServiceState{}, translateConstraintError(err)
	}
	return domain.ProjectServiceState(snapshot, service), nil
}
