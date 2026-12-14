-- ONDEXECOSY-680: kassada (Poster'da) to'g'ridan-to'g'ri urilgan, yopilgan
-- cheklar - restoran statistikasida "Kassa sotuvlari". OnDex buyurtmasidan
-- ochilgan cheklar YOZILMAYDI (ikki marta sanalmasin). Pul tiyinda.

CREATE TABLE IF NOT EXISTS kassa.pos_sale (
    restaurant_id  TEXT        NOT NULL,
    provider       TEXT        NOT NULL,
    transaction_id TEXT        NOT NULL,
    closed_at      TIMESTAMPTZ NOT NULL,
    service_mode   INT         NOT NULL DEFAULT 0,
    cash_tiyin     BIGINT      NOT NULL DEFAULT 0,
    card_tiyin     BIGINT      NOT NULL DEFAULT 0,
    other_tiyin    BIGINT      NOT NULL DEFAULT 0,
    PRIMARY KEY (restaurant_id, provider, transaction_id)
);

CREATE INDEX IF NOT EXISTS pos_sale_restaurant_closed_idx ON kassa.pos_sale (restaurant_id, provider, closed_at);