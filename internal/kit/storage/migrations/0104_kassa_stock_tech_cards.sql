-- ONDEXECOSY-693: tex.karta ingredienti tugasa taom ham "mavjud emas" (stock_sync bilan birga).
ALTER TABLE kassa.connection ADD COLUMN IF NOT EXISTS stock_tech_cards BOOLEAN NOT NULL DEFAULT false;
