ALTER TABLE shanraq.accounts
    ADD COLUMN email text NOT NULL DEFAULT '',
    ADD COLUMN totp_key text NOT NULL DEFAULT '',
    ADD COLUMN totp_step bigint NOT NULL DEFAULT 0,
    ADD COLUMN rescue_hash text NOT NULL DEFAULT '';

ALTER TABLE shanraq.sessions
    ADD COLUMN device_id text NOT NULL DEFAULT gen_random_uuid()::text UNIQUE,
    ADD COLUMN device_label text NOT NULL DEFAULT 'Browser',
    ADD COLUMN started_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN last_seen timestamptz NOT NULL DEFAULT now();

CREATE TABLE shanraq.account_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username text NOT NULL REFERENCES shanraq.accounts ON DELETE CASCADE,
    action text NOT NULL,
    occurred_at timestamptz NOT NULL
);
CREATE INDEX account_events_recent ON shanraq.account_events(username, id DESC);
CREATE INDEX account_events_time ON shanraq.account_events(occurred_at);
