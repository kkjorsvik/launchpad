package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

type UserManagement interface {
	ListUsers(context.Context, domain.UserID, domain.OrganizationID) ([]domain.OrganizationUser, error)
	ProvisionUser(context.Context, domain.UserID, domain.OrganizationID, string, string, domain.OrganizationRole) (domain.User, error)
	SetOrganizationMembership(context.Context, domain.UserID, domain.OrganizationID, domain.UserID, domain.OrganizationRole, domain.MembershipStatus) error
	SetUserStatus(context.Context, domain.UserID, domain.OrganizationID, domain.UserID, domain.UserStatus) error
	ListTeams(context.Context, domain.UserID, domain.OrganizationID) ([]domain.Team, error)
	CreateTeam(context.Context, domain.UserID, domain.OrganizationID, string, string) (domain.Team, error)
	ListTeamUsers(context.Context, domain.UserID, domain.OrganizationID, domain.TeamID) ([]domain.TeamUser, error)
	SetTeamMembership(context.Context, domain.UserID, domain.OrganizationID, domain.TeamID, domain.UserID, domain.TeamRole, domain.MembershipStatus) error
	ListProjects(context.Context, domain.UserID, domain.OrganizationID) ([]domain.Project, error)
	CreateProject(context.Context, domain.UserID, domain.OrganizationID, string, string) (domain.Project, error)
	CreateService(context.Context, domain.UserID, domain.OrganizationID, domain.TeamID, *domain.ProjectID, []domain.EnvironmentID, string, string) (domain.Service, error)
	ListServiceReleases(context.Context, domain.OrganizationID, domain.ServiceID) ([]domain.Release, error)
	CreateRelease(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, string, []domain.ReleaseSourceRegistration, string) (domain.Release, error)
	ListDeploymentRequests(context.Context, domain.OrganizationID, domain.ServiceID) ([]domain.DeploymentRequestSummary, error)
	CreateDeploymentRequest(context.Context, domain.UserID, domain.OrganizationID, domain.ServiceID, domain.EnvironmentID, domain.ReleaseID, string) (domain.DeploymentRequest, bool, error)
	CreateApproval(context.Context, domain.UserID, domain.OrganizationID, domain.DeploymentRequestID, domain.ApprovalDecision) (domain.Approval, error)
	ListEnvironments(context.Context, domain.UserID, domain.OrganizationID) ([]domain.Environment, error)
	CreateEnvironment(context.Context, domain.UserID, domain.OrganizationID, string, string, domain.DeploymentApprovalPolicy) (domain.Environment, error)
	ListEnvironmentGrants(context.Context, domain.UserID, domain.OrganizationID, domain.EnvironmentID) ([]domain.EnvironmentGrant, error)
	CreateEnvironmentGrant(context.Context, domain.UserID, domain.OrganizationID, domain.EnvironmentID, domain.GrantPrincipal, domain.Capability) (domain.EnvironmentGrant, error)
	RevokeEnvironmentGrant(context.Context, domain.UserID, domain.OrganizationID, domain.EnvironmentID, domain.EnvironmentGrantID) error
}

var _ UserManagement = (*Store)(nil)

