CREATE TABLE shanraq.event_streams (
    topic text PRIMARY KEY,
    head bigint NOT NULL DEFAULT 0,
    floor_seq bigint NOT NULL DEFAULT 0,
    CHECK (head >= floor_seq AND floor_seq >= 0)
);

CREATE TABLE shanraq.outbox (
    topic text NOT NULL REFERENCES shanraq.event_streams(topic),
    seq bigint NOT NULL CHECK (seq > 0),
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (topic, seq)
);

CREATE TABLE shanraq.event_consumers (
    topic text NOT NULL REFERENCES shanraq.event_streams(topic),
    consumer text NOT NULL,
    ack bigint NOT NULL CHECK (ack >= 0),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (topic, consumer)
);

CREATE TABLE shanraq.operation_keys (
    scope text NOT NULL,
    key text NOT NULL,
    fingerprint bytea NOT NULL CHECK (octet_length(fingerprint) = 32),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (scope, key)
);
CREATE INDEX ON shanraq.operation_keys (created_at);
