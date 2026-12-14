-- ONDEXECOSY-690: Poster aksiyasi qoidalari (shart, hafta kuni, soat, sovg'a). NULL - oddiy OnDex aksiyasi.
ALTER TABLE catalog.promotions ADD COLUMN IF NOT EXISTS rules JSONB;
