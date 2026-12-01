ALTER TABLE users ADD COLUMN email TEXT CHECK (email IS NULL OR length(email) <= 320);
ALTER TABLE users ADD COLUMN email_verified_at TIMESTAMPTZ;
ALTER TABLE users ADD CONSTRAINT users_email_verification_pair
    CHECK ((email IS NULL) = (email_verified_at IS NULL));
