ALTER TABLE machine_grants DROP CONSTRAINT machine_grants_scope_check;
ALTER TABLE machine_grants ADD CONSTRAINT machine_grants_scope_check CHECK
    ((capability='release.register' AND environment_id IS NULL) OR
     (capability IN ('deployment.observation.report','policy.decision.read') AND environment_id IS NOT NULL));
