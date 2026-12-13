-- ONDEXECOSY-654: Poster avtomatik sinxroni va rasm nusxalari.
--
-- Faqat QO'SHUVCHI: eski kod bu ustunlarni bilmaydi va ularsiz ishlaydi.
--  - connection.business_id: avtomatik sinxron flag'ni biznes bo'yicha
--    tekshiradi. Eski qatorda bo'sh - restoran panelni ochganda to'ldiriladi
--    (boshqa modul jadvaliga SQL'da tegilmaydi - R6).
--  - product_map.photo_src/photo_url: Poster rasmi qaysi manbadan qaysi
--    nusxaga ko'chirilgan. Manba o'zgarsa qayta ko'chiriladi; katalogdagi
--    rasm photo_url ga teng bo'lmasa - restoran o'zinikini qo'ygan, tegilmaydi.

ALTER TABLE kassa.connection  ADD COLUMN IF NOT EXISTS business_id TEXT NOT NULL DEFAULT '';
ALTER TABLE kassa.product_map ADD COLUMN IF NOT EXISTS photo_src   TEXT NOT NULL DEFAULT '';
ALTER TABLE kassa.product_map ADD COLUMN IF NOT EXISTS photo_url   TEXT NOT NULL DEFAULT '';