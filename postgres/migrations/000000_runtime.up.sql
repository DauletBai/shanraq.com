CREATE TABLE shanraq.tokens (
    digest bytea PRIMARY KEY CHECK (octet_length(digest) = 32),
    subject text NOT NULL CHECK (subject <> ''),
    permissions jsonb NOT NULL CHECK (jsonb_typeof(permissions) = 'array'),
    expires_at timestamptz NOT NULL
);
CREATE INDEX ON shanraq.tokens (expires_at);

CREATE TABLE shanraq.jobs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind text NOT NULL CHECK (kind <> ''),
    payload jsonb NOT NULL,
    dedup_key text UNIQUE,
    available_at timestamptz NOT NULL,
    state text NOT NULL DEFAULT 'ready' CHECK (state IN ('ready','running','done','failed')),
    attempts integer NOT NULL DEFAULT 0,
    max_attempts integer NOT NULL CHECK (max_attempts BETWEEN 1 AND 100),
    created_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz
);
CREATE INDEX jobs_due ON shanraq.jobs (available_at,id) WHERE state IN ('ready','running');
