package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// IdentityResolver maps only a verified issuer/subject pair to an internal
// Launchpad user. Email addresses and provider group claims are not identities.
type IdentityResolver interface {
	ResolveUser(context.Context, string, string) (domain.UserID, error)
}

func (store *Store) ResolveUser(ctx context.Context, issuer, subject string) (domain.UserID, error) {
	var id domain.UserID
	var status domain.UserStatus
	err := store.pool.QueryRow(ctx, `SELECT id, status FROM users WHERE identity_issuer=$1 AND identity_subject=$2`, issuer, subject).Scan(&id, &status)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != domain.UserActive) {
		return "", domain.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("resolve authenticated identity: %w", err)
	}
	return id, nil
}

func (store *Store) LoadAuthorizationContext(ctx context.Context, userID domain.UserID, organizationID domain.OrganizationID) (domain.AuthorizationContext, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return domain.AuthorizationContext{}, fmt.Errorf("begin authorization snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	snapshot, err := loadAuthorizationContextInTx(ctx, tx, userID, organizationID)
	if err != nil {
		return domain.AuthorizationContext{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.AuthorizationContext{}, fmt.Errorf("finish authorization snapshot: %w", err)
	}
	return snapshot, nil
}

// Keep the existing evaluator's authoritative snapshot reusable within a
// resource read transaction, so membership and visibility share one snapshot.
func loadAuthorizationContextInTx(ctx context.Context, tx pgx.Tx, userID domain.UserID, organizationID domain.OrganizationID) (domain.AuthorizationContext, error) {
	snapshot := domain.AuthorizationContext{}
	var userStatus string
	err := tx.QueryRow(ctx, `SELECT id, identity_issuer, identity_subject, status, created_at FROM users WHERE id=$1`, userID).
		Scan(&snapshot.User.ID, &snapshot.User.IdentityIssuer, &snapshot.User.IdentitySubject, &userStatus, &snapshot.User.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.AuthorizationContext{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.AuthorizationContext{}, fmt.Errorf("load authorization user: %w", err)
	}
	snapshot.User.Status = domain.UserStatus(userStatus)
	var organizationStatus string
	err = tx.QueryRow(ctx, `SELECT id, slug, name, status, created_at FROM organizations WHERE id=$1`, organizationID).
		Scan(&snapshot.Organization.ID, &snapshot.Organization.Slug, &snapshot.Organization.Name, &organizationStatus, &snapshot.Organization.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.AuthorizationContext{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.AuthorizationContext{}, fmt.Errorf("load authorization organization: %w", err)
	}
	snapshot.Organization.Status = domain.OrganizationStatus(organizationStatus)
	var orgRole, orgMembershipStatus string
	var orgMembership domain.OrganizationMembership
	err = tx.QueryRow(ctx, `SELECT id, organization_id, user_id, role, status, created_at FROM organization_memberships WHERE organization_id=$1 AND user_id=$2`, organizationID, userID).
		Scan(&orgMembership.ID, &orgMembership.OrganizationID, &orgMembership.UserID, &orgRole, &orgMembershipStatus, &orgMembership.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && orgMembershipStatus != string(domain.MembershipActive)) {
		return domain.AuthorizationContext{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.AuthorizationContext{}, fmt.Errorf("load organization membership: %w", err)
	}
	orgMembership.Role, orgMembership.Status = domain.OrganizationRole(orgRole), domain.MembershipStatus(orgMembershipStatus)
	snapshot.OrganizationMemberships = append(snapshot.OrganizationMemberships, orgMembership)

	rows, err := tx.Query(ctx, `SELECT id, organization_id, slug, name, created_at FROM teams WHERE organization_id=$1 ORDER BY id`, organizationID)
	if err != nil {
		return domain.AuthorizationContext{}, fmt.Errorf("load teams: %w", err)
	}
	for rows.Next() {
		var item domain.Team
		if err := rows.Scan(&item.ID, &item.OrganizationID, &item.Slug, &item.Name, &item.CreatedAt); err != nil {
			rows.Close()
			return domain.AuthorizationContext{}, fmt.Errorf("scan team: %w", err)
		}
		snapshot.Teams = append(snapshot.Teams, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return domain.AuthorizationContext{}, fmt.Errorf("read teams: %w", err)
	}
	rows.Close()

	rows, err = tx.Query(ctx, `SELECT tm.id, tm.team_id, tm.user_id, tm.role, tm.status, tm.created_at
		FROM team_memberships tm JOIN teams t ON t.id=tm.team_id
		WHERE t.organization_id=$1 AND tm.user_id=$2 ORDER BY tm.team_id`, organizationID, userID)
	if err != nil {
		return domain.AuthorizationContext{}, fmt.Errorf("load team memberships: %w", err)
	}
	for rows.Next() {
		var item domain.Membership
		var role, status string
		if err := rows.Scan(&item.ID, &item.TeamID, &item.UserID, &role, &status, &item.CreatedAt); err != nil {
			rows.Close()
			return domain.AuthorizationContext{}, fmt.Errorf("scan team membership: %w", err)
		}
		item.Role, item.Status = domain.TeamRole(role), domain.MembershipStatus(status)
		snapshot.TeamMemberships = append(snapshot.TeamMemberships, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return domain.AuthorizationContext{}, fmt.Errorf("read team memberships: %w", err)
	}
	rows.Close()

	rows, err = tx.Query(ctx, `SELECT id, organization_id, owning_team_id, project_id, slug, name, created_at, revision FROM services WHERE organization_id=$1 ORDER BY id`, organizationID)
	if err != nil {
		return domain.AuthorizationContext{}, fmt.Errorf("load services: %w", err)
	}
	for rows.Next() {
		var item domain.Service
		var projectID *string
		if err := rows.Scan(&item.ID, &item.OrganizationID, &item.OwningTeamID, &projectID, &item.Slug, &item.Name, &item.CreatedAt, &item.Revision); err != nil {
			rows.Close()
			return domain.AuthorizationContext{}, fmt.Errorf("scan service: %w", err)
		}
		if projectID != nil {
			id := domain.ProjectID(*projectID)
			item.ProjectID = &id
		}
		snapshot.Services = append(snapshot.Services, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return domain.AuthorizationContext{}, fmt.Errorf("read services: %w", err)
	}
	rows.Close()

	rows, err = tx.Query(ctx, `SELECT id, organization_id, slug, name, approval_policy, created_at FROM environments WHERE organization_id=$1 ORDER BY id`, organizationID)
	if err != nil {
		return domain.AuthorizationContext{}, fmt.Errorf("load environments: %w", err)
	}
	for rows.Next() {
		var item domain.Environment
		var policy string
		if err := rows.Scan(&item.ID, &item.OrganizationID, &item.Slug, &item.Name, &policy, &item.CreatedAt); err != nil {
			rows.Close()
			return domain.AuthorizationContext{}, fmt.Errorf("scan environment: %w", err)
		}
		item.ApprovalPolicy = domain.DeploymentApprovalPolicy(policy)
		snapshot.Environments = append(snapshot.Environments, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return domain.AuthorizationContext{}, fmt.Errorf("read environments: %w", err)
	}
	rows.Close()

	rows, err = tx.Query(ctx, `SELECT id, service_id, environment_id, created_at FROM service_environments WHERE organization_id=$1 ORDER BY id`, organizationID)
	if err != nil {
		return domain.AuthorizationContext{}, fmt.Errorf("load service environment bindings: %w", err)
	}
	for rows.Next() {
		var item domain.ServiceEnvironment
		if err := rows.Scan(&item.ID, &item.ServiceID, &item.EnvironmentID, &item.CreatedAt); err != nil {
			rows.Close()
			return domain.AuthorizationContext{}, fmt.Errorf("scan service environment binding: %w", err)
		}
		snapshot.ServiceEnvironments = append(snapshot.ServiceEnvironments, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return domain.AuthorizationContext{}, fmt.Errorf("read service environment bindings: %w", err)
	}
	rows.Close()

	rows, err = tx.Query(ctx, `SELECT id, organization_id, environment_id, user_id, team_id, capability, granted_by, granted_at, revoked_at
		FROM environment_grants WHERE organization_id=$1 ORDER BY id`, organizationID)
	if err != nil {
		return domain.AuthorizationContext{}, fmt.Errorf("load environment grants: %w", err)
	}
	for rows.Next() {
		var item domain.EnvironmentGrant
		var userID, teamID *string
		var capability string
		if err := rows.Scan(&item.ID, &item.OrganizationID, &item.EnvironmentID, &userID, &teamID, &capability, &item.GrantedBy, &item.GrantedAt, &item.RevokedAt); err != nil {
			rows.Close()
			return domain.AuthorizationContext{}, fmt.Errorf("scan environment grant: %w", err)
		}
		item.Capability = domain.Capability(capability)
		if userID != nil {
			item.Principal = domain.GrantPrincipal{Kind: domain.GrantPrincipalUser, UserID: domain.UserID(*userID)}
		} else if teamID != nil {
			item.Principal = domain.GrantPrincipal{Kind: domain.GrantPrincipalTeam, TeamID: domain.TeamID(*teamID)}
		}
		snapshot.EnvironmentGrants = append(snapshot.EnvironmentGrants, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return domain.AuthorizationContext{}, fmt.Errorf("read environment grants: %w", err)
	}
	rows.Close()
	return snapshot, nil
}

func (store *Store) LoadDeploymentRequest(ctx context.Context, id domain.DeploymentRequestID) (domain.DeploymentRequest, []domain.Approval, error) {
	var request domain.DeploymentRequest
	err := store.pool.QueryRow(ctx, `SELECT id, service_id, environment_id, release_id, requested_by, created_at FROM deployment_requests WHERE id=$1`, id).
		Scan(&request.ID, &request.ServiceID, &request.EnvironmentID, &request.ReleaseID, &request.RequestedBy, &request.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DeploymentRequest{}, nil, domain.ErrNotFound
	}
	if err != nil {
		return domain.DeploymentRequest{}, nil, fmt.Errorf("load deployment request: %w", err)
	}
	rows, err := store.pool.Query(ctx, `SELECT id, request_id, decision, decided_by, decided_at FROM approvals WHERE request_id=$1`, id)
	if err != nil {
		return domain.DeploymentRequest{}, nil, fmt.Errorf("load deployment approvals: %w", err)
	}
	defer rows.Close()
	var approvals []domain.Approval
	for rows.Next() {
		var approval domain.Approval
		var decision string
		if err := rows.Scan(&approval.ID, &approval.RequestID, &decision, &approval.DecidedBy, &approval.DecidedAt); err != nil {
			return domain.DeploymentRequest{}, nil, fmt.Errorf("scan deployment approval: %w", err)
		}
		approval.Decision = domain.ApprovalDecision(decision)
		approvals = append(approvals, approval)
	}
	if err := rows.Err(); err != nil {
		return domain.DeploymentRequest{}, nil, fmt.Errorf("read deployment approvals: %w", err)
	}
	return request, approvals, nil
}

func (store *Store) LoadRelease(ctx context.Context, id domain.ReleaseID) (domain.Release, error) {
	var release domain.Release
	var organizationID domain.OrganizationID
	err := store.pool.QueryRow(ctx, `SELECT id, organization_id, service_id, source_commit, image_digest, COALESCE(created_by,''), created_at, created_by_machine_id, created_by_credential_id FROM releases WHERE id=$1`, id).
		Scan(&release.ID, &organizationID, &release.ServiceID, &release.SourceCommit, &release.ImageDigest, &release.CreatedBy, &release.CreatedAt, &release.CreatedByMachineID, &release.CreatedByCredentialID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Release{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Release{}, fmt.Errorf("load release: %w", err)
	}
	release.Sources, err = loadReleaseSources(ctx, store.pool, organizationID, release.ServiceID, release.ID)
	if err != nil {
		return domain.Release{}, fmt.Errorf("load release sources: %w", err)
	}
	release.Artifacts, err = loadReleaseArtifacts(ctx, store.pool, organizationID, release.ServiceID, release.ID)
	if err != nil {
		return domain.Release{}, err
	}
	return release, nil
}
