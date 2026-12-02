package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/machineidentity"
)

const credentialColumns = `id,organization_id,machine_identity_id,created_by,created_at,expires_at,last_used_at,revoked_by,revoked_at,rotated_from`

func scanCredential(row pgx.Row) (domain.MachineCredential, error) {
	var c domain.MachineCredential
	err := row.Scan(&c.ID, &c.OrganizationID, &c.MachineIdentityID, &c.CreatedBy, &c.CreatedAt, &c.ExpiresAt, &c.LastUsedAt, &c.RevokedBy, &c.RevokedAt, &c.RotatedFrom)
	return c, machineError(err)
}

// RegisterMachineSource sets an immutable run namespace. Replacing a source
// requires a new identity; historical run provenance cannot be reassigned.
func (store *Store) RegisterMachineSource(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.MachineIdentityID, source domain.MachineSource) (domain.MachineIdentity, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := source.Validate(); err != nil {
		return domain.MachineIdentity{}, err
	}
	m, err := scanMachine(tx.QueryRow(ctx, `SELECT `+machineColumns+` FROM machine_identities WHERE organization_id=$1 AND id=$2 FOR UPDATE`, org, id))
	if err != nil {
		return domain.MachineIdentity{}, err
	}
	if m.Source != nil || m.Status != domain.MachineIdentityActive {
		return domain.MachineIdentity{}, domain.ErrConflict
	}
	now := time.Now().UTC()
	m, err = scanMachine(tx.QueryRow(ctx, `UPDATE machine_identities SET source_system=$3,source_instance=$4,updated_by=$5,updated_at=$6 WHERE organization_id=$1 AND id=$2 RETURNING `+machineColumns, org, id, source.System, source.Instance, actor, now))
	if err != nil {
		return domain.MachineIdentity{}, err
	}
	if err := insertAudit(ctx, tx, org, actor, "machine_identity.source.register", "machine_identity", string(id), now); err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MachineIdentity{}, machineError(err)
	}
	return m, nil
}

func loadCredentialGrantIDs(ctx context.Context, tx pgx.Tx, c *domain.MachineCredential) error {
	rows, err := tx.Query(ctx, `SELECT grant_id FROM machine_credential_grants WHERE organization_id=$1 AND machine_identity_id=$2 AND credential_id=$3 ORDER BY grant_id`, c.OrganizationID, c.MachineIdentityID, c.ID)
	if err != nil {
		return machineError(err)
	}
	defer rows.Close()
	c.GrantIDs = make([]domain.MachineGrantID, 0)
	for rows.Next() {
		var id domain.MachineGrantID
		if err := rows.Scan(&id); err != nil {
			return machineError(err)
		}
		c.GrantIDs = append(c.GrantIDs, id)
	}
	return machineError(rows.Err())
}

func getCredential(ctx context.Context, tx pgx.Tx, org domain.OrganizationID, identity domain.MachineIdentityID, id domain.MachineCredentialID, lock bool) (domain.MachineCredential, error) {
	query := `SELECT ` + credentialColumns + ` FROM machine_credentials WHERE organization_id=$1 AND machine_identity_id=$2 AND id=$3`
	if lock {
		query += " FOR UPDATE"
	}
	c, err := scanCredential(tx.QueryRow(ctx, query, org, identity, id))
	if err != nil {
		return domain.MachineCredential{}, err
	}
	if err := loadCredentialGrantIDs(ctx, tx, &c); err != nil {
		return domain.MachineCredential{}, err
	}
	return c, nil
}

// IssueMachineCredential returns plaintext only after an audited commit. The
// caller must transport it securely once; list/get never return the verifier.
func (store *Store) IssueMachineCredential(ctx context.Context, actor domain.UserID, org domain.OrganizationID, identity domain.MachineIdentityID, grants []domain.MachineGrantID, expires time.Time) (domain.MachineCredential, string, error) {
	return store.replaceMachineCredential(ctx, actor, org, identity, nil, grants, expires)
}

// RotateMachineCredential atomically revokes the predecessor and issues a
// replacement with exactly its original grant IDs. Revoked scopes cannot rotate.
func (store *Store) RotateMachineCredential(ctx context.Context, actor domain.UserID, org domain.OrganizationID, identity domain.MachineIdentityID, old domain.MachineCredentialID, expires time.Time) (domain.MachineCredential, string, error) {
	return store.replaceMachineCredential(ctx, actor, org, identity, &old, nil, expires)
}

