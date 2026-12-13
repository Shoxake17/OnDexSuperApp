-- ONDEXECOSY-659: kuryerning "liniyada" holati faqat O'ZI bosganda o'zgaradi.
--
-- Avval bitta `available` ustuni ikki ma'noni tashirdi: "liniyada" va "bo'sh".
-- Kuryer buyurtma olganda available=false bo'lardi va ilova buni
-- "liniyadan chiqdingiz" deb ko'rsatardi; yakun boshqa yo'l bilan bo'lsa
-- kuryer bo'shatilmay qolardi.
--
-- Endi: online - kuryer tanlovi; busy - faol yetkazma bor;
-- available = online AND NOT busy (dispatch so'rovlari o'zgarmaydi,
-- har yozuvda kod shu tenglikni saqlaydi). Faqat QO'SHUVCHI.

ALTER TABLE couriers.couriers ADD COLUMN IF NOT EXISTS online BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE couriers.couriers ADD COLUMN IF NOT EXISTS busy   BOOLEAN NOT NULL DEFAULT false;

UPDATE couriers.couriers c
   SET busy = EXISTS (SELECT 1 FROM orders.orders o
                       WHERE o.courier_id = c.id
                         AND o.status IN ('accepted','preparing','ready','picked_up'));

-- Band kuryer liniyada edi (available=false faqat bandlik tufayli) -
-- liniyada qoldiriladi; bo'sh kuryerda online = available.
UPDATE couriers.couriers SET online = (available OR busy) AND deleted_at IS NULL AND approved;
UPDATE couriers.couriers SET available = online AND NOT busy;