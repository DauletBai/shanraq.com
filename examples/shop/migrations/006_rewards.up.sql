CREATE TABLE promotions (
    code text PRIMARY KEY CHECK (code ~ '^[A-Z0-9_-]{3,24}$'),
    percent integer NOT NULL CHECK (percent BETWEEN 1 AND 90),
    minimum_cents integer NOT NULL CHECK (minimum_cents BETWEEN 0 AND 1000000),
    expires date NOT NULL,
    active boolean NOT NULL DEFAULT true
);
ALTER TABLE orders
    ADD COLUMN promo text NOT NULL DEFAULT '',
    ADD COLUMN percent integer NOT NULL DEFAULT 0 CHECK (percent BETWEEN 0 AND 90),
    ADD COLUMN discount_cents bigint NOT NULL DEFAULT 0 CHECK (discount_cents >= 0),
    ADD COLUMN redeemed integer NOT NULL DEFAULT 0 CHECK (redeemed >= 0);
ALTER TABLE order_lines ADD COLUMN savings integer NOT NULL DEFAULT 0
    CHECK (savings BETWEEN 0 AND quantity*cents);

CREATE TABLE rewards (
    customer text PRIMARY KEY REFERENCES shanraq.accounts(username),
    spent bigint NOT NULL DEFAULT 0 CHECK (spent >= 0),
    points bigint NOT NULL DEFAULT 0 CHECK (points >= 0)
);
-- Credit existing completed purchases once, rounding down per order.
INSERT INTO rewards(customer,spent,points)
    SELECT customer,sum(total_cents),sum(total_cents/100)
    FROM orders WHERE status='completed' AND customer IS NOT NULL GROUP BY customer;
