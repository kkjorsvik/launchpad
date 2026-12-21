CREATE TABLE runtime_checks (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    organization_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    checked_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    evidence JSONB NOT NULL CHECK (jsonb_typeof(evidence)='object'
        AND evidence ? 'result'
        AND evidence->>'result' IN ('confirmed','mismatch','inconclusive','rollout','unavailable')),
    FOREIGN KEY (organization_id,run_id) REFERENCES deployment_observations(organization_id,id)
);
CREATE INDEX runtime_history ON runtime_checks (organization_id,run_id,checked_at DESC,id DESC);
CREATE INDEX runtime_confirmations ON runtime_checks (organization_id,run_id,checked_at DESC,id DESC)
    WHERE evidence->>'result'='confirmed';
