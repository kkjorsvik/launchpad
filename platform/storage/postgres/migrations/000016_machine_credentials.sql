-- Align the original report capability with the observation contract while
-- preserving grant IDs, exact scope, timestamps and revocation history.
ALTER TABLE machine_grants DROP CONSTRAINT machine_grants_check;
UPDATE machine_grants SET capability='deployment.observation.report' WHERE capability='deployment.report';
ALTER TABLE machine_grants ADD CONSTRAINT machine_grants_scope_check CHECK
    ((capability='release.register' AND environment_id IS NULL) OR
     (capability='deployment.observation.report' AND environment_id IS NOT NULL));
ALTER TABLE machine_grants ADD CONSTRAINT machine_grants_scoped_id_unique UNIQUE(organization_id,machine_identity_id,id);

ALTER TABLE machine_identities ADD COLUMN source_system TEXT;
ALTER TABLE machine_identities ADD COLUMN source_instance TEXT;
ALTER TABLE machine_identities ADD COLUMN last_used_at TIMESTAMPTZ;
ALTER TABLE machine_identities ADD CONSTRAINT machine_source_pair CHECK
    ((source_system IS NULL AND source_instance IS NULL) OR
     (source_system IS NOT NULL AND source_instance IS NOT NULL AND
      source_system ~ '^[a-z0-9][a-z0-9._-]{0,127}$' AND source_instance ~ '^[a-z0-9][a-z0-9._-]{0,127}$'));

CREATE TABLE machine_credentials (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL,
    machine_identity_id TEXT NOT NULL,
    verifier BYTEA NOT NULL CHECK (octet_length(verifier)=32),
    scope_count INTEGER NOT NULL CHECK(scope_count BETWEEN 1 AND 64),
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL CHECK(expires_at>created_at AND expires_at<=created_at+INTERVAL '2160 hours'),
    last_used_at TIMESTAMPTZ,
    revoked_by TEXT,
    revoked_at TIMESTAMPTZ,
    rotated_from TEXT,
    UNIQUE(organization_id,machine_identity_id,id),
    UNIQUE(rotated_from),
    CHECK((revoked_by IS NULL)=(revoked_at IS NULL)),
    CHECK(revoked_at IS NULL OR revoked_at>=created_at),
    FOREIGN KEY(organization_id,machine_identity_id) REFERENCES machine_identities(organization_id,id),
    FOREIGN KEY(organization_id,created_by) REFERENCES organization_memberships(organization_id,user_id),
    FOREIGN KEY(organization_id,revoked_by) REFERENCES organization_memberships(organization_id,user_id),
    FOREIGN KEY(organization_id,machine_identity_id,rotated_from) REFERENCES machine_credentials(organization_id,machine_identity_id,id)
);
CREATE INDEX machine_credentials_identity_idx ON machine_credentials(organization_id,machine_identity_id,created_at,id);

CREATE TABLE machine_credential_grants (
    organization_id TEXT NOT NULL,
    machine_identity_id TEXT NOT NULL,
    credential_id TEXT NOT NULL,
    grant_id TEXT NOT NULL,
    PRIMARY KEY(credential_id,grant_id),
    FOREIGN KEY(organization_id,machine_identity_id,credential_id) REFERENCES machine_credentials(organization_id,machine_identity_id,id),
    FOREIGN KEY(organization_id,machine_identity_id,grant_id) REFERENCES machine_grants(organization_id,machine_identity_id,id)
);

-- Seal the exact set at issuance, including against accidental later SQL
-- inserts, without preventing credential lifecycle metadata updates.
CREATE FUNCTION limit_machine_credential_scope() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE expected INTEGER; actual INTEGER;
BEGIN
    SELECT scope_count INTO expected FROM machine_credentials WHERE id=NEW.credential_id FOR UPDATE;
    SELECT count(*) INTO actual FROM machine_credential_grants WHERE credential_id=NEW.credential_id;
    IF actual>=expected THEN RAISE EXCEPTION 'credential scope is immutable'; END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER machine_credential_scope_limit BEFORE INSERT ON machine_credential_grants
    FOR EACH ROW EXECUTE FUNCTION limit_machine_credential_scope();

CREATE FUNCTION check_machine_credential_scope() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE actual INTEGER;
BEGIN
    SELECT count(*) INTO actual FROM machine_credential_grants WHERE credential_id=NEW.id;
    IF actual<>NEW.scope_count THEN RAISE EXCEPTION 'credential scope count mismatch'; END IF;
    RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER machine_credential_scope_count AFTER INSERT ON machine_credentials
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_machine_credential_scope();

CREATE FUNCTION reject_machine_credential_scope_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'credential scope is immutable'; END;
$$;
CREATE TRIGGER machine_credential_scope_immutable BEFORE UPDATE OR DELETE ON machine_credential_grants
    FOR EACH ROW EXECUTE FUNCTION reject_machine_credential_scope_mutation();
CREATE TRIGGER machine_credential_scope_count_immutable BEFORE UPDATE OF scope_count ON machine_credentials
    FOR EACH ROW EXECUTE FUNCTION reject_machine_credential_scope_mutation();

-- Existing human and unattributed worker rows retain their original values.
-- Generated kind needs no UPDATE of the immutable audit table.
ALTER TABLE audit_events ADD COLUMN machine_actor_id TEXT;
ALTER TABLE audit_events ADD COLUMN machine_credential_actor_id TEXT;
ALTER TABLE audit_events ADD COLUMN actor_kind TEXT GENERATED ALWAYS AS
    (CASE WHEN actor_id IS NOT NULL THEN 'human' WHEN machine_actor_id IS NOT NULL THEN 'machine' ELSE 'system' END) STORED;
ALTER TABLE audit_events ADD CONSTRAINT audit_actor_exclusive CHECK
    (NOT(actor_id IS NOT NULL AND machine_actor_id IS NOT NULL)
     AND (machine_credential_actor_id IS NULL OR machine_actor_id IS NOT NULL));
ALTER TABLE audit_events ADD CONSTRAINT audit_machine_actor_fk
    FOREIGN KEY(organization_id,machine_actor_id) REFERENCES machine_identities(organization_id,id);
ALTER TABLE audit_events ADD CONSTRAINT audit_machine_credential_actor_fk
    FOREIGN KEY(organization_id,machine_actor_id,machine_credential_actor_id) REFERENCES machine_credentials(organization_id,machine_identity_id,id);
