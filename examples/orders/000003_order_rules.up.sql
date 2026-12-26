ALTER TABLE orders
    ADD CONSTRAINT order_key UNIQUE (reference),
    ADD CONSTRAINT valid_order_key CHECK (reference ~ '^[A-Z0-9][A-Z0-9-]{0,39}$'),
    ADD CONSTRAINT positive_amount CHECK (usd_cents > 0),
    ADD CONSTRAINT positive_weight CHECK (weight_kg > 0);

ALTER TABLE customers
    ADD CONSTRAINT customer_name CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 100);
CREATE UNIQUE INDEX customer_name_unique ON customers (lower(name));
