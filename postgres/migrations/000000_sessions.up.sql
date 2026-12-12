CREATE TABLE shanraq.accounts (
    username text PRIMARY KEY,
    password_hash text NOT NULL,
    roles jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(roles) = 'array'),
    permissions jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(permissions) = 'array'),
    disabled boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL DEFAULT 1
);

CREATE TABLE shanraq.sessions (
    digest bytea PRIMARY KEY CHECK (octet_length(digest) = 32),
    username text NOT NULL REFERENCES shanraq.accounts ON DELETE CASCADE,
    revision bigint NOT NULL,
    expires_at timestamptz NOT NULL,
    idle_until timestamptz NOT NULL
);
CREATE INDEX sessions_account ON shanraq.sessions (username);
CREATE INDEX sessions_expiry ON shanraq.sessions (idle_until);
