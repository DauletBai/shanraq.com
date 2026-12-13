CREATE TABLE shanraq.rate_limits (
    digest bytea PRIMARY KEY CHECK (octet_length(digest) = 32),
    full_at_us bigint NOT NULL
);
CREATE INDEX ON shanraq.rate_limits (full_at_us);

-- Store the next full-bucket time in microseconds on the database clock.
-- A rejected request holds the row lock without rewriting the row.
CREATE FUNCTION shanraq.take_rate_limit(k bytea, step_us bigint, capacity_us bigint)
RETURNS TABLE (allowed boolean, debt_us bigint)
LANGUAGE plpgsql AS $limit$
DECLARE
    stamp bigint := (extract(epoch FROM statement_timestamp()) * 1000000)::bigint;
    deadline bigint;
BEGIN
    INSERT INTO shanraq.rate_limits AS b (digest, full_at_us)
    VALUES (k, stamp + step_us)
    ON CONFLICT (digest) DO UPDATE
        SET full_at_us = greatest(b.full_at_us, stamp) + step_us
        WHERE b.full_at_us <= stamp + capacity_us - step_us
    RETURNING full_at_us INTO deadline;
    allowed := FOUND;
    IF NOT allowed THEN
        SELECT full_at_us INTO STRICT deadline FROM shanraq.rate_limits WHERE digest = k;
    END IF;
    debt_us := deadline - stamp;
    RETURN NEXT;
END;
$limit$;
