ALTER TABLE shanraq.tea_orders DROP CONSTRAINT tea_orders_status_check,
    ADD CHECK (status IN ('placed','processing','completed','cancelled','refunded'));

CREATE TABLE shanraq.tea_payment_events (
    order_id bigint NOT NULL REFERENCES shanraq.tea_orders ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('due','captured','void','refunded')),
    amount_cents bigint NOT NULL CHECK (amount_cents > 0),
    actor text,
    reason text NOT NULL DEFAULT '',
    created timestamptz DEFAULT clock_timestamp(),
    PRIMARY KEY (order_id,kind)
);

-- Old receipts establish the initial event, but not the time or actor of later changes.
INSERT INTO shanraq.tea_payment_events(order_id,kind,amount_cents,created)
SELECT id, CASE receipt->>'payment' WHEN 'card' THEN 'captured' ELSE 'due' END,
       (receipt->>'total_cents')::bigint, created
FROM shanraq.tea_orders WHERE receipt->>'payment' IN ('card','on_receipt');

INSERT INTO shanraq.tea_payment_events(order_id,kind,amount_cents,reason,created)
SELECT id, CASE WHEN status='completed' THEN 'captured'
                WHEN receipt->>'payment'='card' THEN 'refunded' ELSE 'void' END,
       (receipt->>'total_cents')::bigint,
       CASE WHEN status='cancelled' THEN 'cancelled' ELSE '' END, NULL
FROM shanraq.tea_orders
WHERE (status='cancelled' AND receipt->>'payment' IN ('card','on_receipt'))
   OR (status='completed' AND receipt->>'payment'='on_receipt');
