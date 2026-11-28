-- ONDEXECOSY-507 (MP-1a): bitta egasi — bir nechta biznes.
--
-- Do'kon endi `businesses` jadvalida birinchi darajali yozuv (type='store'):
-- uning turi (qurt | store | pharmacy) shu yerda. Avval tur FAQAT do'kon
-- akkauntida (`users.store_category`) edi — bu "bitta telefon = bitta biznes"
-- degani va restoran egasi do'kon ocholmasdi (admin 409 olardi).
ALTER TABLE businesses ADD COLUMN IF NOT EXISTS category TEXT NOT NULL DEFAULT '';
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS businesses_category_check;
ALTER TABLE businesses ADD CONSTRAINT businesses_category_check
    CHECK (category IN ('', 'qurt', 'store', 'pharmacy'));

-- Eski do'kon akkauntlarini katalogga ko'chirish (legacymigrate'dan keyin
-- yaratilganlari): tashkilot (active) + biznes + egalik a'zoligi. Idempotent:
-- biznesi bor akkaunt qayta ishlanmaydi. ID'lar akkaunt ID'sidan barqaror.
INSERT INTO organizations (id, name, status, owner_user_id, verified_at)
SELECT 'org_' || substr(md5(u.id || ':org'), 1, 20), u.name, 'active', u.id, now()
FROM users u
WHERE u.role = 'store' AND u.deleted_at IS NULL AND u.entity_id <> '' AND length(u.name) BETWEEN 1 AND 200
  AND NOT EXISTS (SELECT 1 FROM businesses b WHERE b.type = 'store' AND b.legacy_entity_id = u.entity_id)
  AND NOT EXISTS (SELECT 1 FROM organizations o WHERE o.owner_user_id = u.id)
ON CONFLICT (id) DO NOTHING;

INSERT INTO memberships (id, user_id, org_id, is_owner, apps, status)
SELECT 'mem_' || substr(md5(o.id || ':owner'), 1, 20), o.owner_user_id, o.id, TRUE, '{}', 'active'
FROM organizations o
JOIN users u ON u.id = o.owner_user_id AND u.role = 'store'
WHERE NOT EXISTS (SELECT 1 FROM memberships m WHERE m.org_id = o.id AND m.is_owner)
ON CONFLICT (id) DO NOTHING;

INSERT INTO businesses (id, org_id, type, legacy_entity_id, name, status, category)
SELECT 'biz_' || substr(md5(u.entity_id || ':store'), 1, 20), o.id, 'store', u.entity_id, u.name, 'active',
       COALESCE(NULLIF(u.store_category, ''), 'store')
FROM users u
JOIN organizations o ON o.owner_user_id = u.id
WHERE u.role = 'store' AND u.deleted_at IS NULL AND u.entity_id <> '' AND length(u.name) BETWEEN 1 AND 200
  AND NOT EXISTS (SELECT 1 FROM businesses b WHERE b.type = 'store' AND b.legacy_entity_id = u.entity_id)
ON CONFLICT (id) DO NOTHING;

-- Mavjud do'kon bizneslarining turi akkauntdan.
UPDATE businesses b SET category = COALESCE(NULLIF(u.store_category, ''), 'store')
FROM users u
WHERE b.type = 'store' AND b.category = '' AND u.role = 'store' AND u.entity_id = b.legacy_entity_id;
