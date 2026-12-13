CREATE TABLE shanraq.cache_entries (
    key text PRIMARY KEY,
    value bytea NOT NULL,
    tags jsonb NOT NULL CHECK (jsonb_typeof(tags) = 'array'),
    expires_at timestamptz NOT NULL
);
CREATE INDEX ON shanraq.cache_entries (expires_at);
CREATE INDEX ON shanraq.cache_entries USING gin (tags);
