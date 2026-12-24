ALTER TABLE shanraq.tea_products
    ADD COLUMN listing jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN gallery1 bytea,
    ADD COLUMN gallery2 bytea,
    ADD COLUMN gallery3 bytea;
