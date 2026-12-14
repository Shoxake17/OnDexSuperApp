-- ONDEXECOSY-683: taom qo'shimchalari guruhlari (JSON: guruh -> variantlar).
-- Faqat QO'SHUVCHI; mavjud taomlar qo'shimchasiz ([]). Buyurtma qatorlari
-- (orders.items JSONB) tanlangan qo'shimchalarni o'zida saqlaydi.

ALTER TABLE catalog.products ADD COLUMN IF NOT EXISTS modifiers JSONB NOT NULL DEFAULT '[]'::jsonb;