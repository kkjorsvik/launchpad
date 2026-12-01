CREATE TABLE invitations (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    email TEXT NOT NULL CHECK (length(trim(email)) > 0),
    email_normalized TEXT NOT NULL CHECK (length(email_normalized) > 0),
    organization_role TEXT NOT NULL CHECK (organization_role IN ('admin', 'member')),
    team_id TEXT,
    team_role TEXT CHECK (team_role IN ('owner', 'developer', 'viewer')),
    token_hash TEXT NOT NULL UNIQUE CHECK (token_hash ~ '^[a-f0-9]{64}$'),
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    accepted_at TIMESTAMPTZ,
    accepted_by TEXT,
    revoked_at TIMESTAMPTZ,
    CHECK (expires_at > created_at),
    CHECK (accepted_at IS NULL OR accepted_at >= created_at),
    CHECK (revoked_at IS NULL OR revoked_at >= created_at),
    CHECK ((accepted_at IS NULL) = (accepted_by IS NULL)),
    CHECK ((team_id IS NULL) = (team_role IS NULL)),
    CHECK (accepted_at IS NULL OR revoked_at IS NULL),
    FOREIGN KEY (organization_id, team_id) REFERENCES teams(organization_id, id),
    FOREIGN KEY (organization_id, created_by) REFERENCES organization_memberships(organization_id, user_id),
    FOREIGN KEY (organization_id, accepted_by) REFERENCES organization_memberships(organization_id, user_id)
);

CREATE UNIQUE INDEX invitations_pending_email_unique
    ON invitations(organization_id, email_normalized)
    WHERE accepted_at IS NULL AND revoked_at IS NULL;
CREATE INDEX invitations_pending_created_idx
    ON invitations(organization_id, created_at DESC)
    WHERE accepted_at IS NULL AND revoked_at IS NULL;
