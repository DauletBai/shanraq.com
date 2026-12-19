ALTER TABLE products ADD COLUMN low_stock integer NOT NULL DEFAULT 3
    CHECK (low_stock BETWEEN 0 AND 1000000);
CREATE INDEX orders_by_date ON orders(created_at);

-- Record actual changes in the same transaction as checkout, cancellation or editing.
CREATE TABLE stock_changes (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    product_id integer NOT NULL REFERENCES products(id),
    previous integer NOT NULL,
    current_stock integer NOT NULL,
    changed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX stock_changes_by_product ON stock_changes(product_id,id DESC);
CREATE FUNCTION log_stock_change() RETURNS trigger LANGUAGE plpgsql AS $body$
BEGIN
    INSERT INTO stock_changes(product_id,previous,current_stock) VALUES (NEW.id,OLD.stock,NEW.stock);
    RETURN NULL;
END;
$body$;
CREATE TRIGGER product_stock_changed AFTER UPDATE OF stock ON products
    FOR EACH ROW WHEN (OLD.stock <> NEW.stock) EXECUTE FUNCTION log_stock_change();
