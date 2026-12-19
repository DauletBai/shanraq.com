ALTER TABLE products
    ADD COLUMN description text NOT NULL DEFAULT '',
    ADD COLUMN archived boolean NOT NULL DEFAULT false,
    ADD COLUMN version bigint NOT NULL DEFAULT 1;
CREATE SEQUENCE shop_product_id START WITH 4 OWNED BY products.id;
SELECT setval('shop_product_id', GREATEST(3, max(id))) FROM products;
ALTER TABLE products ALTER COLUMN id SET DEFAULT nextval('shop_product_id');
UPDATE products SET description = CASE id
    WHEN 1 THEN 'A bold, malty black tea from Assam. Steep for 4 minutes at 95°C and enjoy with a splash of milk.'
    WHEN 2 THEN 'Delicate green tea scented with jasmine flowers. Steep for 2 minutes at 80°C for a light floral finish.'
    WHEN 3 THEN 'Naturally caffeine-free rooibos with a honeyed finish. Steep for 5 minutes at 100°C.'
END WHERE id BETWEEN 1 AND 3;
ALTER TABLE orders
    ADD COLUMN customer text REFERENCES shanraq.accounts(username),
    ADD COLUMN delivery text NOT NULL DEFAULT 'Store pickup' CHECK (delivery IN ('Store pickup','Demo delivery')),
    ADD COLUMN status text NOT NULL DEFAULT 'placed' CHECK (status IN ('placed','processing','completed','cancelled'));
CREATE INDEX orders_by_customer ON orders(customer, id DESC);
ALTER TABLE order_lines ADD COLUMN product_name text;
UPDATE order_lines l SET product_name=p.name FROM products p WHERE p.id=l.product_id;
ALTER TABLE order_lines ALTER COLUMN product_name SET NOT NULL;
