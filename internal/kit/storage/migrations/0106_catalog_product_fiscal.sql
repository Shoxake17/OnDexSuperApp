-- ONDEXECOSY-701: taomning o'z fiskal kodlari (MXIK/IKPU va qadoq kodi). Bo'sh = kassa standarti.
ALTER TABLE catalog.products ADD COLUMN IF NOT EXISTS fiscal_mxik TEXT NOT NULL DEFAULT '';
ALTER TABLE catalog.products ADD COLUMN IF NOT EXISTS fiscal_package_code TEXT NOT NULL DEFAULT '';
