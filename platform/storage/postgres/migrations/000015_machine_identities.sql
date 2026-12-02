CREATE TABLE machine_identities (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    name TEXT NOT NULL CHECK (length(trim(name)) BETWEEN 1 AND 120),
    status TEXT NOT NULL CHECK (status IN ('active','disabled')),
    created_by TEXT NOT NULL,
    updated_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL CHECK (updated_at >= created_at),
    UNIQUE (organization_id,id),
    UNIQUE (organization_id,name),
    FOREIGN KEY (organization_id,created_by) REFERENCES organization_memberships(organization_id,user_id),
    FOREIGN KEY (organization_id,updated_by) REFERENCES organization_memberships(organization_id,user_id)
);

CREATE TABLE machine_grants (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL,
    machine_identity_id TEXT NOT NULL,
    capability TEXT NOT NULL,
    service_id TEXT NOT NULL,
    environment_id TEXT,
    granted_by TEXT NOT NULL,
    granted_at TIMESTAMPTZ NOT NULL,
    revoked_by TEXT,
    revoked_at TIMESTAMPTZ,
    CHECK ((capability='release.register' AND environment_id IS NULL)
        OR (capability='deployment.report' AND environment_id IS NOT NULL)),
    CHECK ((revoked_by IS NULL) = (revoked_at IS NULL)),
    CHECK (revoked_at IS NULL OR revoked_at >= granted_at),
    FOREIGN KEY (organization_id,machine_identity_id) REFERENCES machine_identities(organization_id,id),
    FOREIGN KEY (organization_id,service_id) REFERENCES services(organization_id,id),
    FOREIGN KEY (organization_id,service_id,environment_id) REFERENCES service_environments(organization_id,service_id,environment_id),
    FOREIGN KEY (organization_id,granted_by) REFERENCES organization_memberships(organization_id,user_id),
    FOREIGN KEY (organization_id,revoked_by) REFERENCES organization_memberships(organization_id,user_id)
);

CREATE UNIQUE INDEX machine_grants_active_scope_unique ON machine_grants
    (organization_id,machine_identity_id,capability,service_id,COALESCE(environment_id,''))
    WHERE revoked_at IS NULL;
CREATE INDEX machine_grants_identity_idx ON machine_grants(organization_id,machine_identity_id,granted_at,id);
