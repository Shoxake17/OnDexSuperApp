-- kassa: restoranning o'z kassa tizimi bilan integratsiyasi - Poster, keyin iiko
-- (ONDEXECOSY-215/232). Faqat QO'SHUVCHI: eski kod bu sxemani bilmaydi va ishlayveradi.

CREATE SCHEMA IF NOT EXISTS kassa;

-- Restoranning kassa ulanishi (provayder bo'yicha bitta).
-- token_enc - AES-256-GCM (secretstore, kalit SECRETS_ENC_KEY bazadan TASHQARIDA).
CREATE TABLE IF NOT EXISTS kassa.connection (
    restaurant_id TEXT        NOT NULL,
    provider      TEXT        NOT NULL CHECK (provider IN ('poster')),
    account       TEXT        NOT NULL DEFAULT '',
    token_enc     TEXT        NOT NULL,
    token_masked  TEXT        NOT NULL DEFAULT '',
    spot_id       TEXT        NOT NULL DEFAULT '',
    spot_name     TEXT        NOT NULL DEFAULT '',
    last_sync_at  TIMESTAMPTZ,
    last_error    TEXT        NOT NULL DEFAULT '' CHECK (length(last_error) <= 500),
    last_sync     JSONB       NOT NULL DEFAULT '{}',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (restaurant_id, provider)
);

-- Kassadagi taom ID -> OnDex katalog taomi ID.
CREATE TABLE IF NOT EXISTS kassa.product_map (
    restaurant_id TEXT NOT NULL,
    provider      TEXT NOT NULL,
    external_id   TEXT NOT NULL,
    product_id    TEXT NOT NULL,
    PRIMARY KEY (restaurant_id, provider, external_id)
);
