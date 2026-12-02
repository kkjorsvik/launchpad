ALTER TABLE provider_connections ADD COLUMN revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0);
ALTER TABLE service_repositories ADD COLUMN provider_connection_id TEXT;
ALTER TABLE service_repositories ADD COLUMN routing_revision BIGINT NOT NULL DEFAULT 0 CHECK (routing_revision >= 0);
ALTER TABLE service_repositories ADD CONSTRAINT service_repositories_provider_connection_fk
    FOREIGN KEY (organization_id, provider_connection_id) REFERENCES provider_connections(organization_id, id);
CREATE INDEX service_repositories_provider_connection_idx
    ON service_repositories(organization_id, provider_connection_id) WHERE provider_connection_id IS NOT NULL;
