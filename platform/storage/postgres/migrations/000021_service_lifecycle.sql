-- One optimistic revision for descriptive metadata and environment additions.
-- Existing identities and all historical foreign-key relationships remain intact.
ALTER TABLE services ADD COLUMN revision BIGINT NOT NULL DEFAULT 1 CHECK (revision >= 1);
