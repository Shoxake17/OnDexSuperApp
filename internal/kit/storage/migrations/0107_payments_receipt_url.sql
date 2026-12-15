-- ONDEXECOSY-702: fiskal chek havolasi (Multicard callback receipt_url). Mijozga ko'rsatiladi.
ALTER TABLE payments.payments ADD COLUMN IF NOT EXISTS receipt_url TEXT NOT NULL DEFAULT '';
