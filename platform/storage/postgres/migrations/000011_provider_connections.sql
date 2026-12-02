CREATE TABLE provider_connections (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    name TEXT NOT NULL CHECK (length(trim(name)) BETWEEN 1 AND 120),
    provider_type TEXT NOT NULL CHECK (length(provider_type) > 0),
    enabled BOOLEAN NOT NULL,
    configuration JSONB NOT NULL CHECK (jsonb_typeof(configuration) = 'object'),
    credential_references JSONB NOT NULL CHECK (jsonb_typeof(credential_references) = 'object'),
    created_by TEXT NOT NULL,
    updated_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL CHECK (updated_at >= created_at),
    UNIQUE (organization_id, id),
    FOREIGN KEY (organization_id, created_by) REFERENCES organization_memberships(organization_id, user_id),
    FOREIGN KEY (organization_id, updated_by) REFERENCES organization_memberships(organization_id, user_id)
);

CREATE INDEX provider_connections_organization ON provider_connections(organization_id, created_at, id);
