-- Supports the scoped keyset release history order (including deterministic
-- timestamp ties) without sorting or loading an entire service's history.
CREATE INDEX releases_catalog_history_idx ON releases(organization_id, service_id, created_at DESC, id ASC);
