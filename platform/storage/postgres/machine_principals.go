package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/machineidentity"
)

// AuthenticateMachineCredential is an internal persistence primitive, not an
// HTTP authenticator. Every failure is indistinguishable. A successful check
// updates last-use timestamps but does not authorize a specific action.
func (store *Store) AuthenticateMachineCredential(ctx context.Context, token string) (domain.MachinePrincipal, error) {
	return store.authenticateMachineCredential(ctx, "", token)
}

// AuthenticateMachineCredentialForOrganization refuses a foreign credential
// before any last-use update. The HTTP listener owns the organization scope.
func (store *Store) AuthenticateMachineCredentialForOrganization(ctx context.Context, org domain.OrganizationID, token string) (domain.MachinePrincipal, error) {
	if org == "" {
		return domain.MachinePrincipal{}, domain.ErrAccessDenied
	}
	return store.authenticateMachineCredential(ctx, org, token)
}

func (store *Store) authenticateMachineCredential(ctx context.Context, expectedOrg domain.OrganizationID, token string) (domain.MachinePrincipal, error) {
	id, digest, err := machineidentity.ParseVerifier(token)
	if err != nil {
		return domain.MachinePrincipal{}, domain.ErrAccessDenied
	}
	var org domain.OrganizationID
	var expected []byte
	if err := store.pool.QueryRow(ctx, `SELECT organization_id,verifier FROM machine_credentials WHERE id=$1 AND ($2='' OR organization_id=$2)`, id, expectedOrg).Scan(&org, &expected); err != nil || !machineidentity.Matches(expected, digest) {
		return domain.MachinePrincipal{}, domain.ErrAccessDenied
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return domain.MachinePrincipal{}, domain.ErrAccessDenied
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The same organization lock serializes disablement/grant/credential changes.
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM organizations WHERE id=$1 FOR UPDATE`, org).Scan(&status); err != nil || status != string(domain.OrganizationActive) {
		return domain.MachinePrincipal{}, domain.ErrAccessDenied
	}
	p := domain.MachinePrincipal{OrganizationID: org, CredentialID: id, AuthenticationMethod: domain.MachineAuthenticationCredential}
	var now time.Time
	err = tx.QueryRow(ctx, `SELECT c.machine_identity_id,m.source_system,m.source_instance,c.verifier,clock_timestamp()
 FROM machine_credentials c JOIN machine_identities m ON m.organization_id=c.organization_id AND m.id=c.machine_identity_id
 WHERE c.organization_id=$1 AND c.id=$2 AND c.revoked_at IS NULL AND c.expires_at>clock_timestamp()
 AND m.status='active' AND m.source_system IS NOT NULL
 AND EXISTS(SELECT 1 FROM machine_credential_grants cg JOIN machine_grants g ON g.organization_id=cg.organization_id AND g.machine_identity_id=cg.machine_identity_id AND g.id=cg.grant_id
 WHERE cg.organization_id=c.organization_id AND cg.machine_identity_id=c.machine_identity_id AND cg.credential_id=c.id AND g.revoked_at IS NULL)`, org, id).Scan(&p.MachineIdentityID, &p.Source.System, &p.Source.Instance, &expected, &now)
	if err != nil || !machineidentity.Matches(expected, digest) {
		return domain.MachinePrincipal{}, domain.ErrAccessDenied
	}
	if _, err := tx.Exec(ctx, `UPDATE machine_credentials SET last_used_at=GREATEST(last_used_at,$3) WHERE organization_id=$1 AND id=$2`, org, id, now); err != nil {
		return domain.MachinePrincipal{}, domain.ErrAccessDenied
	}
	if _, err := tx.Exec(ctx, `UPDATE machine_identities SET last_used_at=GREATEST(last_used_at,$3) WHERE organization_id=$1 AND id=$2`, org, p.MachineIdentityID, now); err != nil {
		return domain.MachinePrincipal{}, domain.ErrAccessDenied
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MachinePrincipal{}, domain.ErrAccessDenied
	}
	return p, nil
}

type machineAuthorizationQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// CheckMachinePrincipalAuthorization intersects the credential's fixed grant
// IDs with live grants and current lifecycle state. Never use a bare identity
// grant check for a credential-authenticated request.
func (store *Store) CheckMachinePrincipalAuthorization(ctx context.Context, p domain.MachinePrincipal, scope domain.MachineScope) error {
	return checkMachinePrincipalAuthorization(ctx, store.pool, p, scope)
}

// Future machine writes must call this helper after locking the organization
// in their write transaction, before accepting the operation and its audit.
func checkMachinePrincipalAuthorization(ctx context.Context, q machineAuthorizationQuerier, p domain.MachinePrincipal, scope domain.MachineScope) error {
	if p.AuthenticationMethod != domain.MachineAuthenticationCredential || p.OrganizationID == "" || p.MachineIdentityID == "" || p.CredentialID == "" || p.Source.Validate() != nil || scope.Validate() != nil {
		return domain.ErrAccessDenied
	}
	var allowed bool
	err := q.QueryRow(ctx, `SELECT EXISTS(
 SELECT 1 FROM machine_credentials c
 JOIN machine_identities m ON m.organization_id=c.organization_id AND m.id=c.machine_identity_id
 JOIN organizations o ON o.id=c.organization_id
 JOIN machine_credential_grants cg ON cg.organization_id=c.organization_id AND cg.machine_identity_id=c.machine_identity_id AND cg.credential_id=c.id
 JOIN machine_grants g ON g.organization_id=cg.organization_id AND g.machine_identity_id=cg.machine_identity_id AND g.id=cg.grant_id
 WHERE c.organization_id=$1 AND c.machine_identity_id=$2 AND c.id=$3 AND c.revoked_at IS NULL AND c.expires_at>clock_timestamp()
 AND m.status='active' AND o.status='active' AND m.source_system=$4 AND m.source_instance=$5
 AND g.revoked_at IS NULL AND g.capability=$6 AND g.service_id=$7 AND g.environment_id IS NOT DISTINCT FROM $8::text
 )`, p.OrganizationID, p.MachineIdentityID, p.CredentialID, p.Source.System, p.Source.Instance, scope.Capability, scope.ServiceID, scope.EnvironmentID).Scan(&allowed)
	if err != nil || !allowed {
		return domain.ErrAccessDenied
	}
	return nil
}

// insertMachineAudit is for future authorized writes; the caller supplies an
// already verified principal and must recheck authorization in this transaction.
func insertMachineAudit(ctx context.Context, tx pgx.Tx, p domain.MachinePrincipal, action, targetKind, targetID string, outcome domain.AuditOutcome, now time.Time) error {
	credential := p.CredentialID
	identity := p.MachineIdentityID
	if p.OrganizationID == "" || p.AuthenticationMethod != domain.MachineAuthenticationCredential || credential == "" || identity == "" {
		return domain.ErrAccessDenied
	}
	actor := domain.AuditActor{MachineID: &identity, CredentialID: &credential}
	if _, err := actor.Kind(); err != nil {
		return err
	}
	id, err := newID("audit")
	if err != nil {
		return machineError(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events(id,organization_id,machine_actor_id,machine_credential_actor_id,action,target_kind,target_id,outcome,occurred_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, p.OrganizationID, identity, credential, action, targetKind, targetID, outcome, now)
	return machineError(err)
}
