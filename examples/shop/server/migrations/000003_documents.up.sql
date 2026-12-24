CREATE TABLE shanraq.tea_documents (
    kind text PRIMARY KEY CHECK (kind IN ('privacy','terms')),
    version bigint NOT NULL DEFAULT 1,
    draft text NOT NULL DEFAULT '',
    published text NOT NULL DEFAULT '',
    published_at timestamptz
);
INSERT INTO shanraq.tea_documents(kind) VALUES ('privacy'),('terms');
