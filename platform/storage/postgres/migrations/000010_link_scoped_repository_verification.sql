ALTER TABLE service_repositories ADD COLUMN verified_at TIMESTAMPTZ;

-- A repository can be linked with different source directories. Previous
-- verification timestamps cannot be assigned safely to a particular link.
ALTER TABLE repositories DROP COLUMN verified_at;
