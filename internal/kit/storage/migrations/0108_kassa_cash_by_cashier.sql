-- ONDEXECOSY-704: naqd buyurtma chekini kassir yopadi (fiskal chek kassa terminalida).
ALTER TABLE kassa.connection ADD COLUMN IF NOT EXISTS cash_by_cashier BOOLEAN NOT NULL DEFAULT false;
