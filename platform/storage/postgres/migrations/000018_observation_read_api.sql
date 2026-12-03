ALTER TABLE machine_identities ADD COLUMN last_reported_at TIMESTAMPTZ;

-- Existing accepted reports are already immutable evidence; backfill their
-- most recent server receipt without changing administrative metadata.
UPDATE machine_identities m SET last_reported_at = recent.received_at
FROM (
    SELECT organization_id, reporter_identity_id, max(received_at) AS received_at
    FROM deployment_observation_events GROUP BY organization_id, reporter_identity_id
) recent WHERE m.organization_id=recent.organization_id AND m.id=recent.reporter_identity_id;

CREATE INDEX deployment_observations_org_received_idx
    ON deployment_observations(organization_id,first_received_at DESC,id DESC);
CREATE INDEX deployment_observation_terminal_idx
    ON deployment_observation_events(organization_id,run_id) WHERE kind='finished';
