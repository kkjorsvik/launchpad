package domain

import "time"

// IDs are distinct string types so code cannot accidentally use an ID from a
// different record type. Their encoding and generation strategy remain open.
type (
	OrganizationID       string
	UserID               string
	TeamID               string
	OrganizationMemberID string
	MembershipID         string
	ProjectID            string
	ServiceID            string
	EnvironmentID        string
	ServiceEnvironmentID string
	EnvironmentGrantID   string
	InvitationID         string
	ReleaseID            string
	DeploymentRequestID  string
	ApprovalID           string
	JobID                string
	DeploymentID         string
	AuditEventID         string
	RepositoryID         string
	ServiceRepositoryID  string
	ReleaseSourceID      string
)

type OrganizationStatus string

const (
	OrganizationActive   OrganizationStatus = "active"
	OrganizationArchived OrganizationStatus = "archived"
)

type UserStatus string

const (
	UserActive      UserStatus = "active"
	UserSuspended   UserStatus = "suspended"
	UserDeactivated UserStatus = "deactivated"
)

type MembershipStatus string

const (
	MembershipActive    MembershipStatus = "active"
	MembershipSuspended MembershipStatus = "suspended"
)

type OrganizationRole string

const (
	OrganizationAdmin  OrganizationRole = "admin"
	OrganizationMember OrganizationRole = "member"
)

type TeamRole string

const (
	TeamOwner     TeamRole = "owner"
	TeamDeveloper TeamRole = "developer"
	TeamViewer    TeamRole = "viewer"
)

type Organization struct {
	ID        OrganizationID
	Slug      string
	Name      string
	Status    OrganizationStatus
	CreatedAt time.Time
}

// User identity is keyed by the issuer and subject supplied by an external
// identity provider. Email is deliberately not an identity key.
type User struct {
	ID              UserID
	IdentityIssuer  string
	IdentitySubject string
	Email           string
	EmailVerifiedAt *time.Time
	Status          UserStatus
	CreatedAt       time.Time
}

type OrganizationMembership struct {
	ID             OrganizationMemberID
	OrganizationID OrganizationID
	UserID         UserID
	Role           OrganizationRole
	Status         MembershipStatus
	CreatedAt      time.Time
}

type OrganizationUser struct {
	User       User
	Membership OrganizationMembership
}

type Team struct {
	ID             TeamID
	OrganizationID OrganizationID
	Slug           string
	Name           string
	CreatedAt      time.Time
}

type Membership struct {
	ID        MembershipID
	TeamID    TeamID
	UserID    UserID
	Role      TeamRole
	Status    MembershipStatus
	CreatedAt time.Time
}

type TeamUser struct {
	User       User
	Membership Membership
}

type Invitation struct {
	ID               InvitationID
	OrganizationID   OrganizationID
	Email            string
	OrganizationRole OrganizationRole
	TeamID           *TeamID
	TeamRole         *TeamRole
	CreatedBy        UserID
	CreatedAt        time.Time
	ExpiresAt        time.Time
	AcceptedAt       *time.Time
	AcceptedBy       *UserID
	RevokedAt        *time.Time
}

// VerifiedExternalIdentity is returned only after signature/issuer/audience
// verification and an identity-provider check that the email is verified.
// Email is an invitation attribute, never an account identity key.
type VerifiedExternalIdentity struct {
	Issuer  string
	Subject string
	Email   string
}

type Project struct {
	ID             ProjectID
	OrganizationID OrganizationID
	Slug           string
	Name           string
	CreatedAt      time.Time
}

type Service struct {
	ID             ServiceID
	Revision       int64
	OrganizationID OrganizationID
	OwningTeamID   TeamID
	ProjectID      *ProjectID
	Slug           string
	Name           string
	CreatedAt      time.Time
}

// Repository is an organization-scoped source control location. Credentials
// and provider access are managed separately and are never stored here.
type Repository struct {
	ID             RepositoryID
	OrganizationID OrganizationID
	CanonicalURL   string
	Provider       string
	ExternalID     string
	DefaultBranch  string
	CreatedAt      time.Time
}

// ServiceRepository links one repository directory to a deployable service.
type ServiceRepository struct {
	ProviderConnectionID ProviderConnectionID
	RoutingRevision      int64
	ID                   ServiceRepositoryID
	Repository           Repository
	ServiceID            ServiceID
	SourcePath           string
	VerifiedAt           *time.Time
	LinkedBy             UserID
	LinkedAt             time.Time
}

