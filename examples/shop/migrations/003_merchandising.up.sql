ALTER TABLE products
    ADD COLUMN category text NOT NULL DEFAULT 'Other',
    ADD COLUMN parent_id integer REFERENCES products(id),
    ADD COLUMN variant text NOT NULL DEFAULT 'Standard',
    ADD COLUMN discount integer NOT NULL DEFAULT 0 CHECK (discount BETWEEN 0 AND 90),
    ADD COLUMN photo bytea,
    ADD COLUMN sale_cents integer GENERATED ALWAYS AS
        (greatest(1, (cents * (100 - discount) + 50) / 100)) STORED;
CREATE UNIQUE INDEX product_options ON products (coalesce(parent_id,id), lower(variant));

-- Only enrich the original samples. Keep prices, stock and custom products intact.
UPDATE products SET category=CASE id WHEN 1 THEN 'Black tea' WHEN 2 THEN 'Green tea' ELSE 'Herbal' END,
    variant='100 g', version=version+1
WHERE (id,name) IN ((1,'Morning Assam'),(2,'Jasmine Mist'),(3,'Amber Rooibos'));
INSERT INTO products(name,origin,description,category,parent_id,variant,cents,stock,discount)
    SELECT name,origin,description,category,id,'250 g',2700,4,10 FROM products
    WHERE id=1 AND name='Morning Assam' AND NOT archived AND version=2;

CREATE TABLE storefront (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    name text NOT NULL DEFAULT 'Tea House',
    headline text NOT NULL DEFAULT 'Loose leaf tea',
    intro text NOT NULL DEFAULT 'Single-origin teas and herbal blends. Choose your tin size.',
    accent text NOT NULL DEFAULT 'red' CHECK (accent IN ('red','green','blue','plum')),
    currency text NOT NULL DEFAULT 'USD' CHECK (currency IN ('USD','EUR','GBP','KZT')),
    version bigint NOT NULL DEFAULT 1
);
INSERT INTO storefront DEFAULT VALUES;
