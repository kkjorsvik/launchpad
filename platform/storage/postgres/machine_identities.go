package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

const machineInsertColumns = `id,organization_id,name,status,created_by,updated_by,created_at,updated_at`
const machineColumns = machineInsertColumns + `,source_system,source_instance,last_used_at,last_reported_at`
const machineGrantColumns = `id,organization_id,machine_identity_id,capability,service_id,environment_id,granted_by,granted_at,revoked_by,revoked_at`

func machineError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	for _, safe := range []error{domain.ErrNotFound, domain.ErrAccessDenied, domain.ErrInvalidMachineIdentity, domain.ErrInvalidMachineGrant, domain.ErrInvalidMachineCredential, domain.ErrConflict} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	if errors.Is(translateConstraintError(err), domain.ErrConflict) {
		return domain.ErrConflict
	}
	return errors.New("machine identity operation failed")
}

func scanMachine(row pgx.Row) (domain.MachineIdentity, error) {
	var m domain.MachineIdentity
	var system, instance *string
	err := row.Scan(&m.ID, &m.OrganizationID, &m.Name, &m.Status, &m.CreatedBy, &m.UpdatedBy, &m.CreatedAt, &m.UpdatedAt, &system, &instance, &m.LastUsedAt, &m.LastReportedAt)
	if err == nil && system != nil && instance != nil {
		m.Source = &domain.MachineSource{System: *system, Instance: *instance}
	}
	return m, machineError(err)
}

func scanMachineGrant(row pgx.Row) (domain.MachineGrant, error) {
	var g domain.MachineGrant
	err := row.Scan(&g.ID, &g.OrganizationID, &g.MachineIdentityID, &g.Capability, &g.ServiceID, &g.EnvironmentID, &g.GrantedBy, &g.GrantedAt, &g.RevokedBy, &g.RevokedAt)
	return g, machineError(err)
}

// Administrative methods reuse the active organization administrator
// transaction guard. Machine principals cannot act as administrators.
func (store *Store) CreateMachineIdentity(ctx context.Context, actor domain.UserID, org domain.OrganizationID, name string) (domain.MachineIdentity, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := domain.ValidateMachineIdentityName(name); err != nil {
		return domain.MachineIdentity{}, err
	}
	id, err := newID("machine")
	if err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	now := time.Now().UTC()
	m, err := scanMachine(tx.QueryRow(ctx, `INSERT INTO machine_identities(`+machineInsertColumns+`) VALUES($1,$2,$3,'active',$4,$4,$5,$5) RETURNING `+machineColumns, id, org, name, actor, now))
	if err != nil {
		return domain.MachineIdentity{}, err
	}
	if err := insertAudit(ctx, tx, org, actor, "machine_identity.create", "machine_identity", id, now); err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	return m, nil
}

func (store *Store) ListMachineIdentities(ctx context.Context, actor domain.UserID, org domain.OrganizationID) ([]domain.MachineIdentity, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return nil, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT `+machineColumns+` FROM machine_identities WHERE organization_id=$1 ORDER BY created_at,id`, org)
	if err != nil {
		return nil, machineError(err)
	}
	defer rows.Close()
	result := make([]domain.MachineIdentity, 0)
	for rows.Next() {
		m, err := scanMachine(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	if err := rows.Err(); err != nil {
		return nil, machineError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, machineError(err)
	}
	return result, nil
}

func (store *Store) GetMachineIdentity(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.MachineIdentityID) (domain.MachineIdentity, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	m, err := scanMachine(tx.QueryRow(ctx, `SELECT `+machineColumns+` FROM machine_identities WHERE organization_id=$1 AND id=$2`, org, id))
	if err != nil {
		return domain.MachineIdentity{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	return m, nil
}

func (store *Store) UpdateMachineIdentity(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.MachineIdentityID, name string) (domain.MachineIdentity, error) {
	return store.changeMachineIdentity(ctx, actor, org, id, &name)
}
func (store *Store) DisableMachineIdentity(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.MachineIdentityID) (domain.MachineIdentity, error) {
	return store.changeMachineIdentity(ctx, actor, org, id, nil)
}
func (store *Store) changeMachineIdentity(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.MachineIdentityID, name *string) (domain.MachineIdentity, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	m, err := scanMachine(tx.QueryRow(ctx, `SELECT `+machineColumns+` FROM machine_identities WHERE organization_id=$1 AND id=$2 FOR UPDATE`, org, id))
	if err != nil {
		return domain.MachineIdentity{}, err
	}
	action := "machine_identity.disable"
	if name != nil {
		if err := domain.ValidateMachineIdentityName(*name); err != nil {
			return domain.MachineIdentity{}, err
		}
		m.Name = *name
		action = "machine_identity.update"
	} else {
		m.Status = domain.MachineIdentityDisabled
	}
	now := time.Now().UTC()
	m, err = scanMachine(tx.QueryRow(ctx, `UPDATE machine_identities SET name=$3,status=$4,updated_by=$5,updated_at=$6 WHERE organization_id=$1 AND id=$2 RETURNING `+machineColumns, org, id, m.Name, m.Status, actor, now))
	if err != nil {
		return domain.MachineIdentity{}, err
	}
	if err := insertAudit(ctx, tx, org, actor, action, "machine_identity", string(id), now); err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	return m, nil
}

// CreateMachineGrant authorizes only the two explicit machine capabilities.
// The grant scope and identity are immutable; revoke and create a new grant
// to change scope. Disabled identities cannot receive new grants.
func (store *Store) CreateMachineGrant(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.MachineIdentityID, scope domain.MachineScope) (domain.MachineGrant, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return domain.MachineGrant{}, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := scope.Validate(); err != nil {
		return domain.MachineGrant{}, err
	}
	m, err := scanMachine(tx.QueryRow(ctx, `SELECT `+machineColumns+` FROM machine_identities WHERE organization_id=$1 AND id=$2 FOR UPDATE`, org, id))
	if err != nil {
		return domain.MachineGrant{}, err
	}
	if m.Status != domain.MachineIdentityActive {
		return domain.MachineGrant{}, domain.ErrConflict
	}
	var target string
	if scope.EnvironmentID == nil {
		err = tx.QueryRow(ctx, `SELECT id FROM services WHERE organization_id=$1 AND id=$2 FOR SHARE`, org, scope.ServiceID).Scan(&target)
	} else {
		err = tx.QueryRow(ctx, `SELECT id FROM service_environments WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3 FOR SHARE`, org, scope.ServiceID, *scope.EnvironmentID).Scan(&target)
	}
	if err != nil {
		return domain.MachineGrant{}, machineError(err)
	}
	grantID, err := newID("machine_grant")
	if err != nil {
		return domain.MachineGrant{}, machineError(err)
	}
	now := time.Now().UTC()
	g, err := scanMachineGrant(tx.QueryRow(ctx, `INSERT INTO machine_grants(id,organization_id,machine_identity_id,capability,service_id,environment_id,granted_by,granted_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+machineGrantColumns, grantID, org, id, scope.Capability, scope.ServiceID, scope.EnvironmentID, actor, now))
	if err != nil {
		return domain.MachineGrant{}, err
	}
	if err := insertAudit(ctx, tx, org, actor, "machine_grant.create", "machine_grant", grantID, now); err != nil {
		return domain.MachineGrant{}, machineError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MachineGrant{}, machineError(err)
	}
	return g, nil
}

