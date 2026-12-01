package postgres

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

type InvitationManagement interface {
	ListInvitations(context.Context, domain.UserID, domain.OrganizationID) ([]domain.Invitation, error)
	CreateInvitation(context.Context, domain.UserID, domain.OrganizationID, string, domain.OrganizationRole, *domain.TeamID, *domain.TeamRole) (domain.Invitation, string, error)
	RevokeInvitation(context.Context, domain.UserID, domain.OrganizationID, domain.InvitationID) error
	AcceptInvitation(context.Context, domain.OrganizationID, domain.VerifiedExternalIdentity, string) (domain.User, error)
}

var _ InvitationManagement = (*Store)(nil)

const invitationLifetime = 7 * 24 * time.Hour

func (store *Store) ListInvitations(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID) ([]domain.Invitation, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin invitation listing: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, false); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT id, organization_id, email, organization_role, team_id, team_role, created_by,
		created_at, expires_at, accepted_at, accepted_by, revoked_at
		FROM invitations WHERE organization_id=$1 ORDER BY created_at DESC, id`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("list invitations: %w", err)
	}
	defer rows.Close()
	invitations := make([]domain.Invitation, 0)
	for rows.Next() {
		invitation, err := scanInvitation(rows)
		if err != nil {
			return nil, fmt.Errorf("scan invitation: %w", err)
		}
		invitations = append(invitations, invitation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read invitations: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish invitation listing: %w", err)
	}
	return invitations, nil
}

func (store *Store) CreateInvitation(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, email string, organizationRole domain.OrganizationRole, teamID *domain.TeamID, teamRole *domain.TeamRole) (domain.Invitation, string, error) {
	email = strings.TrimSpace(email)
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 320 || !validOrganizationRole(organizationRole) {
		return domain.Invitation{}, "", errors.New("valid email and organization role are required")
	}
	if (teamID == nil) != (teamRole == nil) || (teamRole != nil && !validTeamRole(*teamRole)) {
		return domain.Invitation{}, "", errors.New("team ID and valid team role must be provided together")
	}
	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return domain.Invitation{}, "", fmt.Errorf("generate invitation token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes[:])
	tokenDigest := sha256.Sum256([]byte(token))
	tokenHash := hex.EncodeToString(tokenDigest[:])
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.Invitation{}, "", fmt.Errorf("begin invitation creation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, true); err != nil {
		return domain.Invitation{}, "", err
	}
	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `UPDATE invitations SET revoked_at=$3 WHERE organization_id=$1 AND email_normalized=$2
		AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at <= $3`, organizationID, strings.ToLower(email), now); err != nil {
		return domain.Invitation{}, "", fmt.Errorf("expire stale invitations: %w", err)
	}
	if teamID != nil {
		var found string
		if err := tx.QueryRow(ctx, `SELECT id FROM teams WHERE organization_id=$1 AND id=$2`, organizationID, *teamID).Scan(&found); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.Invitation{}, "", domain.ErrNotFound
			}
			return domain.Invitation{}, "", fmt.Errorf("check invitation team: %w", err)
		}
	}
	id, err := newID("invite")
	if err != nil {
		return domain.Invitation{}, "", err
	}
	expiresAt := now.Add(invitationLifetime)
	invitation := domain.Invitation{ID: domain.InvitationID(id), OrganizationID: organizationID, Email: email,
		OrganizationRole: organizationRole, TeamID: teamID, TeamRole: teamRole, CreatedBy: actorID, CreatedAt: now, ExpiresAt: expiresAt}
	if _, err := tx.Exec(ctx, `INSERT INTO invitations(id, organization_id, email, email_normalized, organization_role, team_id, team_role,
		token_hash, created_by, created_at, expires_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, invitation.ID,
		organizationID, email, strings.ToLower(email), organizationRole, teamID, teamRole, tokenHash, actorID, now, expiresAt); err != nil {
		return domain.Invitation{}, "", translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "invitation.create", "invitation", string(invitation.ID), now); err != nil {
		return domain.Invitation{}, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Invitation{}, "", translateConstraintError(err)
	}
	return invitation, token, nil
}

func (store *Store) RevokeInvitation(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, invitationID domain.InvitationID) error {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return fmt.Errorf("begin invitation revocation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, true); err != nil {
		return err
	}
	var acceptedAt, revokedAt *time.Time
	err = tx.QueryRow(ctx, `SELECT accepted_at, revoked_at FROM invitations WHERE id=$1 AND organization_id=$2 FOR UPDATE`, invitationID, organizationID).Scan(&acceptedAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load invitation: %w", err)
	}
	if acceptedAt != nil {
		return domain.ErrConflict
	}
	if revokedAt != nil {
		return tx.Commit(ctx)
	}
	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `UPDATE invitations SET revoked_at=$2 WHERE id=$1`, invitationID, now); err != nil {
		return translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "invitation.revoke", "invitation", string(invitationID), now); err != nil {
		return err
	}
	return translateConstraintError(tx.Commit(ctx))
}