type Environment struct {
	ID             EnvironmentID
	OrganizationID OrganizationID
	Slug           string
	Name           string
	ApprovalPolicy DeploymentApprovalPolicy
	CreatedAt      time.Time
}

// ServiceEnvironment records that a service may target an environment. It is
// not a user or team permission grant.
type ServiceEnvironment struct {
	ID            ServiceEnvironmentID
	ServiceID     ServiceID
	EnvironmentID EnvironmentID
	CreatedAt     time.Time
}

// MaxMachineReleaseSources bounds the source verification fan-out per machine request.
const MaxMachineReleaseSources = 100

// Release identifies immutable source and artifact inputs for a service.
// SourceCommit is retained as the compatibility primary commit; Sources is
// empty only for older or explicitly unattributed single-commit releases.
type Release struct {
	Artifacts             []ReleaseArtifact
	ID                    ReleaseID
	ServiceID             ServiceID
	SourceCommit          string
	Sources               []ReleaseSource
	ImageDigest           string
	CreatedBy             UserID
	CreatedByMachineID    *MachineIdentityID
	CreatedByCredentialID *MachineCredentialID
	CreatedAt             time.Time
}

// ReleaseSource records one immutable repository revision included in a
// service release. The link ID identifies the source mapping as it existed
// when the release was created; it intentionally survives unlinking later.
type ReleaseSource struct {
	ID                  ReleaseSourceID
	ServiceRepositoryID ServiceRepositoryID
	RepositoryID        RepositoryID
	RepositoryURL       string
	SourcePath          string
	Commit              string
}

type ReleaseSourceRegistration struct {
	VerificationState   *SourceVerificationState
	ServiceRepositoryID ServiceRepositoryID
	Commit              string
}

// DeploymentRequest captures a user's intent to deploy one release to one
// service and environment. Workflow status semantics are not defined yet.
type DeploymentRequest struct {
	ID             DeploymentRequestID
	ServiceID      ServiceID
	EnvironmentID  EnvironmentID
	ReleaseID      ReleaseID
	RequestedBy    UserID
	IdempotencyKey string
	CreatedAt      time.Time
}

type ApprovalDecision string

const (
	ApprovalApproved ApprovalDecision = "approved"
	ApprovalRejected ApprovalDecision = "rejected"
)

// Approval refers to the exact request, which fixes its service, release, and
// environment. Authorize the approver separately before recording a decision.
type Approval struct {
	ID        ApprovalID
	RequestID DeploymentRequestID
	Decision  ApprovalDecision
	DecidedBy UserID
	DecidedAt time.Time
}

type DeploymentRequestSummary struct {
	Request     DeploymentRequest
	Environment Environment
	Approval    *Approval
	Job         *Job
	Attempts    []Deployment
}

type JobStatus string

type Job struct {
	ID             JobID
	RequestID      DeploymentRequestID
	Status         JobStatus
	AttemptCount   uint32
	IdempotencyKey string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type JobLease struct {
	Job            Job
	Request        DeploymentRequest
	Release        Release
	LeaseToken     string
	LeaseExpiresAt time.Time
}

type JobOutcome string

const (
	JobOutcomeSucceeded JobOutcome = "succeeded"
	JobOutcomeRetry     JobOutcome = "retry"
	JobOutcomeFailed    JobOutcome = "failed"
)

type DeploymentStatus string

// Deployment records one attempt and its outcome. It is separate from the
// request and job so retries do not overwrite intent or release identity.
type Deployment struct {
	ID            DeploymentID
	RequestID     DeploymentRequestID
	JobID         JobID
	Attempt       uint32
	ServiceID     ServiceID
	EnvironmentID EnvironmentID
	ReleaseID     ReleaseID
	Status        DeploymentStatus
	StartedAt     time.Time
	FinishedAt    *time.Time
	OutcomeCode   string
}

type AuditOutcome string

// AuditEvent is append-only. ActorID retains the existing human actor column.
type AuditEvent struct {
	ID                       AuditEventID
	OrganizationID           OrganizationID
	ActorID                  *UserID
	MachineActorID           *MachineIdentityID
	MachineCredentialActorID *MachineCredentialID
	Action                   string
	TargetKind               string
	TargetID                 string
	Outcome                  AuditOutcome
	OccurredAt               time.Time
}
