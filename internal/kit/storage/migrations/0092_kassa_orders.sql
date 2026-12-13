-- ONDEXECOSY-655/656: OnDex buyurtmalari Poster kassasiga.
--
-- Faqat QO'SHUVCHI. order_push - har buyurtmaning yuborilish holati:
-- PK (provider, order_id) ikki marta yuborishdan himoya qiladi (INSERT ...
-- ON CONFLICT DO NOTHING bilan "egallash"). order_id - orders.orders ga
-- FK EMAS (R6: boshqa modul jadvaliga bog'lanmaydi).

ALTER TABLE kassa.connection ADD COLUMN IF NOT EXISTS orders_from TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS kassa.order_push (
    restaurant_id   TEXT        NOT NULL,
    provider        TEXT        NOT NULL CHECK (provider IN ('poster')),
    order_id        TEXT        NOT NULL,
    order_number    TEXT        NOT NULL DEFAULT '',
    external_id     TEXT        NOT NULL DEFAULT '',
    state           TEXT        NOT NULL CHECK (state IN ('sending','sent','failed','skipped')),
    poster_status   INT         NOT NULL DEFAULT -1,
    attempts        INT         NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ,
    last_error      TEXT        NOT NULL DEFAULT '' CHECK (length(last_error) <= 500),
    warning         TEXT        NOT NULL DEFAULT '' CHECK (length(warning) <= 1000),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, order_id)
);

CREATE INDEX IF NOT EXISTS order_push_restaurant ON kassa.order_push (restaurant_id, provider, created_at DESC);