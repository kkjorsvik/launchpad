package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/artifacts"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

func (store *Store) CreateService(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, owningTeamID domain.TeamID, projectID *domain.ProjectID, environmentIDs []domain.EnvironmentID, slug, name string) (domain.Service, error) {
	slug, name = strings.TrimSpace(slug), strings.TrimSpace(name)
	if !validSlug(slug) || name == "" || owningTeamID == "" {
		return domain.Service{}, errors.New("service slug, name, and owning team are required")
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return domain.Service{}, fmt.Errorf("begin service registration: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireServiceRegistrar(ctx, tx, actorID, organizationID, owningTeamID); err != nil {
		return domain.Service{}, err
	}
	if projectID != nil {
		var found domain.ProjectID
		if err := tx.QueryRow(ctx, `SELECT id FROM projects WHERE id=$1 AND organization_id=$2`, *projectID, organizationID).Scan(&found); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.Service{}, domain.ErrNotFound
			}
			return domain.Service{}, fmt.Errorf("check service project scope: %w", err)
		}
	}
	seenEnvironments := make(map[domain.EnvironmentID]struct{}, len(environmentIDs))
	for _, environmentID := range environmentIDs {
		if environmentID == "" {
			return domain.Service{}, errors.New("environment IDs must not be empty")
		}
		if _, exists := seenEnvironments[environmentID]; exists {
			return domain.Service{}, errors.New("environment IDs must be unique")
		}
		seenEnvironments[environmentID] = struct{}{}
		var found domain.EnvironmentID
		if err := tx.QueryRow(ctx, `SELECT id FROM environments WHERE id=$1 AND organization_id=$2 FOR KEY SHARE`, environmentID, organizationID).Scan(&found); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.Service{}, domain.ErrNotFound
			}
			return domain.Service{}, fmt.Errorf("check service environment scope: %w", err)
		}
	}
	id, err := newID("svc")
	if err != nil {
		return domain.Service{}, err
	}
	service := domain.Service{ID: domain.ServiceID(id), Revision: 1, OrganizationID: organizationID, OwningTeamID: owningTeamID,
		ProjectID: projectID, Slug: slug, Name: name, CreatedAt: time.Now().UTC()}
	if _, err := tx.Exec(ctx, `INSERT INTO services(id, organization_id, owning_team_id, project_id, slug, name, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, service.ID, organizationID, owningTeamID, projectID, slug, name, service.CreatedAt); err != nil {
		return domain.Service{}, translateConstraintError(err)
	}
	for _, environmentID := range environmentIDs {
		bindingID, err := newID("svcenv")
		if err != nil {
			return domain.Service{}, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO service_environments(id, organization_id, service_id, environment_id, created_at)
			VALUES ($1,$2,$3,$4,$5)`, bindingID, organizationID, service.ID, environmentID, service.CreatedAt); err != nil {
			return domain.Service{}, translateConstraintError(err)
		}
	}
	if err := insertAudit(ctx, tx, organizationID, actorID, "service.create", "service", string(service.ID), service.CreatedAt); err != nil {
		return domain.Service{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Service{}, translateConstraintError(err)
	}
	return service, nil
}

func (store *Store) ListServiceReleases(ctx context.Context, organizationID domain.OrganizationID, serviceID domain.ServiceID) ([]domain.Release, error) {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin service release listing: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var scopedService string
	if err := tx.QueryRow(ctx, `SELECT id FROM services WHERE id=$1 AND organization_id=$2`, serviceID, organizationID).Scan(&scopedService); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("check service release scope: %w", err)
	}
	rows, err := tx.Query(ctx, `SELECT id, service_id, source_commit, image_digest, COALESCE(created_by,''), created_at, created_by_machine_id, created_by_credential_id
		FROM releases WHERE organization_id=$1 AND service_id=$2 ORDER BY created_at DESC, id`, organizationID, serviceID)
	if err != nil {
		return nil, fmt.Errorf("list service releases: %w", err)
	}
	defer rows.Close()
	releases := make([]domain.Release, 0)
	for rows.Next() {
		var release domain.Release
		if err := rows.Scan(&release.ID, &release.ServiceID, &release.SourceCommit, &release.ImageDigest, &release.CreatedBy, &release.CreatedAt, &release.CreatedByMachineID, &release.CreatedByCredentialID); err != nil {
			return nil, fmt.Errorf("scan service release: %w", err)
		}
		releases = append(releases, release)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read service releases: %w", err)
	}
	rows.Close()
	for index := range releases {
		sources, err := loadReleaseSources(ctx, tx, organizationID, serviceID, releases[index].ID)
		if err != nil {
			return nil, fmt.Errorf("load service release sources: %w", err)
		}
		releases[index].Sources = sources
		releases[index].Artifacts, err = loadReleaseArtifacts(ctx, tx, organizationID, serviceID, releases[index].ID)
		if err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("finish service release listing: %w", err)
	}
	return releases, nil
}

