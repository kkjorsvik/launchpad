-- The pair-scoped binding FK ensures a historical revision is never attached
-- to a different service/environment even inside the same organization.
ALTER TABLE destination_bindings ADD CONSTRAINT destination_bindings_scoped_pair_id_unique
    UNIQUE (organization_id,service_id,environment_id,id);

CREATE TABLE deployment_observations (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL,
    source_system TEXT NOT NULL,
    source_instance TEXT NOT NULL,
    external_run_id TEXT NOT NULL,
    external_attempt INTEGER NOT NULL CHECK(external_attempt>=1),
    external_job TEXT NOT NULL,
    service_id TEXT NOT NULL,
    environment_id TEXT NOT NULL,
    reporter_identity_id TEXT NOT NULL,
    first_received_at TIMESTAMPTZ NOT NULL,
    reported_header JSONB NOT NULL CHECK(jsonb_typeof(reported_header)='object'),
    header_hash BYTEA NOT NULL CHECK(octet_length(header_hash)=32),
    release_id TEXT,
    release_match TEXT NOT NULL CHECK(release_match IN ('matched','artifacts_only','reference_only','ambiguous','unmatched')),
    artifact_ids JSONB NOT NULL CHECK(jsonb_typeof(artifact_ids)='array'),
    source_mismatch BOOLEAN NOT NULL,
    binding_id TEXT,
    binding_revision BIGINT,
    binding_match TEXT NOT NULL CHECK(binding_match IN ('matched','mismatch','no_binding')),
    binding_disabled BOOLEAN NOT NULL,
    UNIQUE(organization_id,id),
    UNIQUE(organization_id,id,reporter_identity_id),
    UNIQUE(organization_id,source_system,source_instance,external_run_id,external_attempt,external_job,service_id,environment_id),
    CHECK((binding_id IS NULL)=(binding_revision IS NULL)),
    CHECK((binding_id IS NULL)=(binding_match='no_binding')),
    CHECK(binding_id IS NOT NULL OR NOT binding_disabled),
    CHECK(release_id IS NOT NULL OR artifact_ids='[]'::jsonb),
    FOREIGN KEY(organization_id,service_id,environment_id) REFERENCES service_environments(organization_id,service_id,environment_id),
    FOREIGN KEY(organization_id,reporter_identity_id) REFERENCES machine_identities(organization_id,id),
    FOREIGN KEY(organization_id,service_id,release_id) REFERENCES releases(organization_id,service_id,id),
    FOREIGN KEY(organization_id,service_id,environment_id,binding_id) REFERENCES destination_bindings(organization_id,service_id,environment_id,id),
    FOREIGN KEY(organization_id,binding_id,binding_revision) REFERENCES destination_binding_revisions(organization_id,binding_id,revision)
);

CREATE TABLE deployment_observation_events (
    organization_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    event_id TEXT NOT NULL,
    sequence INTEGER NOT NULL CHECK(sequence>=1),
    kind TEXT NOT NULL CHECK(kind IN ('started','progress','finished')),
    occurred_at TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL,
    ingest_sequence INTEGER NOT NULL CHECK(ingest_sequence BETWEEN 1 AND 200),
    payload JSONB NOT NULL CHECK(jsonb_typeof(payload)='object'),
    payload_hash BYTEA NOT NULL CHECK(octet_length(payload_hash)=32),
    reporter_identity_id TEXT NOT NULL,
    credential_id TEXT NOT NULL,
    binding_changed BOOLEAN NOT NULL,
    PRIMARY KEY(run_id,event_id),
    UNIQUE(run_id,sequence),
    UNIQUE(run_id,ingest_sequence),
    FOREIGN KEY(organization_id,run_id,reporter_identity_id) REFERENCES deployment_observations(organization_id,id,reporter_identity_id),
    FOREIGN KEY(organization_id,reporter_identity_id,credential_id) REFERENCES machine_credentials(organization_id,machine_identity_id,id)
);

CREATE INDEX deployment_observations_target_idx ON deployment_observations(organization_id,service_id,environment_id,first_received_at DESC,id);
CREATE INDEX deployment_observation_events_display_idx ON deployment_observation_events(organization_id,run_id,occurred_at,sequence,ingest_sequence);
CREATE INDEX release_artifacts_observation_match_idx ON release_artifacts(organization_id,service_id,digest);

CREATE FUNCTION reject_observation_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'observations are append-only'; END;
$$;
CREATE TRIGGER deployment_observations_immutable BEFORE UPDATE OR DELETE ON deployment_observations
    FOR EACH ROW EXECUTE FUNCTION reject_observation_mutation();
CREATE TRIGGER deployment_observation_events_immutable BEFORE UPDATE OR DELETE ON deployment_observation_events
    FOR EACH ROW EXECUTE FUNCTION reject_observation_mutation();
