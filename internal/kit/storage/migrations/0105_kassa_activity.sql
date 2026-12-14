-- ONDEXECOSY-696: Poster kassa faoliyati (smena, moliya, ta'minot, aksiya, hisobdan chiqarish) - tur -> oxirgi webhook vaqti.
ALTER TABLE kassa.connection ADD COLUMN IF NOT EXISTS activity JSONB NOT NULL DEFAULT '{}'::jsonb;
