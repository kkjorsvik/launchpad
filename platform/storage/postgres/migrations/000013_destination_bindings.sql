-- Bindings require the actual organization-scoped service/environment association.
ALTER TABLE service_environments ADD CONSTRAINT service_environments_org_pair_unique
    UNIQUE (organization_id, service_id, environment_id);

CREATE TABLE destination_bindings (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL,
    service_id TEXT NOT NULL,
    environment_id TEXT NOT NULL,
    current_revision BIGINT NOT NULL CHECK (current_revision > 0),
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (organization_id, id),
    UNIQUE (organization_id, service_id, environment_id),
    FOREIGN KEY (organization_id, service_id, environment_id) REFERENCES service_environments(organization_id, service_id, environment_id),
    FOREIGN KEY (organization_id, created_by) REFERENCES organization_memberships(organization_id, user_id)
);

CREATE TABLE destination_binding_revisions (
    organization_id TEXT NOT NULL,
    binding_id TEXT NOT NULL,
    revision BIGINT NOT NULL CHECK (revision > 0),
    destination_type TEXT NOT NULL CHECK (length(destination_type) > 0),
    locator JSONB NOT NULL CHECK (jsonb_typeof(locator) = 'object'),
    execution_connection_id TEXT,
    enabled BOOLEAN NOT NULL,
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (binding_id, revision),
    UNIQUE (organization_id, binding_id, revision),
    FOREIGN KEY (organization_id, binding_id) REFERENCES destination_bindings(organization_id, id),
    FOREIGN KEY (organization_id, execution_connection_id) REFERENCES provider_connections(organization_id, id),
    FOREIGN KEY (organization_id, created_by) REFERENCES organization_memberships(organization_id, user_id)
);

-- Initial identity and revision are inserted in one transaction.
ALTER TABLE destination_bindings ADD CONSTRAINT destination_bindings_current_revision_fk
    FOREIGN KEY (organization_id, id, current_revision)
    REFERENCES destination_binding_revisions(organization_id, binding_id, revision)
    DEFERRABLE INITIALLY DEFERRED;

CREATE FUNCTION reject_destination_revision_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'destination binding revisions are append-only';
END;
$$;
CREATE TRIGGER destination_binding_revisions_no_update_delete
BEFORE UPDATE OR DELETE ON destination_binding_revisions
FOR EACH ROW EXECUTE FUNCTION reject_destination_revision_mutation();
