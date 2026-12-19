CREATE TABLE IF NOT EXISTS products (
    id integer PRIMARY KEY,
    name text NOT NULL,
    origin text NOT NULL,
    cents integer NOT NULL CHECK (cents BETWEEN 1 AND 1000000),
    stock integer NOT NULL CHECK (stock >= 0)
);
INSERT INTO products VALUES
    (1, 'Morning Assam', 'India · Black tea', 1200, 12),
    (2, 'Jasmine Mist', 'China · Green tea', 1450, 8),
    (3, 'Amber Rooibos', 'South Africa · Herbal', 1050, 5)
ON CONFLICT (id) DO NOTHING;
CREATE TABLE IF NOT EXISTS orders (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    request_id uuid UNIQUE NOT NULL,
    total_cents bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS order_lines (
    order_id bigint NOT NULL REFERENCES orders,
    product_id integer NOT NULL REFERENCES products,
    quantity integer NOT NULL CHECK (quantity BETWEEN 1 AND 20),
    cents integer NOT NULL CHECK (cents > 0),
    PRIMARY KEY (order_id, product_id)
);
