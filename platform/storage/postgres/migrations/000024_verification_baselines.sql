-- The latest selection per service/environment is current. A fresh selection
-- never inherits results, even when switching back to the same observation.
CREATE TABLE verification_baselines (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    organization_id text NOT NULL,
    service_id text NOT NULL,
    environment_id text NOT NULL,
    run_id text NOT NULL,
    selected_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    target_hash bytea NOT NULL,
    application text NOT NULL,
    workload text NOT NULL,
    UNIQUE (organization_id, run_id, id),
    FOREIGN KEY (organization_id, run_id) REFERENCES deployment_observations(organization_id,id)
);
CREATE INDEX current_baseline ON verification_baselines(organization_id,service_id,environment_id,id DESC);
ALTER TABLE argo_checks ADD COLUMN baseline_id bigint,
    ADD FOREIGN KEY (organization_id,run_id,baseline_id) REFERENCES verification_baselines(organization_id,run_id,id);
ALTER TABLE runtime_checks ADD COLUMN baseline_id bigint,
    ADD FOREIGN KEY (organization_id,run_id,baseline_id) REFERENCES verification_baselines(organization_id,run_id,id);
CREATE INDEX baseline_argo ON argo_checks(baseline_id, checked_at DESC,id DESC) WHERE baseline_id IS NOT NULL;
CREATE INDEX baseline_runtime ON runtime_checks(baseline_id, checked_at DESC,id DESC) WHERE baseline_id IS NOT NULL;
