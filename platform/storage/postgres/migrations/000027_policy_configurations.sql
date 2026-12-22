-- The pair and revision form an append-only compare-and-swap key.
CREATE TABLE policy_configurations (
    organization_id text NOT NULL,
    service_id text NOT NULL,
    environment_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    enabled boolean NOT NULL,
    argo_seconds integer NOT NULL CHECK (argo_seconds BETWEEN 1 AND 86400),
    kubernetes_seconds integer NOT NULL CHECK (kubernetes_seconds BETWEEN 1 AND 86400),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (organization_id, service_id, environment_id, revision),
    FOREIGN KEY (organization_id, service_id, environment_id)
        REFERENCES service_environments(organization_id, service_id, environment_id)
);

-- Manual evaluations, including all existing decisions, keep the reference NULL.
ALTER TABLE policy_evaluations
    ADD COLUMN service_id text,
    ADD COLUMN environment_id text,
    ADD COLUMN configuration_revision bigint,
    ADD CHECK (num_nonnulls(service_id, environment_id, configuration_revision) IN (0,3)),
    ADD FOREIGN KEY (organization_id, service_id, environment_id, configuration_revision)
        REFERENCES policy_configurations(organization_id, service_id, environment_id, revision);

CREATE FUNCTION reject_policy_configuration_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'policy configuration revisions are append-only';
END;
$$;
CREATE TRIGGER policy_configurations_no_update_delete
BEFORE UPDATE OR DELETE ON policy_configurations
FOR EACH ROW EXECUTE FUNCTION reject_policy_configuration_mutation();
