-- ONDEXECOSY-675: menyu qayerda boshqariladi.
--   poster - Poster asosiy (avvalgidek: menyu Poster'dan OnDex'ga);
--   ondex  - OnDex asosiy: OnDex taomlari Poster'da yaratiladi/yangilanadi.
-- Faqat QO'SHUVCHI; mavjud ulanishlar "poster" da qoladi.

ALTER TABLE kassa.connection ADD COLUMN IF NOT EXISTS menu_master TEXT NOT NULL DEFAULT 'poster';

DO $$ BEGIN
    ALTER TABLE kassa.connection ADD CONSTRAINT connection_menu_master_chk CHECK (menu_master IN ('poster', 'ondex'));
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;