func (store *Store) CreateRelease(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, serviceID domain.ServiceID, sourceCommit string, registrations []domain.ReleaseSourceRegistration, imageDigest string) (domain.Release, error) {
	imageDigest = strings.TrimSpace(imageDigest)
	return store.createRelease(ctx, actorID, nil, organizationID, serviceID, sourceCommit, registrations, []domain.ArtifactSpec{artifacts.LegacyImage(imageDigest)}, false)
}

// CreateReleaseWithArtifacts is the internal typed entry point. Legacy HTTP
// clients retain CreateRelease; no request DTO changes are needed.
func (store *Store) CreateReleaseWithArtifacts(ctx context.Context, actorID domain.UserID, organizationID domain.OrganizationID, serviceID domain.ServiceID, sourceCommit string, registrations []domain.ReleaseSourceRegistration, specs []domain.ArtifactSpec) (domain.Release, error) {
	if err := artifacts.Validate(specs); err != nil {
		return domain.Release{}, err
	}
	return store.createRelease(ctx, actorID, nil, organizationID, serviceID, sourceCommit, registrations, specs, true)
}

// CreateMachineRelease shares the immutable release writer with human registration.
func (store *Store) CreateMachineRelease(ctx context.Context, p domain.MachinePrincipal, serviceID domain.ServiceID, sourceCommit string, registrations []domain.ReleaseSourceRegistration, imageDigest string, specs []domain.ArtifactSpec) (domain.Release, error) {
	if len(registrations) > domain.MaxMachineReleaseSources {
		return domain.Release{}, domain.ErrInvalidReleaseSources
	}
	typed := specs != nil
	if typed {
		if imageDigest != "" {
			return domain.Release{}, domain.ErrInvalidReleaseArtifact
		}
		if err := artifacts.Validate(specs); err != nil {
			return domain.Release{}, err
		}
	} else {
		specs = []domain.ArtifactSpec{artifacts.LegacyImage(strings.TrimSpace(imageDigest))}
	}
	for _, registration := range registrations {
		if registration.VerificationState == nil {
			return domain.Release{}, domain.ErrInvalidReleaseSources
		}
	}
	return store.createRelease(ctx, "", &p, p.OrganizationID, serviceID, sourceCommit, registrations, specs, typed)
}