func (store *Store) ListMachineGrants(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.MachineIdentityID) ([]domain.MachineGrant, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return nil, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := scanMachine(tx.QueryRow(ctx, `SELECT `+machineColumns+` FROM machine_identities WHERE organization_id=$1 AND id=$2`, org, id)); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT `+machineGrantColumns+` FROM machine_grants WHERE organization_id=$1 AND machine_identity_id=$2 ORDER BY granted_at,id`, org, id)
	if err != nil {
		return nil, machineError(err)
	}
	defer rows.Close()
	result := make([]domain.MachineGrant, 0)
	for rows.Next() {
		g, err := scanMachineGrant(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, g)
	}
	if err := rows.Err(); err != nil {
		return nil, machineError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, machineError(err)
	}
	return result, nil
}

func (store *Store) RevokeMachineGrant(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.MachineIdentityID, grantID domain.MachineGrantID) (domain.MachineGrant, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return domain.MachineGrant{}, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	g, err := scanMachineGrant(tx.QueryRow(ctx, `SELECT `+machineGrantColumns+` FROM machine_grants WHERE organization_id=$1 AND machine_identity_id=$2 AND id=$3 FOR UPDATE`, org, id, grantID))
	if err != nil {
		return domain.MachineGrant{}, err
	}
	if g.RevokedAt != nil {
		if err := tx.Commit(ctx); err != nil {
			return domain.MachineGrant{}, machineError(err)
		}
		return g, nil
	}
	now := time.Now().UTC()
	g, err = scanMachineGrant(tx.QueryRow(ctx, `UPDATE machine_grants SET revoked_by=$4,revoked_at=$5 WHERE organization_id=$1 AND machine_identity_id=$2 AND id=$3 RETURNING `+machineGrantColumns, org, id, grantID, actor, now))
	if err != nil {
		return domain.MachineGrant{}, err
	}
	if err := insertAudit(ctx, tx, org, actor, "machine_grant.revoke", "machine_grant", string(grantID), now); err != nil {
		return domain.MachineGrant{}, machineError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MachineGrant{}, machineError(err)
	}
	return g, nil
}

// CheckMachineAuthorization is a point-in-time check for an already verified
// principal, never authentication. Future mutations must repeat this check
// within their own transaction under the organization lock.
func (store *Store) CheckMachineAuthorization(ctx context.Context, org domain.OrganizationID, id domain.MachineIdentityID, scope domain.MachineScope) error {
	if org == "" || id == "" || scope.Validate() != nil {
		return domain.ErrAccessDenied
	}
	var allowed bool
	err := store.pool.QueryRow(ctx, `SELECT EXISTS(
 SELECT 1 FROM machine_identities m JOIN organizations o ON o.id=m.organization_id
 JOIN machine_grants g ON g.organization_id=m.organization_id AND g.machine_identity_id=m.id
 WHERE m.organization_id=$1 AND m.id=$2 AND m.status='active' AND o.status='active'
 AND g.revoked_at IS NULL AND g.capability=$3 AND g.service_id=$4 AND g.environment_id IS NOT DISTINCT FROM $5::text
 )`, org, id, scope.Capability, scope.ServiceID, scope.EnvironmentID).Scan(&allowed)
	if err != nil || !allowed {
		return domain.ErrAccessDenied
	}
	return nil
}
