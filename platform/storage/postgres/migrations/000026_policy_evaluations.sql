CREATE TABLE policy_evaluations (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    organization_id text NOT NULL,
    run_id text NOT NULL,
    baseline_id bigint NOT NULL,
    evaluated_at timestamptz NOT NULL,
    policy_id text NOT NULL,
    revision integer NOT NULL,
    verdict text NOT NULL CHECK (verdict IN ('pass','fail','insufficient_evidence')),
    destination_status text NOT NULL,
    argo_rule jsonb NOT NULL,
    kubernetes_rule jsonb NOT NULL,
    FOREIGN KEY (organization_id,run_id,baseline_id)
        REFERENCES verification_baselines(organization_id,run_id,id)
);
CREATE INDEX policy_history ON policy_evaluations(baseline_id,id DESC);