// BootstrapOrganization creates the one organization and first administrator.
// It is intended for the separate, explicit local bootstrap command only.
func (store *Store) BootstrapOrganization(ctx context.Context, organizationID domain.OrganizationID, organizationSlug, organizationName, issuer, subject string) (domain.User, error) {
	organizationSlug, organizationName = strings.TrimSpace(organizationSlug), strings.TrimSpace(organizationName)
	if organizationID == "" || !validSlug(organizationSlug) || organizationName == "" || strings.TrimSpace(issuer) == "" || strings.TrimSpace(subject) == "" {
		return domain.User{}, errors.New("organization ID, valid slug and name, identity issuer, and subject are required")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.User{}, fmt.Errorf("begin initial organization setup: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('launchpad-platform-bootstrap'))`); err != nil {
		return domain.User{}, fmt.Errorf("lock initial organization setup: %w", err)
	}
	var organizationCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM organizations`).Scan(&organizationCount); err != nil {
		return domain.User{}, fmt.Errorf("check initial organization setup: %w", err)
	}
	if organizationCount != 0 {
		return domain.User{}, domain.ErrConflict
	}
	now := time.Now().UTC()
	userID, err := newID("usr")
	if err != nil {
		return domain.User{}, err
	}
	membershipID, err := newID("orgm")
	if err != nil {
		return domain.User{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO organizations(id, slug, name, status, created_at) VALUES ($1,$2,$3,$4,$5)`, organizationID, organizationSlug, organizationName, domain.OrganizationActive, now); err != nil {
		return domain.User{}, translateConstraintError(err)
	}
	user := domain.User{ID: domain.UserID(userID), IdentityIssuer: issuer, IdentitySubject: subject, Status: domain.UserActive, CreatedAt: now}
	if _, err := tx.Exec(ctx, `INSERT INTO users(id, identity_issuer, identity_subject, status, created_at) VALUES ($1,$2,$3,$4,$5)`, user.ID, issuer, subject, user.Status, now); err != nil {
		return domain.User{}, translateConstraintError(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO organization_memberships(id, organization_id, user_id, role, status, created_at) VALUES ($1,$2,$3,$4,$5,$6)`, membershipID, organizationID, user.ID, domain.OrganizationAdmin, domain.MembershipActive, now); err != nil {
		return domain.User{}, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, user.ID, "organization.bootstrap", "organization", string(organizationID), now); err != nil {
		return domain.User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.User{}, translateConstraintError(err)
	}
	return user, nil
}

func (store *Store) ListUsers(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID) ([]domain.OrganizationUser, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin organization user listing: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, false); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT u.id, u.identity_issuer, u.identity_subject, u.status, u.created_at, COALESCE(u.email, ''), u.email_verified_at,
		m.id, m.organization_id, m.user_id, m.role, m.status, m.created_at
		FROM users u JOIN organization_memberships m ON m.user_id=u.id
		WHERE m.organization_id=$1 ORDER BY u.id`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("list organization users: %w", err)
	}
	defer rows.Close()
	users := make([]domain.OrganizationUser, 0)
	for rows.Next() {
		var item domain.OrganizationUser
		var userStatus, role, membershipStatus string
		if err := rows.Scan(&item.User.ID, &item.User.IdentityIssuer, &item.User.IdentitySubject, &userStatus, &item.User.CreatedAt, &item.User.Email, &item.User.EmailVerifiedAt,
			&item.Membership.ID, &item.Membership.OrganizationID, &item.Membership.UserID, &role, &membershipStatus, &item.Membership.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan organization user: %w", err)
		}
		item.User.Status = domain.UserStatus(userStatus)
		item.Membership.Role, item.Membership.Status = domain.OrganizationRole(role), domain.MembershipStatus(membershipStatus)
		users = append(users, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read organization users: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish organization user listing: %w", err)
	}
	return users, nil
}

func (store *Store) ProvisionUser(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, issuer, subject string, role domain.OrganizationRole) (domain.User, error) {
	if strings.TrimSpace(issuer) == "" || strings.TrimSpace(subject) == "" || !validOrganizationRole(role) {
		return domain.User{}, errors.New("valid identity issuer, subject, and organization role are required")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.User{}, fmt.Errorf("begin user provisioning: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, true); err != nil {
		return domain.User{}, err
	}
	now := time.Now().UTC()
	var user domain.User
	var status string
	err = tx.QueryRow(ctx, `SELECT id, status, created_at, email, email_verified_at FROM users WHERE identity_issuer=$1 AND identity_subject=$2 FOR UPDATE`, issuer, subject).
		Scan(&user.ID, &status, &user.CreatedAt, &user.Email, &user.EmailVerifiedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		id, idErr := newID("usr")
		if idErr != nil {
			return domain.User{}, idErr
		}
		user.ID, user.IdentityIssuer, user.IdentitySubject, user.Status, user.CreatedAt = domain.UserID(id), issuer, subject, domain.UserActive, now
		_, err = tx.Exec(ctx, `INSERT INTO users(id, identity_issuer, identity_subject, status, created_at) VALUES ($1,$2,$3,$4,$5)`, user.ID, issuer, subject, user.Status, now)
		if err != nil {
			return domain.User{}, translateConstraintError(err)
		}
	} else if err != nil {
		return domain.User{}, fmt.Errorf("look up provisioned identity: %w", err)
	} else {
		user.IdentityIssuer, user.IdentitySubject, user.Status = issuer, subject, domain.UserStatus(status)
		if user.Status != domain.UserActive {
			return domain.User{}, domain.ErrConflict
		}
	}
	var existingMembership string
	err = tx.QueryRow(ctx, `SELECT id FROM organization_memberships WHERE organization_id=$1 AND user_id=$2`, organizationID, user.ID).Scan(&existingMembership)
	if err == nil {
		return domain.User{}, domain.ErrConflict
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, fmt.Errorf("check existing organization membership: %w", err)
	}
	membershipID, err := newID("orgm")
	if err != nil {
		return domain.User{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO organization_memberships(id, organization_id, user_id, role, status, created_at) VALUES ($1,$2,$3,$4,$5,$6)`, membershipID, organizationID, user.ID, role, domain.MembershipActive, now); err != nil {
		return domain.User{}, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "user.provision", "user", string(user.ID), now); err != nil {
		return domain.User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.User{}, translateConstraintError(err)
	}
	return user, nil
}

func (store *Store) SetOrganizationMembership(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, targetID domain.UserID, role domain.OrganizationRole, status domain.MembershipStatus) error {
	if !validOrganizationRole(role) || !validMembershipStatus(status) {
		return errors.New("invalid organization role or membership status")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return fmt.Errorf("begin organization membership change: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, true); err != nil {
		return err
	}
	var oldRole, oldStatus string
	err = tx.QueryRow(ctx, `SELECT role, status FROM organization_memberships WHERE organization_id=$1 AND user_id=$2 FOR UPDATE`, organizationID, targetID).Scan(&oldRole, &oldStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load target organization membership: %w", err)
	}
	if oldRole == string(domain.OrganizationAdmin) && oldStatus == string(domain.MembershipActive) &&
		(role != domain.OrganizationAdmin || status != domain.MembershipActive) {
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM organization_memberships m JOIN users u ON u.id=m.user_id WHERE m.organization_id=$1 AND m.role='admin' AND m.status='active' AND u.status='active'`, organizationID).Scan(&count); err != nil {
			return fmt.Errorf("count active administrators: %w", err)
		}
		if count <= 1 {
			return domain.ErrLastAdmin
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE organization_memberships SET role=$3, status=$4 WHERE organization_id=$1 AND user_id=$2`, organizationID, targetID, role, status); err != nil {
		return translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "organization.membership.update", "user", string(targetID), time.Now().UTC()); err != nil {
		return err
	}
	return translateConstraintError(tx.Commit(ctx))
}

func (store *Store) SetUserStatus(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, targetID domain.UserID, status domain.UserStatus) error {
	if status != domain.UserActive && status != domain.UserSuspended && status != domain.UserDeactivated {
		return errors.New("invalid user status")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return fmt.Errorf("begin user status change: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, true); err != nil {
		return err
	}
	var lockedUserID string
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, targetID).Scan(&lockedUserID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("lock target user: %w", err)
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM organization_memberships WHERE organization_id=$1 AND user_id=$2)`, organizationID, targetID).Scan(&exists); err != nil {
		return fmt.Errorf("check target organization membership: %w", err)
	}
	if !exists {
		return domain.ErrNotFound
	}
	var oldStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM users WHERE id=$1`, targetID).Scan(&oldStatus); err != nil {
		return fmt.Errorf("load target user status: %w", err)
	}
	if oldStatus == string(domain.UserActive) && status != domain.UserActive {
		var remains int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM organization_memberships WHERE organization_id=$1 AND user_id=$2 AND role='admin' AND status='active'`, organizationID, targetID).Scan(&remains); err != nil {
			return fmt.Errorf("check target administrator role: %w", err)
		}
		if remains > 0 {
			var count int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM organization_memberships m JOIN users u ON u.id=m.user_id WHERE m.organization_id=$1 AND m.role='admin' AND m.status='active' AND u.status='active'`, organizationID).Scan(&count); err != nil {
				return fmt.Errorf("count active administrators: %w", err)
			}
			if count <= 1 {
				return domain.ErrLastAdmin
			}
		}
		var lastOwner bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM team_memberships mine
			JOIN teams t ON t.id=mine.team_id
			WHERE t.organization_id=$1 AND mine.user_id=$2 AND mine.role='owner' AND mine.status='active'
			AND (SELECT count(*) FROM team_memberships owners
				JOIN users owner_user ON owner_user.id=owners.user_id AND owner_user.status='active'
				JOIN organization_memberships owner_org ON owner_org.organization_id=t.organization_id AND owner_org.user_id=owners.user_id AND owner_org.status='active'
				WHERE owners.team_id=mine.team_id AND owners.role='owner' AND owners.status='active') <= 1
		)`, organizationID, targetID).Scan(&lastOwner); err != nil {
			return fmt.Errorf("check target team owner role: %w", err)
		}
		if lastOwner {
			return domain.ErrLastTeamOwner
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET status=$2 WHERE id=$1`, targetID, status); err != nil {
		return translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "user.status.update", "user", string(targetID), time.Now().UTC()); err != nil {
		return err
	}
	return translateConstraintError(tx.Commit(ctx))
}

func (store *Store) ListTeams(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID) ([]domain.Team, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin team listing: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var userStatus, membershipStatus, role string
	err = tx.QueryRow(ctx, `SELECT u.status, m.status, m.role FROM users u JOIN organization_memberships m ON m.user_id=u.id WHERE u.id=$1 AND m.organization_id=$2`, actorID, organizationID).Scan(&userStatus, &membershipStatus, &role)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (userStatus != string(domain.UserActive) || membershipStatus != string(domain.MembershipActive))) {
		return nil, domain.ErrAccessDenied
	}
	if err != nil {
		return nil, fmt.Errorf("authorize team listing: %w", err)
	}
	query := `SELECT id, organization_id, slug, name, created_at FROM teams WHERE organization_id=$1`
	if role != string(domain.OrganizationAdmin) {
		query += ` AND id IN (SELECT team_id FROM team_memberships WHERE user_id=$2 AND status='active')`
	}
	query += ` ORDER BY slug`
	var rows pgx.Rows
	if role == string(domain.OrganizationAdmin) {
		rows, err = tx.Query(ctx, query, organizationID)
	} else {
		rows, err = tx.Query(ctx, query, organizationID, actorID)
	}
	if err != nil {
		return nil, fmt.Errorf("list teams: %w", err)
	}
	defer rows.Close()
	teams := make([]domain.Team, 0)
	for rows.Next() {
		var item domain.Team
		if err := rows.Scan(&item.ID, &item.OrganizationID, &item.Slug, &item.Name, &item.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan team: %w", err)
		}
		teams = append(teams, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read teams: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish team listing: %w", err)
	}
	return teams, nil
}

func (store *Store) CreateTeam(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, slug, name string) (domain.Team, error) {
	slug, name = strings.TrimSpace(slug), strings.TrimSpace(name)
	if !validSlug(slug) || name == "" {
		return domain.Team{}, errors.New("team slug and name are invalid")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.Team{}, fmt.Errorf("begin team creation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, true); err != nil {
		return domain.Team{}, err
	}
	id, err := newID("team")
	if err != nil {
		return domain.Team{}, err
	}
	team := domain.Team{ID: domain.TeamID(id), OrganizationID: organizationID, Slug: slug, Name: name, CreatedAt: time.Now().UTC()}
	if _, err := tx.Exec(ctx, `INSERT INTO teams(id, organization_id, slug, name, created_at) VALUES ($1,$2,$3,$4,$5)`, team.ID, organizationID, slug, name, team.CreatedAt); err != nil {
		return domain.Team{}, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "team.create", "team", string(team.ID), team.CreatedAt); err != nil {
		return domain.Team{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Team{}, translateConstraintError(err)
	}
	return team, nil
}

func (store *Store) ListTeamUsers(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, teamID domain.TeamID) ([]domain.TeamUser, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin team member listing: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireTeamManager(ctx, tx, actorID, organizationID, teamID, false); err != nil {
		return nil, err
	}
	var teamExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM teams WHERE id=$1 AND organization_id=$2)`, teamID, organizationID).Scan(&teamExists); err != nil {
		return nil, fmt.Errorf("check team membership listing scope: %w", err)
	}
	if !teamExists {
		return nil, domain.ErrNotFound
	}
	rows, err := tx.Query(ctx, `SELECT u.id, u.identity_issuer, u.identity_subject, u.status, u.created_at, COALESCE(u.email, ''), u.email_verified_at,
		m.id, m.team_id, m.user_id, m.role, m.status, m.created_at
		FROM team_memberships m JOIN teams t ON t.id=m.team_id JOIN users u ON u.id=m.user_id
		WHERE t.organization_id=$1 AND m.team_id=$2 ORDER BY u.id`, organizationID, teamID)
	if err != nil {
		return nil, fmt.Errorf("list team members: %w", err)
	}
	defer rows.Close()
	users := make([]domain.TeamUser, 0)
	for rows.Next() {
		var item domain.TeamUser
		var userStatus, role, membershipStatus string
		if err := rows.Scan(&item.User.ID, &item.User.IdentityIssuer, &item.User.IdentitySubject, &userStatus, &item.User.CreatedAt, &item.User.Email, &item.User.EmailVerifiedAt,
			&item.Membership.ID, &item.Membership.TeamID, &item.Membership.UserID, &role, &membershipStatus, &item.Membership.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan team member: %w", err)
		}
		item.User.Status = domain.UserStatus(userStatus)
		item.Membership.Role, item.Membership.Status = domain.TeamRole(role), domain.MembershipStatus(membershipStatus)
		users = append(users, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read team members: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish team member listing: %w", err)
	}
	return users, nil
}

func (store *Store) SetTeamMembership(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, teamID domain.TeamID, targetID domain.UserID, role domain.TeamRole, status domain.MembershipStatus) error {
	if !validTeamRole(role) || !validMembershipStatus(status) {
		return errors.New("invalid team role or membership status")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return fmt.Errorf("begin team membership change: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireTeamManager(ctx, tx, actorID, organizationID, teamID, true); err != nil {
		return err
	}
	var targetMember bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM organization_memberships WHERE organization_id=$1 AND user_id=$2 AND status='active')`, organizationID, targetID).Scan(&targetMember); err != nil {
		return fmt.Errorf("check target organization membership: %w", err)
	}
	if !targetMember {
		return domain.ErrNotFound
	}
	var oldRole, oldStatus string
	err = tx.QueryRow(ctx, `SELECT role, status FROM team_memberships WHERE team_id=$1 AND user_id=$2 FOR UPDATE`, teamID, targetID).Scan(&oldRole, &oldStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		oldRole, oldStatus = "", ""
	} else if err != nil {
		return fmt.Errorf("load target team membership: %w", err)
	}
	if oldRole == string(domain.TeamOwner) && oldStatus == string(domain.MembershipActive) &&
		(role != domain.TeamOwner || status != domain.MembershipActive) {
		var owners int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM team_memberships m JOIN users u ON u.id=m.user_id AND u.status='active'
			JOIN organization_memberships o ON o.organization_id=$2 AND o.user_id=m.user_id AND o.status='active'
			WHERE m.team_id=$1 AND m.role='owner' AND m.status='active'`, teamID, organizationID).Scan(&owners); err != nil {
			return fmt.Errorf("count active team owners: %w", err)
		}
		if owners <= 1 {
			return domain.ErrLastTeamOwner
		}
	}
	if oldRole == "" {
		id, idErr := newID("mem")
		if idErr != nil {
			return idErr
		}
		_, err = tx.Exec(ctx, `INSERT INTO team_memberships(id, organization_id, team_id, user_id, role, status, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, organizationID, teamID, targetID, role, status, time.Now().UTC())
	} else {
		_, err = tx.Exec(ctx, `UPDATE team_memberships SET role=$3, status=$4 WHERE team_id=$1 AND user_id=$2`, teamID, targetID, role, status)
	}
	if err != nil {
		return translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "team.membership.update", "user", string(targetID), time.Now().UTC()); err != nil {
		return err
	}
	return translateConstraintError(tx.Commit(ctx))
}

func (store *Store) ListEnvironmentGrants(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, environmentID domain.EnvironmentID) ([]domain.EnvironmentGrant, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin environment grant listing: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, false); err != nil {
		return nil, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id=$1 AND organization_id=$2)`, environmentID, organizationID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("check grant listing scope: %w", err)
	}
	if !exists {
		return nil, domain.ErrNotFound
	}
	rows, err := tx.Query(ctx, `SELECT id, organization_id, environment_id, user_id, team_id, capability, granted_by, granted_at, revoked_at
		FROM environment_grants WHERE organization_id=$1 AND environment_id=$2 ORDER BY granted_at DESC, id`, organizationID, environmentID)
	if err != nil {
		return nil, fmt.Errorf("list environment grants: %w", err)
	}
	defer rows.Close()
	grants := make([]domain.EnvironmentGrant, 0)
	for rows.Next() {
		var item domain.EnvironmentGrant
		var userID, teamID *string
		var capability string
		if err := rows.Scan(&item.ID, &item.OrganizationID, &item.EnvironmentID, &userID, &teamID, &capability, &item.GrantedBy, &item.GrantedAt, &item.RevokedAt); err != nil {
			return nil, fmt.Errorf("scan environment grant: %w", err)
		}
		item.Capability = domain.Capability(capability)
		if userID != nil {
			item.Principal = domain.GrantPrincipal{Kind: domain.GrantPrincipalUser, UserID: domain.UserID(*userID)}
		} else if teamID != nil {
			item.Principal = domain.GrantPrincipal{Kind: domain.GrantPrincipalTeam, TeamID: domain.TeamID(*teamID)}
		}
		grants = append(grants, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read environment grants: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish environment grant listing: %w", err)
	}
	return grants, nil
}

func (store *Store) CreateEnvironmentGrant(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, environmentID domain.EnvironmentID, principal domain.GrantPrincipal, capability domain.Capability) (domain.EnvironmentGrant, error) {
	if principal.Validate() != nil || !validEnvironmentCapability(capability) {
		return domain.EnvironmentGrant{}, errors.New("valid environment grant principal and capability are required")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.EnvironmentGrant{}, fmt.Errorf("begin environment grant: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, true); err != nil {
		return domain.EnvironmentGrant{}, err
	}
	var environmentIDFound string
	if err := tx.QueryRow(ctx, `SELECT id FROM environments WHERE id=$1 AND organization_id=$2 FOR UPDATE`, environmentID, organizationID).Scan(&environmentIDFound); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.EnvironmentGrant{}, domain.ErrNotFound
		}
		return domain.EnvironmentGrant{}, fmt.Errorf("load grant environment: %w", err)
	}
	var userID, teamID any
	switch principal.Kind {
	case domain.GrantPrincipalUser:
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users u JOIN organization_memberships m ON m.user_id=u.id
			WHERE u.id=$1 AND u.status='active' AND m.organization_id=$2 AND m.status='active')`, principal.UserID, organizationID).Scan(&active); err != nil {
			return domain.EnvironmentGrant{}, fmt.Errorf("check grant user: %w", err)
		}
		if !active {
			return domain.EnvironmentGrant{}, domain.ErrNotFound
		}
		userID = principal.UserID
	case domain.GrantPrincipalTeam:
		var teamFound string
		if err := tx.QueryRow(ctx, `SELECT id FROM teams WHERE id=$1 AND organization_id=$2`, principal.TeamID, organizationID).Scan(&teamFound); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.EnvironmentGrant{}, domain.ErrNotFound
			}
			return domain.EnvironmentGrant{}, fmt.Errorf("load grant team: %w", err)
		}
		teamID = principal.TeamID
	default:
		return domain.EnvironmentGrant{}, errors.New("unsupported grant principal")
	}
	id, err := newID("grant")
	if err != nil {
		return domain.EnvironmentGrant{}, err
	}
	now := time.Now().UTC()
	grant := domain.EnvironmentGrant{ID: domain.EnvironmentGrantID(id), OrganizationID: organizationID,
		EnvironmentID: environmentID, Principal: principal, Capability: capability, GrantedBy: actorID, GrantedAt: now}
	if err := grant.Validate(); err != nil {
		return domain.EnvironmentGrant{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO environment_grants(id, organization_id, environment_id, user_id, team_id, capability, granted_by, granted_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, grant.ID, organizationID, environmentID, userID, teamID, capability, actorID, now); err != nil {
		return domain.EnvironmentGrant{}, translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "environment.grant.create", "environment", string(environmentID), now); err != nil {
		return domain.EnvironmentGrant{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.EnvironmentGrant{}, translateConstraintError(err)
	}
	return grant, nil
}

func (store *Store) RevokeEnvironmentGrant(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, environmentID domain.EnvironmentID, grantID domain.EnvironmentGrantID) error {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return fmt.Errorf("begin environment grant revocation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireOrganizationAdmin(ctx, tx, actorID, organizationID, true); err != nil {
		return err
	}
	var revokedAt *time.Time
	err = tx.QueryRow(ctx, `SELECT revoked_at FROM environment_grants WHERE id=$1 AND organization_id=$2 AND environment_id=$3 FOR UPDATE`, grantID, organizationID, environmentID).Scan(&revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load environment grant: %w", err)
	}
	if revokedAt != nil {
		return tx.Commit(ctx)
	}
	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `UPDATE environment_grants SET revoked_at=$2 WHERE id=$1`, grantID, now); err != nil {
		return translateConstraintError(err)
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "environment.grant.revoke", "environment", string(environmentID), now); err != nil {
		return err
	}
	return translateConstraintError(tx.Commit(ctx))
}

func requireOrganizationAdmin(ctx context.Context, tx pgx.Tx, actorID domain.UserID, organizationID domain.OrganizationID, lock bool) error {
	var status, membershipStatus, role string
	query := `SELECT u.status, m.status, m.role FROM users u JOIN organization_memberships m ON m.user_id=u.id WHERE u.id=$1 AND m.organization_id=$2`
	if lock {
		var lockedOrg string
		if err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE id=$1 FOR UPDATE`, organizationID).Scan(&lockedOrg); err != nil {
			return fmt.Errorf("lock organization: %w", err)
		}
		query += ` FOR UPDATE OF m`
	}
	err := tx.QueryRow(ctx, query, actorID, organizationID).Scan(&status, &membershipStatus, &role)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (status != string(domain.UserActive) || membershipStatus != string(domain.MembershipActive) || role != string(domain.OrganizationAdmin))) {
		return domain.ErrAccessDenied
	}
	if err != nil {
		return fmt.Errorf("authorize organization administrator: %w", err)
	}
	return nil
}

