CREATE TABLE shanraq.files (
    seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id text UNIQUE NOT NULL CHECK (id ~ '^[0-9a-f]{32}$'),
    username text NOT NULL REFERENCES shanraq.accounts,
    filename text NOT NULL,
    media_type text NOT NULL,
    byte_size bigint NOT NULL CHECK (byte_size BETWEEN 1 AND 67108864),
    is_public boolean NOT NULL,
    width integer NOT NULL,
    height integer NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX files_by_owner ON shanraq.files(username, seq DESC);
