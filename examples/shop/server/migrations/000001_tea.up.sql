CREATE TABLE shanraq.tea_products (
    id integer PRIMARY KEY,
    name text NOT NULL,
    parent_id integer REFERENCES shanraq.tea_products,
    variant text NOT NULL,
    cents integer NOT NULL CHECK (cents > 0),
    discount integer NOT NULL CHECK (discount BETWEEN 0 AND 90),
    stock integer NOT NULL CHECK (stock >= 0),
    category text NOT NULL,
    origin text NOT NULL,
    description text NOT NULL,
    photo text NOT NULL
);
INSERT INTO shanraq.tea_products VALUES
 (1,'Morning Assam',NULL,'100 g',1200,0,12,'Black tea','India · Black tea','A bold, malty black tea. Steep for 4 minutes at 95°C.','/assam.webp'),
 (2,'Jasmine Mist',NULL,'100 g',1450,0,8,'Green tea','China · Green tea','Delicate green tea scented with jasmine. Steep for 2 minutes at 80°C.','/jasmine.webp'),
 (3,'Amber Rooibos',NULL,'100 g',1050,0,5,'Herbal','South Africa · Herbal','Naturally caffeine-free with a honeyed finish. Steep for 5 minutes at 100°C.','/rooibos.webp');
INSERT INTO shanraq.tea_products
SELECT id+3,name,id,'250 g',price,off_pct,qty,category,origin,description,photo
FROM shanraq.tea_products JOIN (VALUES (1,2700,10,4),(2,3250,0,4),(3,2350,0,3)) v(id,price,off_pct,qty) USING(id);

CREATE TABLE shanraq.tea_addresses (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username text NOT NULL REFERENCES shanraq.accounts ON DELETE CASCADE,
    label text NOT NULL CHECK (length(label) BETWEEN 1 AND 32),
    address text NOT NULL CHECK (length(address) BETWEEN 1 AND 200)
);
CREATE INDEX tea_address_owner ON shanraq.tea_addresses(username,id);
CREATE TABLE shanraq.tea_favorites (
    username text NOT NULL REFERENCES shanraq.accounts ON DELETE CASCADE,
    product integer NOT NULL REFERENCES shanraq.tea_products,
    PRIMARY KEY (username,product)
);
CREATE TABLE shanraq.tea_reviews (
    username text NOT NULL REFERENCES shanraq.accounts ON DELETE CASCADE,
    product integer NOT NULL REFERENCES shanraq.tea_products,
    stars integer NOT NULL CHECK (stars BETWEEN 1 AND 5),
    body text NOT NULL CHECK (length(body) BETWEEN 1 AND 500),
    PRIMARY KEY (username,product)
);
CREATE TABLE shanraq.tea_orders (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username text NOT NULL REFERENCES shanraq.accounts ON DELETE CASCADE,
    request_id uuid NOT NULL,
    request jsonb NOT NULL,
    receipt jsonb NOT NULL,
    status text NOT NULL DEFAULT 'placed' CHECK (status IN ('placed','cancelled','completed')),
    created timestamptz NOT NULL DEFAULT now(),
    UNIQUE (username,request_id)
);
CREATE INDEX tea_order_history ON shanraq.tea_orders(username,id DESC);