func requireTeamManager(ctx context.Context, tx pgx.Tx, actorID domain.UserID, organizationID domain.OrganizationID, teamID domain.TeamID, lock bool) error {
	if lock {
		var lockedOrg string
		if err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE id=$1 FOR UPDATE`, organizationID).Scan(&lockedOrg); err != nil {
			return fmt.Errorf("lock organization: %w", err)
		}
		var lockedTeam string
		if err := tx.QueryRow(ctx, `SELECT id FROM teams WHERE id=$1 AND organization_id=$2 FOR UPDATE`, teamID, organizationID).Scan(&lockedTeam); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrNotFound
			}
			return fmt.Errorf("lock team: %w", err)
		}
	}
	var userStatus, orgStatus, orgRole string
	err := tx.QueryRow(ctx, `SELECT u.status, m.status, m.role FROM users u JOIN organization_memberships m ON m.user_id=u.id WHERE u.id=$1 AND m.organization_id=$2`, actorID, organizationID).Scan(&userStatus, &orgStatus, &orgRole)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (userStatus != string(domain.UserActive) || orgStatus != string(domain.MembershipActive))) {
		return domain.ErrAccessDenied
	}
	if err != nil {
		return fmt.Errorf("load team manager organization membership: %w", err)
	}
	if orgRole == string(domain.OrganizationAdmin) {
		return nil
	}
	var role, memberStatus string
	err = tx.QueryRow(ctx, `SELECT role, status FROM team_memberships WHERE team_id=$1 AND user_id=$2`, teamID, actorID).Scan(&role, &memberStatus)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (role != string(domain.TeamOwner) || memberStatus != string(domain.MembershipActive))) {
		return domain.ErrAccessDenied
	}
	if err != nil {
		return fmt.Errorf("load team manager role: %w", err)
	}
	return nil
}

func insertAudit(ctx context.Context, tx pgx.Tx, organizationID domain.OrganizationID, actorID domain.UserID, action, targetKind, targetID string, occurredAt time.Time) error {
	id, err := newID("audit")
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events(id, organization_id, actor_id, action, target_kind, target_id, outcome, occurred_at) VALUES ($1,$2,$3,$4,$5,$6,'succeeded',$7)`, id, organizationID, actorID, action, targetKind, targetID, occurredAt)
	if err != nil {
		return fmt.Errorf("record audit event: %w", err)
	}
	return nil
}

