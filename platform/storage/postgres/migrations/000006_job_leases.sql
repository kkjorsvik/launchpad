ALTER TABLE jobs
    ADD COLUMN available_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    ADD COLUMN lease_owner TEXT,
    ADD COLUMN lease_token_hash TEXT,
    ADD COLUMN lease_expires_at TIMESTAMPTZ,
    ADD CONSTRAINT jobs_lease_fields_complete CHECK (
        (lease_owner IS NULL AND lease_token_hash IS NULL AND lease_expires_at IS NULL)
        OR (lease_owner IS NOT NULL AND lease_token_hash IS NOT NULL AND lease_expires_at IS NOT NULL)
    ),
    ADD CONSTRAINT running_jobs_require_lease CHECK (
        status <> 'running' OR lease_owner IS NOT NULL
    );

CREATE INDEX jobs_claim_queue_idx
    ON jobs (available_at, created_at)
    WHERE status IN ('queued', 'retry_wait');

CREATE INDEX jobs_claim_expired_idx
    ON jobs (lease_expires_at, created_at)
    WHERE status = 'running';
