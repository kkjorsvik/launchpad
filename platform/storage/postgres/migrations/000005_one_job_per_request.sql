CREATE UNIQUE INDEX jobs_request_unique
    ON jobs (organization_id, request_id);
