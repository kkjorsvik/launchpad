ALTER TABLE deployment_requests ADD COLUMN idempotency_key TEXT;

UPDATE deployment_requests
SET idempotency_key = 'legacy-' || id
WHERE idempotency_key IS NULL;

ALTER TABLE deployment_requests ALTER COLUMN idempotency_key SET NOT NULL;
ALTER TABLE deployment_requests ADD CONSTRAINT deployment_requests_idempotency_key_valid
    CHECK (length(idempotency_key) BETWEEN 1 AND 128);

CREATE UNIQUE INDEX deployment_requests_idempotency_unique
    ON deployment_requests(organization_id, requested_by, idempotency_key);
