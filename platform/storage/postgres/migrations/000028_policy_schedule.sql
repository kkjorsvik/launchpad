-- One opt-in schedule per pair. Absence means off. The row also serializes
-- admission with disablement without locking manual evaluations.
CREATE TABLE policy_schedules (
    organization_id text NOT NULL,
    service_id text NOT NULL,
    environment_id text NOT NULL,
    enabled boolean NOT NULL,
    PRIMARY KEY (organization_id, service_id, environment_id),
    FOREIGN KEY (organization_id, service_id, environment_id)
        REFERENCES service_environments(organization_id, service_id, environment_id)
);

-- The decision itself is the completion record. Manual evaluations keep both
-- columns NULL and are outside the uniqueness constraint.
ALTER TABLE policy_evaluations
    ADD COLUMN schedule_id text,
    ADD COLUMN scheduled_for timestamptz,
    ADD CHECK ((schedule_id IS NULL AND scheduled_for IS NULL) OR
        (schedule_id IS NOT NULL AND schedule_id = 'baseline-convergence-minute'
         AND scheduled_for IS NOT NULL AND isfinite(scheduled_for)
         AND scheduled_for = date_trunc('minute', scheduled_for)
         AND configuration_revision IS NOT NULL));

CREATE UNIQUE INDEX policy_occurrence ON policy_evaluations
    (organization_id, service_id, environment_id, schedule_id, scheduled_for)
    WHERE schedule_id IS NOT NULL;
