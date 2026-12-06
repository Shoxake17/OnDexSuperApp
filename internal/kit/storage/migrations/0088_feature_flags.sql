-- AS-1.2 (ONDEXECOSY-607, EPIC 600): feature flag'lar.
--
-- Nega: har yangi funksiya (ayniqsa Shaddiy qurgani) prod'ga O'CHIQ holda
-- chiqadi va egasi uni bosqichma-bosqich yoqadi. Muammo bo'lsa flag
-- o'chiriladi — deploy'siz, soniyalarda (ishlagan holatga qaytish).
--
-- Xavfsiz standart: flag yo'q yoki o'chiq = funksiya O'CHIQ.
-- Faqat QO'SHUVCHI migratsiya: eski kod bu jadvallarni bilmaydi va
-- ularsiz ishlayveradi (orqaga qaytarish xavfsiz).

CREATE SCHEMA IF NOT EXISTS flags;

CREATE TABLE IF NOT EXISTS flags.flag (
    key              TEXT        PRIMARY KEY
                     CHECK (key ~ '^[a-z][a-z0-9_.-]{1,63}$'),
    description      TEXT        NOT NULL DEFAULT '',
    enabled          BOOLEAN     NOT NULL DEFAULT false,
    -- 0..100: yoqilganda foydalanuvchi/biznesning necha foiziga.
    rollout_percent  INT         NOT NULL DEFAULT 0
                     CHECK (rollout_percent BETWEEN 0 AND 100),
    allow_businesses TEXT[]      NOT NULL DEFAULT '{}',
    deny_businesses  TEXT[]      NOT NULL DEFAULT '{}',
    allow_users      TEXT[]      NOT NULL DEFAULT '{}',
    -- true: ilovalarga /config/flags orqali ko'rinadi; false: faqat server.
    public           BOOLEAN     NOT NULL DEFAULT false,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by       TEXT        NOT NULL DEFAULT ''
);

-- Har o'zgarish — o'zgarmas tarix (kim, qachon, oldin/keyin).
CREATE TABLE IF NOT EXISTS flags.audit (
    id      BIGSERIAL   PRIMARY KEY,
    key     TEXT        NOT NULL,
    actor   TEXT        NOT NULL,
    reason  TEXT        NOT NULL DEFAULT '',
    before  JSONB,
    after   JSONB       NOT NULL,
    at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS audit_key_at ON flags.audit (key, at DESC);
