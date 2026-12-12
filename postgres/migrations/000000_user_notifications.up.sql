CREATE TABLE shanraq.notifications (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username text NOT NULL REFERENCES shanraq.accounts ON DELETE CASCADE,
    event_key text NOT NULL,
    subject text NOT NULL,
    body text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    read_at timestamptz,
    emailed_at timestamptz,
    UNIQUE(username, event_key)
);
CREATE INDEX notifications_recent ON shanraq.notifications(username, id DESC);
