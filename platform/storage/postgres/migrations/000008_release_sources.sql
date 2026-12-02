ALTER TABLE releases ADD CONSTRAINT releases_org_service_id_unique UNIQUE (organization_id, service_id, id);
ALTER TABLE releases ADD COLUMN source_fingerprint TEXT;

CREATE UNIQUE INDEX releases_source_fingerprint_unique
    ON releases(service_id, source_fingerprint)
    WHERE source_fingerprint IS NOT NULL;

CREATE TABLE release_sources (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL,
    service_id TEXT NOT NULL,
    release_id TEXT NOT NULL,
    service_repository_id TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    source_path TEXT NOT NULL,
    source_commit TEXT NOT NULL CHECK (source_commit ~ '^(?:[a-fA-F0-9]{40}|[a-fA-F0-9]{64})$'),
    UNIQUE (release_id, service_repository_id),
    FOREIGN KEY (organization_id, service_id, release_id)
        REFERENCES releases(organization_id, service_id, id),
    FOREIGN KEY (organization_id, repository_id)
        REFERENCES repositories(organization_id, id)
);

CREATE INDEX release_sources_release_idx ON release_sources(organization_id, release_id);