func (store *Store) createRelease(ctx context.Context, actorID domain.UserID, machine *domain.MachinePrincipal, organizationID domain.OrganizationID, serviceID domain.ServiceID, sourceCommit string, registrations []domain.ReleaseSourceRegistration, specs []domain.ArtifactSpec, typed bool) (domain.Release, error) {
	sourceCommit = strings.ToLower(strings.TrimSpace(sourceCommit))
	imageDigest := ""
	if len(specs) == 1 && specs[0].Type == domain.ArtifactOCIImage {
		imageDigest = specs[0].Digest
	}

	for index := range registrations {
		registrations[index].Commit = strings.ToLower(strings.TrimSpace(registrations[index].Commit))
		if registrations[index].ServiceRepositoryID == "" || domain.ValidateReleaseSource(registrations[index].Commit) != nil {
			return domain.Release{}, domain.ErrInvalidReleaseSources
		}
	}
	if (!typed && domain.ValidateImageDigest(imageDigest) != nil) || (len(registrations) == 0 && domain.ValidateReleaseSource(sourceCommit) != nil) ||
		(len(registrations) > 0 && sourceCommit != "") {
		return domain.Release{}, domain.ErrInvalidReleaseArtifact
	}
	isolation := pgx.Serializable
	// Machine writes take the same organization lock as credential lifecycle
	// mutations before reading scope; ReadCommitted obtains a fresh snapshot
	// after a concurrent revocation or configuration change.
	if machine != nil {
		isolation = pgx.ReadCommitted
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: isolation})
	if err != nil {
		return domain.Release{}, fmt.Errorf("begin release registration: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	scope := domain.MachineScope{Capability: domain.MachineCapabilityRegisterRelease, ServiceID: serviceID}
	if machine != nil {
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM organizations WHERE id=$1 FOR UPDATE`, organizationID).Scan(&status); err != nil || status != string(domain.OrganizationActive) {
			return domain.Release{}, domain.ErrAccessDenied
		}
		if err := checkMachinePrincipalAuthorization(ctx, tx, *machine, scope); err != nil {
			return domain.Release{}, domain.ErrAccessDenied
		}
	}
	var owningTeamID domain.TeamID
	if err := tx.QueryRow(ctx, `SELECT owning_team_id FROM services WHERE id=$1 AND organization_id=$2`, serviceID, organizationID).Scan(&owningTeamID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Release{}, domain.ErrNotFound
		}
		return domain.Release{}, fmt.Errorf("load release service owner: %w", err)
	}
	if machine == nil {
		if err := requireServiceRegistrar(ctx, tx, actorID, organizationID, owningTeamID); err != nil {
			return domain.Release{}, err
		}
	}
	links, err := loadServiceRepositorySources(ctx, tx, organizationID, serviceID)
	if err != nil {
		return domain.Release{}, err
	}
	sources := make([]domain.ReleaseSource, 0, len(registrations))
	if len(registrations) == 0 {
		if len(links) != 0 {
			return domain.Release{}, domain.ErrInvalidReleaseSources
		}
	} else {
		if len(registrations) != len(links) {
			return domain.Release{}, domain.ErrInvalidReleaseSources
		}
		byLinkID := make(map[domain.ServiceRepositoryID]string, len(registrations))
		for _, registration := range registrations {
			if _, exists := byLinkID[registration.ServiceRepositoryID]; exists {
				return domain.Release{}, domain.ErrInvalidReleaseSources
			}
			byLinkID[registration.ServiceRepositoryID] = registration.Commit
		}
		for _, source := range links {
			commit, exists := byLinkID[source.ServiceRepositoryID]
			if !exists {
				return domain.Release{}, domain.ErrInvalidReleaseSources
			}
			source.Commit = commit
			sources = append(sources, source)
		}
		for _, registration := range registrations {
			if err := checkSourceVerification(ctx, tx, organizationID, serviceID, registration.ServiceRepositoryID, registration.VerificationState); err != nil {
				return domain.Release{}, err
			}
		}
		sourceCommit = sources[0].Commit
	}
	fingerprint := releaseFingerprint(sourceCommit, sources, imageDigest)
	if imageDigest == "" {
		fingerprint = typedReleaseFingerprint(sourceCommit, sources, specs)
	}
	var existingID domain.ReleaseID
	if err := tx.QueryRow(ctx, `SELECT id FROM releases WHERE organization_id=$1 AND service_id=$2 AND source_fingerprint=$3`, organizationID, serviceID, fingerprint).Scan(&existingID); err == nil {
		return domain.Release{}, domain.ErrConflict
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Release{}, fmt.Errorf("check duplicate release: %w", err)
	}
	if len(sources) == 0 && imageDigest != "" {
		if err := tx.QueryRow(ctx, `SELECT id FROM releases WHERE organization_id=$1 AND service_id=$2 AND source_commit=$3 AND image_digest=$4 AND source_fingerprint IS NULL`,
			organizationID, serviceID, sourceCommit, imageDigest).Scan(&existingID); err == nil {
			return domain.Release{}, domain.ErrConflict
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return domain.Release{}, fmt.Errorf("check duplicate legacy release: %w", err)
		}
	}
	id, err := newID("rel")
	if err != nil {
		return domain.Release{}, err
	}
	now := time.Now().UTC()
	release := domain.Release{ID: domain.ReleaseID(id), ServiceID: serviceID, SourceCommit: sourceCommit, Sources: sources,
		ImageDigest: imageDigest, CreatedBy: actorID, CreatedAt: now}
	var human *domain.UserID
	if machine == nil {
		human = &actorID
	} else {
		release.CreatedByMachineID = &machine.MachineIdentityID
		release.CreatedByCredentialID = &machine.CredentialID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO releases(id, organization_id, service_id, source_commit, image_digest, created_by, created_at, source_fingerprint,artifact_count,typed_artifacts,created_by_machine_id,created_by_credential_id)
  VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, release.ID, organizationID, serviceID, sourceCommit, imageDigest, human, now, fingerprint, len(specs), typed, release.CreatedByMachineID, release.CreatedByCredentialID); err != nil {
		return domain.Release{}, translateConstraintError(err)
	}
	for index := range release.Sources {
		sourceID, err := newID("relsrc")
		if err != nil {
			return domain.Release{}, err
		}
		release.Sources[index].ID = domain.ReleaseSourceID(sourceID)
		source := release.Sources[index]
		if _, err := tx.Exec(ctx, `INSERT INTO release_sources(id, organization_id, service_id, release_id, service_repository_id, repository_id, source_path, source_commit)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, sourceID, organizationID, serviceID, release.ID, source.ServiceRepositoryID,
			source.RepositoryID, source.SourcePath, source.Commit); err != nil {
			return domain.Release{}, translateConstraintError(err)
		}
	}
	if typed {
		for _, spec := range specs {
			artifactID, err := newID("artifact")
			if err != nil {
				return domain.Release{}, err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO release_artifacts(id,organization_id,service_id,release_id,name,artifact_type,digest,media_type,locator) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, artifactID, organizationID, serviceID, release.ID, spec.Name, spec.Type, spec.Digest, spec.MediaType, spec.Locator); err != nil {
				return domain.Release{}, translateConstraintError(err)
			}
		}
	}
	release.Artifacts, err = loadReleaseArtifacts(ctx, tx, organizationID, serviceID, release.ID)
	if err != nil {
		return domain.Release{}, err
	}
	if machine == nil {
		if err := insertAudit(ctx, tx, organizationID, actorID, "release.create", "release", string(release.ID), now); err != nil {
			return domain.Release{}, err
		}
	} else {
		if err := insertMachineAudit(ctx, tx, *machine, "release.create", "release", string(release.ID), "succeeded", now); err != nil {
			return domain.Release{}, err
		}
		if err := checkMachinePrincipalAuthorization(ctx, tx, *machine, scope); err != nil {
			return domain.Release{}, domain.ErrAccessDenied
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Release{}, translateConstraintError(err)
	}
	return release, nil
}

func requireServiceRegistrar(ctx context.Context, tx pgx.Tx, actorID domain.UserID, organizationID domain.OrganizationID, teamID domain.TeamID) error {
	var lockedOrganization string
	if err := tx.QueryRow(ctx, `SELECT id FROM organizations WHERE id=$1 FOR UPDATE`, organizationID).Scan(&lockedOrganization); err != nil {
		return fmt.Errorf("lock service organization: %w", err)
	}
	var lockedTeam string
	if err := tx.QueryRow(ctx, `SELECT id FROM teams WHERE id=$1 AND organization_id=$2 FOR UPDATE`, teamID, organizationID).Scan(&lockedTeam); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("lock service team: %w", err)
	}
	var userStatus, membershipStatus, organizationRole string
	if err := tx.QueryRow(ctx, `SELECT u.status, m.status, m.role FROM users u JOIN organization_memberships m ON m.user_id=u.id
		WHERE u.id=$1 AND m.organization_id=$2 FOR UPDATE OF m`, actorID, organizationID).
		Scan(&userStatus, &membershipStatus, &organizationRole); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrAccessDenied
		}
		return fmt.Errorf("load service registrar organization membership: %w", err)
	}
	if userStatus != string(domain.UserActive) || membershipStatus != string(domain.MembershipActive) {
		return domain.ErrAccessDenied
	}
	if organizationRole == string(domain.OrganizationAdmin) {
		return nil
	}
	var teamRole, teamStatus string
	if err := tx.QueryRow(ctx, `SELECT role, status FROM team_memberships WHERE organization_id=$1 AND team_id=$2 AND user_id=$3 FOR UPDATE`,
		organizationID, teamID, actorID).Scan(&teamRole, &teamStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrAccessDenied
		}
		return fmt.Errorf("load service registrar team membership: %w", err)
	}
	if teamStatus != string(domain.MembershipActive) || (teamRole != string(domain.TeamOwner) && teamRole != string(domain.TeamDeveloper)) {
		return domain.ErrAccessDenied
	}
	return nil
}
