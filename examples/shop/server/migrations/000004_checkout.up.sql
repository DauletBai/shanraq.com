CREATE TABLE shanraq.tea_checkout (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    version bigint NOT NULL DEFAULT 1,
    settings jsonb NOT NULL
);
INSERT INTO shanraq.tea_checkout(settings) VALUES
('{"pickup":true,"address":"10 Market Square","delivery":true,"fee_cents":450,"free_from_cents":3500,"days":3,"card":true,"on_receipt":true}');