func (store *Store) AcceptInvitation(ctx context.Context, organizationID domain.OrganizationID, identity domain.VerifiedExternalIdentity, token string) (domain.User, error) {
	if identity.Issuer == "" || identity.Subject == "" || !validVerifiedEmail(identity.Email) || !validInvitationToken(token) {
		return domain.User{}, domain.ErrInvalidInvitation
	}
	tokenDigest := sha256.Sum256([]byte(token))
	tokenHash := hex.EncodeToString(tokenDigest[:])
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.User{}, fmt.Errorf("begin invitation acceptance: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	now := time.Now().UTC()
	var lockedOrganization string
	if err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE id=$1 FOR UPDATE`, organizationID).Scan(&lockedOrganization); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, domain.ErrInvalidInvitation
		}
		return domain.User{}, fmt.Errorf("lock invitation organization: %w", err)
	}
	var invitation domain.Invitation
	var emailNormalized, organizationRole string
	err = tx.QueryRow(ctx, `SELECT id, organization_id, email, email_normalized, organization_role, team_id, team_role,
		created_by, created_at, expires_at, accepted_at, accepted_by, revoked_at
		FROM invitations WHERE organization_id=$1 AND token_hash=$2 FOR UPDATE`, organizationID, tokenHash).Scan(
		&invitation.ID, &invitation.OrganizationID, &invitation.Email, &emailNormalized, &organizationRole, &invitation.TeamID,
		&invitation.TeamRole, &invitation.CreatedBy, &invitation.CreatedAt, &invitation.ExpiresAt, &invitation.AcceptedAt,
		&invitation.AcceptedBy, &invitation.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (invitation.AcceptedAt != nil || invitation.RevokedAt != nil || !now.Before(invitation.ExpiresAt) || strings.ToLower(strings.TrimSpace(identity.Email)) != emailNormalized) {
		return domain.User{}, domain.ErrInvalidInvitation
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("load invitation for acceptance: %w", err)
	}
	invitation.OrganizationRole = domain.OrganizationRole(organizationRole)
	var user domain.User
	var userStatus string
	err = tx.QueryRow(ctx, `SELECT id, status, created_at, email, email_verified_at FROM users WHERE identity_issuer=$1 AND identity_subject=$2 FOR UPDATE`, identity.Issuer, identity.Subject).
		Scan(&user.ID, &userStatus, &user.CreatedAt, &user.Email, &user.EmailVerifiedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		userID, idErr := newID("usr")
		if idErr != nil {
			return domain.User{}, idErr
		}
		user.ID, user.Status, user.CreatedAt, user.Email, user.EmailVerifiedAt = domain.UserID(userID), domain.UserActive, now, strings.TrimSpace(identity.Email), &now
		if _, err := tx.Exec(ctx, `INSERT INTO users(id, identity_issuer, identity_subject, status, created_at, email, email_verified_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`, user.ID, identity.Issuer, identity.Subject, user.Status, now, user.Email, now); err != nil {
			return domain.User{}, translateConstraintError(err)
		}
	} else if err != nil {
		return domain.User{}, fmt.Errorf("resolve invited identity: %w", err)
	} else {
		user.IdentityIssuer, user.IdentitySubject, user.Status = identity.Issuer, identity.Subject, domain.UserStatus(userStatus)
		if user.Status != domain.UserActive {
			return domain.User{}, domain.ErrInvalidInvitation
		}
		verifiedAt := now
		user.Email, user.EmailVerifiedAt = strings.TrimSpace(identity.Email), &verifiedAt
		if _, err := tx.Exec(ctx, `UPDATE users SET email=$2, email_verified_at=$3 WHERE id=$1`, user.ID, user.Email, verifiedAt); err != nil {
			return domain.User{}, translateConstraintError(err)
		}
	}
	user.IdentityIssuer, user.IdentitySubject = identity.Issuer, identity.Subject
	var existingMembership string
	err = tx.QueryRow(ctx, `SELECT id FROM organization_memberships WHERE organization_id=$1 AND user_id=$2`, organizationID, user.ID).Scan(&existingMembership)
	if err == nil {
		return domain.User{}, domain.ErrInvalidInvitation
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, fmt.Errorf("check existing invitation membership: %w", err)
	}
	membershipID, err := newID("orgm")
	if err != nil {
		return domain.User{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO organization_memberships(id, organization_id, user_id, role, status, created_at) VALUES ($1,$2,$3,$4,$5,$6)`,
		membershipID, organizationID, user.ID, invitation.OrganizationRole, domain.MembershipActive, now); err != nil {
		return domain.User{}, translateConstraintError(err)
	}
	if invitation.TeamID != nil && invitation.TeamRole != nil {
		teamMembershipID, idErr := newID("mem")
		if idErr != nil {
			return domain.User{}, idErr
		}
		if _, err := tx.Exec(ctx, `INSERT INTO team_memberships(id, organization_id, team_id, user_id, role, status, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			teamMembershipID, organizationID, *invitation.TeamID, user.ID, *invitation.TeamRole, domain.MembershipActive, now); err != nil {
			return domain.User{}, translateConstraintError(err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE invitations SET accepted_at=$2, accepted_by=$3 WHERE id=$1`, invitation.ID, now, user.ID); err != nil {
		return domain.User{}, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, user.ID, "invitation.accept", "invitation", string(invitation.ID), now); err != nil {
		return domain.User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.User{}, translateConstraintError(err)
	}
	return user, nil
}

type invitationScanner interface {
	Scan(...any) error
}

func scanInvitation(row invitationScanner) (domain.Invitation, error) {
	var invitation domain.Invitation
	var organizationRole string
	err := row.Scan(&invitation.ID, &invitation.OrganizationID, &invitation.Email, &organizationRole, &invitation.TeamID,
		&invitation.TeamRole, &invitation.CreatedBy, &invitation.CreatedAt, &invitation.ExpiresAt, &invitation.AcceptedAt,
		&invitation.AcceptedBy, &invitation.RevokedAt)
	invitation.OrganizationRole = domain.OrganizationRole(organizationRole)
	return invitation, err
}

func validVerifiedEmail(email string) bool {
	trimmed := strings.TrimSpace(email)
	address, err := mail.ParseAddress(trimmed)
	return err == nil && address.Address == trimmed && len(trimmed) <= 320
}

func validInvitationToken(token string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil && len(decoded) == 32
}
