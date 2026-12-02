CREATE TABLE repositories (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    canonical_url TEXT NOT NULL CHECK (length(trim(canonical_url)) > 0),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (organization_id, canonical_url),
    UNIQUE (organization_id, id)
);

CREATE TABLE service_repositories (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL,
    service_id TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    source_path TEXT NOT NULL DEFAULT '.',
    linked_by TEXT NOT NULL,
    linked_at TIMESTAMPTZ NOT NULL,
    UNIQUE (service_id, repository_id, source_path),
    UNIQUE (organization_id, service_id, id),
    FOREIGN KEY (organization_id, service_id) REFERENCES services(organization_id, id),
    FOREIGN KEY (organization_id, repository_id) REFERENCES repositories(organization_id, id),
    FOREIGN KEY (organization_id, linked_by) REFERENCES organization_memberships(organization_id, user_id),
    CHECK (length(source_path) > 0 AND source_path !~ '^/' AND source_path !~ '(^|/)\.\.(/|$)')
);

CREATE INDEX service_repositories_repository_idx ON service_repositories(organization_id, repository_id);
