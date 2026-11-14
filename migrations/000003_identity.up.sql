-- Applied automatically by Repository.InitIdentity. NULL-owned legacy monitors
-- stay private and unscheduled until explicitly claimed with LEGACY_OWNER_*.
CREATE TABLE IF NOT EXISTS owners (
    id BIGSERIAL PRIMARY KEY,
    email TEXT UNIQUE,
    password_hash TEXT,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((email IS NULL AND password_hash IS NULL) OR
           (email IS NOT NULL AND password_hash IS NOT NULL))
);
CREATE TABLE IF NOT EXISTS sessions (
    token_hash TEXT PRIMARY KEY,
    owner_id BIGINT NOT NULL REFERENCES owners(id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_expiry_idx ON sessions(expires_at);
ALTER TABLE websites ADD COLUMN IF NOT EXISTS owner_id BIGINT REFERENCES owners(id) ON DELETE CASCADE;
CREATE INDEX IF NOT EXISTS websites_owner_idx ON websites(owner_id);