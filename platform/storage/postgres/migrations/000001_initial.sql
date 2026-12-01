CREATE TABLE organizations (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    status TEXT NOT NULL CHECK (status IN ('active', 'archived')),
    created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE users (
    id TEXT PRIMARY KEY,
    identity_issuer TEXT NOT NULL CHECK (length(identity_issuer) > 0),
    identity_subject TEXT NOT NULL CHECK (length(identity_subject) > 0),
    status TEXT NOT NULL CHECK (status IN ('active', 'suspended', 'deactivated')),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (identity_issuer, identity_subject),
    UNIQUE (id, identity_issuer, identity_subject)
);

CREATE TABLE organization_memberships (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    user_id TEXT NOT NULL REFERENCES users(id),
    role TEXT NOT NULL CHECK (role IN ('admin', 'member')),
    status TEXT NOT NULL CHECK (status IN ('active', 'suspended')),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (organization_id, user_id),
    UNIQUE (organization_id, id)
);

CREATE TABLE teams (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    slug TEXT NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (organization_id, slug),
    UNIQUE (organization_id, id)
);

CREATE TABLE team_memberships (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL,
    team_id TEXT NOT NULL REFERENCES teams(id),
    user_id TEXT NOT NULL REFERENCES users(id),
    role TEXT NOT NULL CHECK (role IN ('owner', 'developer', 'viewer')),
    status TEXT NOT NULL CHECK (status IN ('active', 'suspended')),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (team_id, user_id),
    FOREIGN KEY (organization_id, team_id) REFERENCES teams(organization_id, id),
    FOREIGN KEY (organization_id, user_id) REFERENCES organization_memberships(organization_id, user_id)
);

CREATE TABLE projects (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    slug TEXT NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (organization_id, slug),
    UNIQUE (organization_id, id)
);

CREATE TABLE services (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    owning_team_id TEXT NOT NULL,
    project_id TEXT,
    slug TEXT NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (organization_id, slug),
    UNIQUE (organization_id, id),
    FOREIGN KEY (organization_id, owning_team_id) REFERENCES teams(organization_id, id),
    FOREIGN KEY (organization_id, project_id) REFERENCES projects(organization_id, id)
);

CREATE TABLE environments (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    slug TEXT NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    approval_policy TEXT NOT NULL CHECK (approval_policy IN ('not_required', 'required', 'required_by_different_user')),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (organization_id, slug),
    UNIQUE (organization_id, id)
);

CREATE TABLE service_environments (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    service_id TEXT NOT NULL,
    environment_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (service_id, environment_id),
    FOREIGN KEY (organization_id, service_id) REFERENCES services(organization_id, id),
    FOREIGN KEY (organization_id, environment_id) REFERENCES environments(organization_id, id)
);

CREATE TABLE environment_grants (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    environment_id TEXT NOT NULL,
    user_id TEXT REFERENCES users(id),
    team_id TEXT REFERENCES teams(id),
    capability TEXT NOT NULL CHECK (capability IN ('deployment.request', 'deployment.approve', 'logs.read', 'secrets.use')),
    granted_by TEXT NOT NULL REFERENCES users(id),
    granted_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    CHECK ((user_id IS NULL) <> (team_id IS NULL)),
    CHECK (revoked_at IS NULL OR revoked_at >= granted_at),
    FOREIGN KEY (organization_id, environment_id) REFERENCES environments(organization_id, id),
    FOREIGN KEY (organization_id, team_id) REFERENCES teams(organization_id, id),
    FOREIGN KEY (organization_id, user_id) REFERENCES organization_memberships(organization_id, user_id),
    FOREIGN KEY (organization_id, granted_by) REFERENCES organization_memberships(organization_id, user_id)
);

CREATE TABLE releases (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    service_id TEXT NOT NULL,
    source_commit TEXT NOT NULL CHECK (length(source_commit) > 0),
    image_digest TEXT NOT NULL CHECK (image_digest ~ '^sha256:[a-f0-9]{64}$'),
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (service_id, id),
    FOREIGN KEY (organization_id, service_id) REFERENCES services(organization_id, id),
    FOREIGN KEY (organization_id, created_by) REFERENCES organization_memberships(organization_id, user_id)
);

CREATE TABLE deployment_requests (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    service_id TEXT NOT NULL,
    environment_id TEXT NOT NULL,
    release_id TEXT NOT NULL,
    requested_by TEXT NOT NULL REFERENCES users(id),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (organization_id, id),
    FOREIGN KEY (organization_id, service_id) REFERENCES services(organization_id, id),
    FOREIGN KEY (organization_id, environment_id) REFERENCES environments(organization_id, id),
    FOREIGN KEY (service_id, release_id) REFERENCES releases(service_id, id),
    FOREIGN KEY (organization_id, requested_by) REFERENCES organization_memberships(organization_id, user_id)
);

CREATE TABLE approvals (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    request_id TEXT NOT NULL UNIQUE,
    decision TEXT NOT NULL CHECK (decision IN ('approved', 'rejected')),
    decided_by TEXT NOT NULL,
    decided_at TIMESTAMPTZ NOT NULL,
    FOREIGN KEY (organization_id, request_id) REFERENCES deployment_requests(organization_id, id),
    FOREIGN KEY (organization_id, decided_by) REFERENCES organization_memberships(organization_id, user_id)
);

CREATE TABLE jobs (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    request_id TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'retry_wait', 'cancel_requested', 'cancelled', 'succeeded', 'failed')),
    attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    idempotency_key TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    UNIQUE (organization_id, idempotency_key),
    UNIQUE (organization_id, id),
    FOREIGN KEY (organization_id, request_id) REFERENCES deployment_requests(organization_id, id)
);

