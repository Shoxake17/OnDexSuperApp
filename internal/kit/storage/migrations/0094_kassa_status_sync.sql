-- ONDEXECOSY-660: Poster <-> OnDex to'liq holat sinxroni.
-- Faqat QO'SHUVCHI: Poster chek ID'si, chek bosqichi va holati, OnDex'dan
-- yozilgan oxirgi bosqich (40/50) va kuzatuv tugaganini bildiruvchi belgi.

ALTER TABLE kassa.order_push ADD COLUMN IF NOT EXISTS transaction_id TEXT    NOT NULL DEFAULT '';
ALTER TABLE kassa.order_push ADD COLUMN IF NOT EXISTS poster_stage   INT     NOT NULL DEFAULT 0;
ALTER TABLE kassa.order_push ADD COLUMN IF NOT EXISTS check_status   INT     NOT NULL DEFAULT 0;
ALTER TABLE kassa.order_push ADD COLUMN IF NOT EXISTS pushed_stage   INT     NOT NULL DEFAULT 0;
ALTER TABLE kassa.order_push ADD COLUMN IF NOT EXISTS done           BOOLEAN NOT NULL DEFAULT false;

-- Avval Poster'da qabul/bekor qilinganlar kuzatuvdan chiqqan edi.
UPDATE kassa.order_push SET done = true WHERE poster_status = 7;

CREATE INDEX IF NOT EXISTS order_push_open ON kassa.order_push (restaurant_id, provider, created_at)
    WHERE state = 'sent' AND NOT done;