CREATE TABLE shanraq.tea_customer_rates (
    username text PRIMARY KEY REFERENCES shanraq.accounts ON DELETE CASCADE,
    percent integer NOT NULL CHECK (percent BETWEEN 0 AND 50),
    version bigint NOT NULL DEFAULT 1
);
