-- ONDEXECOSY-677: yetkazilgan buyurtma cheki Poster'da to'lov bilan yopiladi.
-- Yuborilgan paytdagi to'lov turi va OnDex jami saqlanadi. Faqat QO'SHUVCHI;
-- eski yozuvlarda total_tiyin = 0 - ular yopilmaydi (avvalgidek).

ALTER TABLE kassa.order_push ADD COLUMN IF NOT EXISTS prepaid BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE kassa.order_push ADD COLUMN IF NOT EXISTS total_tiyin BIGINT NOT NULL DEFAULT 0;