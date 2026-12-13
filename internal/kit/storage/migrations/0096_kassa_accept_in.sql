-- ONDEXECOSY-673: buyurtma qayerda qabul qilinadi.
--   poster - onlayn buyurtma bo'lib tushadi, kassir Poster'da qabul qiladi;
--   ondex  - restoran OnDex panelida qabul qilganda Poster'da tayyor
--            (qabul qilingan) chek yaratiladi.
-- Faqat QO'SHUVCHI; mavjud ulanishlar "poster" da qoladi.

ALTER TABLE kassa.connection ADD COLUMN IF NOT EXISTS accept_in TEXT NOT NULL DEFAULT 'poster';

DO $$ BEGIN
    ALTER TABLE kassa.connection ADD CONSTRAINT connection_accept_in_chk CHECK (accept_in IN ('poster', 'ondex'));
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;