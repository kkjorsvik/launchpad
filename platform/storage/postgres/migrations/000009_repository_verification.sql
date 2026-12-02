ALTER TABLE repositories ADD COLUMN provider TEXT NOT NULL DEFAULT '';
ALTER TABLE repositories ADD COLUMN provider_repository_id TEXT NOT NULL DEFAULT '';
ALTER TABLE repositories ADD COLUMN provider_default_branch TEXT NOT NULL DEFAULT '';
ALTER TABLE repositories ADD COLUMN verified_at TIMESTAMPTZ;

CREATE UNIQUE INDEX repositories_provider_id_unique
    ON repositories(organization_id, provider, provider_repository_id)
    WHERE provider_repository_id <> '';