func translateConstraintError(err error) error {
	if err == nil {
		return nil
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		if pgError.Code == "23505" || pgError.Code == "23503" || pgError.Code == "23514" {
			return fmt.Errorf("%w: database constraints rejected the change", domain.ErrConflict)
		}
		if pgError.Code == "40001" || pgError.Code == "40P01" {
			return fmt.Errorf("%w: retry the operation", domain.ErrConflict)
		}
	}
	return err
}

func newID(prefix string) (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("generate %s ID: %w", prefix, err)
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	encoded := hex.EncodeToString(value[:])
	return prefix + "_" + encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:], nil
}

func validOrganizationRole(value domain.OrganizationRole) bool {
	return value == domain.OrganizationAdmin || value == domain.OrganizationMember
}

func validTeamRole(value domain.TeamRole) bool {
	return value == domain.TeamOwner || value == domain.TeamDeveloper || value == domain.TeamViewer
}

func validMembershipStatus(value domain.MembershipStatus) bool {
	return value == domain.MembershipActive || value == domain.MembershipSuspended
}

func validEnvironmentCapability(value domain.Capability) bool {
	return value == domain.CapabilityRequestDeployment || value == domain.CapabilityApproveDeployment ||
		value == domain.CapabilityReadLogs || value == domain.CapabilityUseSecrets
}

func validSlug(value string) bool {
	if len(value) == 0 || len(value) > 63 {
		return false
	}
	for index, char := range value {
		if char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '-' && index > 0 {
			continue
		}
		return false
	}
	first := value[0]
	if !((first >= 'a' && first <= 'z') || (first >= '0' && first <= '9')) {
		return false
	}
	return value[len(value)-1] != '-'
}
