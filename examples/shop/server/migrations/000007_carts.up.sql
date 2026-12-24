-- Retain an empty row after checkout so old tabs cannot reuse its version.
CREATE TABLE shanraq.tea_carts (
    username text PRIMARY KEY REFERENCES shanraq.accounts ON DELETE CASCADE,
    version bigint NOT NULL CHECK (version > 0),
    lines jsonb NOT NULL CHECK (jsonb_typeof(lines) = 'array' AND jsonb_array_length(lines) <= 20)
);
