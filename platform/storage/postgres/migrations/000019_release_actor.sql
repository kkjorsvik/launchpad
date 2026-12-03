-- Preserve all human attribution and the existing immutable release trigger.
ALTER TABLE releases ALTER COLUMN created_by DROP NOT NULL;
ALTER TABLE releases ADD COLUMN created_by_machine_id TEXT;
ALTER TABLE releases ADD COLUMN created_by_credential_id TEXT;
ALTER TABLE releases ADD CONSTRAINT release_actor_exclusive CHECK (
    (created_by IS NOT NULL AND created_by_machine_id IS NULL AND created_by_credential_id IS NULL)
    OR (created_by IS NULL AND created_by_machine_id IS NOT NULL AND created_by_credential_id IS NOT NULL)
);
ALTER TABLE releases ADD CONSTRAINT release_machine_actor_fk
    FOREIGN KEY (organization_id,created_by_machine_id) REFERENCES machine_identities(organization_id,id);
ALTER TABLE releases ADD CONSTRAINT release_machine_credential_actor_fk
    FOREIGN KEY (organization_id,created_by_machine_id,created_by_credential_id)
    REFERENCES machine_credentials(organization_id,machine_identity_id,id);