CREATE TABLE deployments (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    request_id TEXT NOT NULL,
    job_id TEXT NOT NULL,
    attempt INTEGER NOT NULL CHECK (attempt > 0),
    service_id TEXT NOT NULL,
    environment_id TEXT NOT NULL,
    release_id TEXT NOT NULL,
    status TEXT NOT NULL,
    started_at TIMESTAMPTZ NOT NULL,
    finished_at TIMESTAMPTZ,
    outcome_code TEXT NOT NULL DEFAULT '',
    UNIQUE (job_id, attempt),
    CHECK (finished_at IS NULL OR finished_at >= started_at),
    FOREIGN KEY (organization_id, request_id) REFERENCES deployment_requests(organization_id, id),
    FOREIGN KEY (organization_id, job_id) REFERENCES jobs(organization_id, id),
    FOREIGN KEY (organization_id, service_id) REFERENCES services(organization_id, id),
    FOREIGN KEY (organization_id, environment_id) REFERENCES environments(organization_id, id),
    FOREIGN KEY (service_id, release_id) REFERENCES releases(service_id, id)
);

CREATE TABLE audit_events (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    actor_id TEXT,
    action TEXT NOT NULL,
    target_kind TEXT NOT NULL,
    target_id TEXT NOT NULL,
    outcome TEXT NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    FOREIGN KEY (organization_id, actor_id) REFERENCES organization_memberships(organization_id, user_id)
);

CREATE FUNCTION reject_audit_event_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit events are append-only';
END;
$$;

CREATE TRIGGER audit_events_no_update_delete
BEFORE UPDATE OR DELETE ON audit_events
FOR EACH ROW EXECUTE FUNCTION reject_audit_event_mutation();

CREATE INDEX organization_memberships_user_idx ON organization_memberships(user_id);
CREATE INDEX team_memberships_user_idx ON team_memberships(user_id);
CREATE INDEX services_team_idx ON services(owning_team_id);
CREATE INDEX grants_environment_idx ON environment_grants(environment_id) WHERE revoked_at IS NULL;
CREATE UNIQUE INDEX grants_active_unique ON environment_grants(
    organization_id,
    environment_id,
    COALESCE(user_id, ''),
    COALESCE(team_id, ''),
    capability
) WHERE revoked_at IS NULL;
CREATE INDEX requests_org_created_idx ON deployment_requests(organization_id, created_at DESC);
CREATE INDEX jobs_claim_idx ON jobs(status, created_at) WHERE status IN ('queued', 'retry_wait');
CREATE INDEX audit_org_time_idx ON audit_events(organization_id, occurred_at DESC);
