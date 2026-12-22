-- One fixed schedule per pair. Successful occurrences remain exclusively in
-- policy_evaluations, including the decisions written before this migration.
CREATE TABLE policy_schedule_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    organization_id text NOT NULL,
    service_id text NOT NULL,
    environment_id text NOT NULL,
    observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    scheduled_for timestamptz,
    kind text NOT NULL,
    reason text NOT NULL DEFAULT '',
    CHECK ((scheduled_for IS NULL AND kind IN ('enabled','disabled')) OR
           (scheduled_for IS NOT NULL AND kind IN ('skipped','duplicate','failed'))),
    FOREIGN KEY (organization_id, service_id, environment_id)
        REFERENCES service_environments(organization_id, service_id, environment_id)
);
CREATE INDEX policy_schedule_recent ON policy_schedule_events
    (organization_id, service_id, environment_id, observed_at DESC, id DESC) WHERE scheduled_for IS NOT NULL;
CREATE INDEX policy_schedule_switch ON policy_schedule_events
    (organization_id, service_id, environment_id, observed_at DESC, id DESC)
    WHERE scheduled_for IS NULL;
CREATE INDEX policy_schedule_attempt ON policy_schedule_events
    (organization_id, service_id, environment_id, scheduled_for)
    WHERE scheduled_for IS NOT NULL;
CREATE INDEX policy_schedule_last ON policy_evaluations
    (organization_id, service_id, environment_id, evaluated_at DESC, id DESC)
    WHERE schedule_id IS NOT NULL;

-- Track only real transitions, atomically with the switch. Observe existing
-- switches now: an earlier decision cannot prove uninterrupted enablement.
CREATE FUNCTION log_policy_switch() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' OR OLD.enabled IS DISTINCT FROM NEW.enabled THEN
        INSERT INTO policy_schedule_events (organization_id,service_id,environment_id,kind)
        VALUES (NEW.organization_id,NEW.service_id,NEW.environment_id,
                CASE WHEN NEW.enabled THEN 'enabled' ELSE 'disabled' END);
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER policy_switch_history AFTER INSERT OR UPDATE ON policy_schedules
    FOR EACH ROW EXECUTE FUNCTION log_policy_switch();
INSERT INTO policy_schedule_events (organization_id,service_id,environment_id,kind)
SELECT organization_id,service_id,environment_id,
       CASE WHEN enabled THEN 'enabled' ELSE 'disabled' END FROM policy_schedules;
