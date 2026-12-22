CREATE TABLE woodpecker_checks (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 organization_id text NOT NULL,
 run_id text NOT NULL,
 checked_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 result text NOT NULL CHECK (result IN ('confirmed','pending','mismatched','unavailable','ambiguous')),
 provider text NOT NULL,
 repository text NOT NULL,
 repository_id bigint NOT NULL,
 number text NOT NULL,
 pipeline_id bigint NOT NULL,
 expected_commit text NOT NULL,
 observed_commit text NOT NULL,
 rerun_count bigint,
 status text NOT NULL,
 reason text NOT NULL,
 FOREIGN KEY (organization_id,run_id) REFERENCES deployment_observations(organization_id,id),
 CHECK (result <> 'confirmed' OR (rerun_count IS NOT NULL AND rerun_count=0 AND status IN ('success','failure')
   AND expected_commit=observed_commit AND observed_commit ~ '^[0-9a-f]{40}$'))
);
CREATE INDEX woodpecker_history ON woodpecker_checks(organization_id,run_id,checked_at DESC,id DESC);
CREATE INDEX woodpecker_confirmed ON woodpecker_checks(organization_id,run_id,checked_at DESC,id DESC) WHERE result='confirmed';
