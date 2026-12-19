-- Add larger tins only for untouched sample products with no existing variants.
INSERT INTO products(name,origin,description,category,parent_id,variant,cents,stock)
SELECT p.name,p.origin,p.description,p.category,p.id,'250 g',sample.price,sample.stock
FROM products p
JOIN (VALUES (2,'Jasmine Mist',3250,4), (3,'Amber Rooibos',2350,3))
    AS sample(id,name,price,stock) ON p.id=sample.id AND p.name=sample.name
WHERE p.parent_id IS NULL AND p.variant='100 g' AND p.version=2 AND NOT p.archived
  AND NOT EXISTS (SELECT FROM products child WHERE child.parent_id=p.id)
ORDER BY p.id;
