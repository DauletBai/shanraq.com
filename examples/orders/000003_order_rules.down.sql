DROP INDEX customer_name_unique;
ALTER TABLE customers DROP CONSTRAINT customer_name;
ALTER TABLE orders
    DROP CONSTRAINT positive_weight,
    DROP CONSTRAINT positive_amount,
    DROP CONSTRAINT valid_order_key,
    DROP CONSTRAINT order_key;
