-- ONDEXECOSY-687: tovar ombor qoldig'i tugasa taom OnDex'da "mavjud emas" (restoran yoqadi).
ALTER TABLE kassa.connection ADD COLUMN IF NOT EXISTS stock_sync BOOLEAN NOT NULL DEFAULT false;
