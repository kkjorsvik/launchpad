-- Empty image_digest is the compatibility projection for releases that cannot
-- be represented as a single image. Preserve NOT NULL for existing readers.
ALTER TABLE releases DROP CONSTRAINT releases_image_digest_check;
ALTER TABLE releases ADD CONSTRAINT releases_image_digest_check CHECK (image_digest = '' OR image_digest ~ '^sha256:[a-f0-9]{64}$');

CREATE TABLE release_artifacts (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL,
    service_id TEXT NOT NULL,
    release_id TEXT NOT NULL,
    name TEXT NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9_-]{0,62}$'),
    artifact_type TEXT NOT NULL CHECK (length(artifact_type)>0),
    digest TEXT NOT NULL CHECK (digest ~ '^sha256:[a-f0-9]{64}$'),
    media_type TEXT NOT NULL,
    locator JSONB NOT NULL CHECK (jsonb_typeof(locator) = 'object'),
    UNIQUE (release_id,name),
    FOREIGN KEY (organization_id,service_id,release_id) REFERENCES releases(organization_id,service_id,id)
);

INSERT INTO release_artifacts(id,organization_id,service_id,release_id,name,artifact_type,digest,media_type,locator)
SELECT 'artifact_legacy_' || id, organization_id,service_id,id,'image','oci-image',image_digest,'','{}'::jsonb FROM releases;

-- The artifact count fixes the set at creation. Existing direct image inserts
-- (including old clients/fixtures) are represented by the legacy trigger.
ALTER TABLE releases ADD COLUMN artifact_count INTEGER NOT NULL DEFAULT 1 CHECK (artifact_count BETWEEN 1 AND 100);
ALTER TABLE releases ADD COLUMN typed_artifacts BOOLEAN NOT NULL DEFAULT false;

CREATE FUNCTION insert_legacy_release_artifact() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT NEW.typed_artifacts THEN
        IF NEW.image_digest = '' OR NEW.artifact_count <> 1 THEN
            RAISE EXCEPTION 'invalid legacy release';
        END IF;
        INSERT INTO release_artifacts(id,organization_id,service_id,release_id,name,artifact_type,digest,media_type,locator)
        VALUES ('artifact_legacy_' || NEW.id,NEW.organization_id,NEW.service_id,NEW.id,'image','oci-image',NEW.image_digest,'','{}'::jsonb);
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER releases_insert_legacy_artifact AFTER INSERT ON releases FOR EACH ROW EXECUTE FUNCTION insert_legacy_release_artifact();

CREATE FUNCTION check_release_artifact_count() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE expected INTEGER; actual INTEGER; projected TEXT;
BEGIN
    SELECT artifact_count INTO expected FROM releases WHERE id=NEW.id;
    SELECT count(*) INTO actual FROM release_artifacts WHERE release_id=NEW.id;
    IF expected <> actual THEN RAISE EXCEPTION 'release artifact count mismatch'; END IF;
    SELECT COALESCE(MAX(digest) FILTER (WHERE artifact_type='oci-image'), '') INTO projected
        FROM release_artifacts WHERE release_id=NEW.id;
    IF actual <> 1 THEN projected := ''; END IF;
    IF NEW.image_digest <> projected THEN RAISE EXCEPTION 'release image projection mismatch'; END IF;
    RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER releases_artifact_count AFTER INSERT ON releases DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_release_artifact_count();

CREATE FUNCTION limit_release_artifact_insert() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE expected INTEGER; actual INTEGER;
BEGIN
    SELECT artifact_count INTO expected FROM releases WHERE id=NEW.release_id FOR UPDATE;
    SELECT count(*) INTO actual FROM release_artifacts WHERE release_id=NEW.release_id;
    IF actual >= expected THEN RAISE EXCEPTION 'release artifact set is immutable'; END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER release_artifacts_limit_insert BEFORE INSERT ON release_artifacts FOR EACH ROW EXECUTE FUNCTION limit_release_artifact_insert();

CREATE FUNCTION reject_release_artifact_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'release artifacts are immutable'; END;
$$;
CREATE TRIGGER release_artifacts_immutable BEFORE UPDATE OR DELETE ON release_artifacts FOR EACH ROW EXECUTE FUNCTION reject_release_artifact_mutation();
CREATE TRIGGER releases_immutable BEFORE UPDATE OR DELETE ON releases FOR EACH ROW EXECUTE FUNCTION reject_release_artifact_mutation();
