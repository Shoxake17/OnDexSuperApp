-- ONDEXECOSY-684: OnDex Poster ilovasi (OAuth) va webhook voqealari navbati.
-- Faqat QO'SHUVCHI: eski kod yangi ustunlarni bilmaydi va ishlayveradi.

ALTER TABLE kassa.connection ADD COLUMN IF NOT EXISTS app_linked BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE kassa.connection ADD COLUMN IF NOT EXISTS account_login TEXT NOT NULL DEFAULT ''
    CHECK (length(account_login) <= 128);
ALTER TABLE kassa.connection ADD COLUMN IF NOT EXISTS last_webhook_at TIMESTAMPTZ;

-- Poster'dan kelgan voqealar: imzo tekshirilgach yoziladi, ishlov keyin.
-- Takror (Poster 200 olmasa qayta yuboradi) - unikal indeks bilan to'siladi.
CREATE TABLE IF NOT EXISTS kassa.poster_event (
    id             BIGSERIAL   PRIMARY KEY,
    account_number TEXT        NOT NULL,
    account        TEXT        NOT NULL DEFAULT '',
    object         TEXT        NOT NULL,
    object_id      TEXT        NOT NULL DEFAULT '',
    action         TEXT        NOT NULL,
    data           TEXT        NOT NULL DEFAULT '' CHECK (length(data) <= 4000),
    sent_at        TIMESTAMPTZ NOT NULL,
    received_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    processed_at   TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS poster_event_dedup
    ON kassa.poster_event (account_number, object, object_id, action, sent_at);
CREATE INDEX IF NOT EXISTS poster_event_pending
    ON kassa.poster_event (id) WHERE processed_at IS NULL;