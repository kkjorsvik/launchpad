CREATE TABLE argo_checks (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    organization_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    checked_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    result TEXT NOT NULL CHECK (result IN ('confirmed','pending','mismatch','unavailable','denied','incomplete','ambiguous')),
    provider TEXT NOT NULL,
    application TEXT NOT NULL,
    expected_revision TEXT NOT NULL CHECK (expected_revision ~ '^[0-9a-f]{40}$'),
    observed_revision TEXT NOT NULL CHECK (observed_revision = '' OR observed_revision ~ '^[0-9a-f]{40}$'),
    sync_status TEXT NOT NULL,
    health TEXT NOT NULL,
    CHECK (result <> 'confirmed' OR (sync_status = 'Synced' AND expected_revision = observed_revision)),
    FOREIGN KEY (organization_id,run_id) REFERENCES deployment_observations (organization_id,id)
);
CREATE INDEX argo_history ON argo_checks (organization_id,run_id,checked_at DESC,id DESC);
CREATE INDEX argo_confirmations ON argo_checks (organization_id,run_id,checked_at DESC,id DESC) WHERE result='confirmed';