func (store *Store) replaceMachineCredential(ctx context.Context, actor domain.UserID, org domain.OrganizationID, identity domain.MachineIdentityID, old *domain.MachineCredentialID, grants []domain.MachineGrantID, expires time.Time) (domain.MachineCredential, string, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return domain.MachineCredential{}, "", machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	m, err := scanMachine(tx.QueryRow(ctx, `SELECT `+machineColumns+` FROM machine_identities WHERE organization_id=$1 AND id=$2 FOR UPDATE`, org, identity))
	if err != nil {
		return domain.MachineCredential{}, "", err
	}
	if m.Status != domain.MachineIdentityActive || m.Source == nil {
		return domain.MachineCredential{}, "", domain.ErrConflict
	}
	if old != nil {
		previous, err := getCredential(ctx, tx, org, identity, *old, true)
		if err != nil {
			return domain.MachineCredential{}, "", err
		}
		if previous.RevokedAt != nil {
			return domain.MachineCredential{}, "", domain.ErrConflict
		}
		grants = previous.GrantIDs
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return domain.MachineCredential{}, "", machineError(err)
	}
	// Match PostgreSQL microsecond precision before validating expiration.
	now = now.UTC().Truncate(time.Microsecond)
	expires = expires.UTC().Truncate(time.Microsecond)
	if err := domain.ValidateMachineCredentialSettings(grants, now, expires); err != nil {
		return domain.MachineCredential{}, "", err
	}
	for _, grant := range grants {
		var found domain.MachineGrantID
		if err := tx.QueryRow(ctx, `SELECT id FROM machine_grants WHERE organization_id=$1 AND machine_identity_id=$2 AND id=$3 AND revoked_at IS NULL FOR SHARE`, org, identity, grant).Scan(&found); err != nil {
			return domain.MachineCredential{}, "", machineError(err)
		}
	}
	id, err := newID("mcred")
	if err != nil {
		return domain.MachineCredential{}, "", machineError(err)
	}
	token, digest, err := machineidentity.Generate(domain.MachineCredentialID(id))
	if err != nil {
		return domain.MachineCredential{}, "", err
	}
	if old != nil {
		if _, err := tx.Exec(ctx, `UPDATE machine_credentials SET revoked_by=$4,revoked_at=$5 WHERE organization_id=$1 AND machine_identity_id=$2 AND id=$3`, org, identity, *old, actor, now); err != nil {
			return domain.MachineCredential{}, "", machineError(err)
		}
		if err := insertAudit(ctx, tx, org, actor, "machine_credential.revoke", "machine_credential", string(*old), now); err != nil {
			return domain.MachineCredential{}, "", machineError(err)
		}
	}
	c, err := scanCredential(tx.QueryRow(ctx, `INSERT INTO machine_credentials(id,organization_id,machine_identity_id,verifier,created_by,created_at,expires_at,rotated_from,scope_count) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+credentialColumns, id, org, identity, digest[:], actor, now, expires, old, len(grants)))
	if err != nil {
		return domain.MachineCredential{}, "", err
	}
	for _, grant := range grants {
		if _, err := tx.Exec(ctx, `INSERT INTO machine_credential_grants(organization_id,machine_identity_id,credential_id,grant_id) VALUES($1,$2,$3,$4)`, org, identity, c.ID, grant); err != nil {
			return domain.MachineCredential{}, "", machineError(err)
		}
	}
	if err := loadCredentialGrantIDs(ctx, tx, &c); err != nil {
		return domain.MachineCredential{}, "", err
	}
	action := "machine_credential.issue"
	if old != nil {
		action = "machine_credential.rotate"
	}
	if err := insertAudit(ctx, tx, org, actor, action, "machine_credential", id, now); err != nil {
		return domain.MachineCredential{}, "", machineError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MachineCredential{}, "", machineError(err)
	}
	return c, token, nil
}

func (store *Store) GetMachineCredential(ctx context.Context, actor domain.UserID, org domain.OrganizationID, identity domain.MachineIdentityID, id domain.MachineCredentialID) (domain.MachineCredential, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return domain.MachineCredential{}, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	c, err := getCredential(ctx, tx, org, identity, id, false)
	if err != nil {
		return domain.MachineCredential{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MachineCredential{}, machineError(err)
	}
	return c, nil
}

func (store *Store) ListMachineCredentials(ctx context.Context, actor domain.UserID, org domain.OrganizationID, identity domain.MachineIdentityID) ([]domain.MachineCredential, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return nil, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := scanMachine(tx.QueryRow(ctx, `SELECT `+machineColumns+` FROM machine_identities WHERE organization_id=$1 AND id=$2`, org, identity)); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT `+credentialColumns+` FROM machine_credentials WHERE organization_id=$1 AND machine_identity_id=$2 ORDER BY created_at,id`, org, identity)
	if err != nil {
		return nil, machineError(err)
	}
	defer rows.Close()
	result := make([]domain.MachineCredential, 0)
	for rows.Next() {
		c, err := scanCredential(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	if err := rows.Err(); err != nil {
		return nil, machineError(err)
	}
	rows.Close()
	for i := range result {
		if err := loadCredentialGrantIDs(ctx, tx, &result[i]); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, machineError(err)
	}
	return result, nil
}

func (store *Store) RevokeMachineCredential(ctx context.Context, actor domain.UserID, org domain.OrganizationID, identity domain.MachineIdentityID, id domain.MachineCredentialID) (domain.MachineCredential, error) {
	tx, err := store.connectionTransaction(ctx, actor, org, true)
	if err != nil {
		return domain.MachineCredential{}, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	c, err := getCredential(ctx, tx, org, identity, id, true)
	if err != nil {
		return domain.MachineCredential{}, err
	}
	if c.RevokedAt == nil {
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return domain.MachineCredential{}, machineError(err)
		}
		updated, err := scanCredential(tx.QueryRow(ctx, `UPDATE machine_credentials SET revoked_by=$4,revoked_at=$5 WHERE organization_id=$1 AND machine_identity_id=$2 AND id=$3 RETURNING `+credentialColumns, org, identity, id, actor, now))
		if err != nil {
			return domain.MachineCredential{}, err
		}
		updated.GrantIDs = c.GrantIDs
		c = updated
		if err := insertAudit(ctx, tx, org, actor, "machine_credential.revoke", "machine_credential", string(id), now); err != nil {
			return domain.MachineCredential{}, machineError(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MachineCredential{}, machineError(err)
	}
	return c, nil
}
