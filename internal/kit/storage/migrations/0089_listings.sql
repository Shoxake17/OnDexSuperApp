-- IJ-0 (ONDEXECOSY-623, EPIC LS 392): e'lonlar dvigateli — birinchi
-- kategoriyalar IshJoy: vakansiya (job.vacancy) va rezyume (job.resume).
-- Uy-joy va avto keyin SHU jadvallarda yangi kategoriya bo'lib qo'shiladi.
--
-- INVARIANT (superapp.md 3.6): foydalanuvchi yozgan e'lon moderatsiyasiz
-- ommaga chiqmaydi: yangi e'lon `pending`, faqat admin `published` qiladi.
-- Telefon raqami bu yerda SAQLANMAYDI (identity modulida); ochish — alohida
-- endpoint, limit va audit bilan (`phone_view`).
--
-- Faqat QO'SHUVCHI: eski kod bu sxemani bilmaydi va ishlayveradi.

CREATE SCHEMA IF NOT EXISTS listings;

CREATE TABLE IF NOT EXISTS listings.listing (
    id            TEXT        PRIMARY KEY,
    category      TEXT        NOT NULL CHECK (category IN ('job.vacancy', 'job.resume')),
    author_id     TEXT        NOT NULL,
    title         TEXT        NOT NULL CHECK (length(title) BETWEEN 3 AND 120),
    body          TEXT        NOT NULL DEFAULT '' CHECK (length(body) <= 5000),
    city          TEXT        NOT NULL CHECK (length(city) BETWEEN 2 AND 60),
    district      TEXT        NOT NULL DEFAULT '' CHECK (length(district) <= 60),
    lat           DOUBLE PRECISION CHECK (lat BETWEEN -90 AND 90),
    lng           DOUBLE PRECISION CHECK (lng BETWEEN -180 AND 180),
    -- so'mda; vakansiyada taklif, rezyumeda kutilgan maosh. NULL = kelishiladi.
    salary_min    BIGINT      CHECK (salary_min >= 0),
    salary_max    BIGINT      CHECK (salary_max >= 0),
    -- kategoriyaga xos maydonlar (ish turi, tajriba, ...): sxemasi Go'da.
    attrs         JSONB       NOT NULL DEFAULT '{}'::jsonb
                  CHECK (jsonb_typeof(attrs) = 'object' AND pg_column_size(attrs) <= 16384),
    show_phone    BOOLEAN     NOT NULL DEFAULT false,
    status        TEXT        NOT NULL DEFAULT 'draft'
                  CHECK (status IN ('draft', 'pending', 'published', 'rejected', 'hidden', 'archived')),
    reject_reason TEXT        NOT NULL DEFAULT '' CHECK (length(reject_reason) <= 500),
    report_count  INT         NOT NULL DEFAULT 0 CHECK (report_count >= 0),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at  TIMESTAMPTZ,
    expires_at    TIMESTAMPTZ,
    CHECK (salary_min IS NULL OR salary_max IS NULL OR salary_min <= salary_max),
    CHECK ((lat IS NULL) = (lng IS NULL))
);

-- Ommaviy ro'yxat: faqat published, kategoriya + shahar bo'yicha, yangisi oldin.
CREATE INDEX IF NOT EXISTS listing_public
    ON listings.listing (category, city, published_at DESC) WHERE status = 'published';
-- Moderatsiya navbati.
CREATE INDEX IF NOT EXISTS listing_pending
    ON listings.listing (created_at) WHERE status = 'pending';
-- "Mening e'lonlarim" va kunlik limit.
CREATE INDEX IF NOT EXISTS listing_author
    ON listings.listing (author_id, created_at DESC);
-- Matn qidiruvi (o'zbek/rus aralash — 'simple' lug'at).
CREATE INDEX IF NOT EXISTS listing_text
    ON listings.listing USING GIN (to_tsvector('simple', title || ' ' || body))
    WHERE status = 'published';

-- Murojaat (nomzod -> vakansiya) va taklif (ish beruvchi -> rezyume).
CREATE TABLE IF NOT EXISTS listings.application (
    id          TEXT        PRIMARY KEY,
    listing_id  TEXT        NOT NULL REFERENCES listings.listing (id),
    kind        TEXT        NOT NULL CHECK (kind IN ('apply', 'offer')),
    from_user   TEXT        NOT NULL,
    to_user     TEXT        NOT NULL,
    message     TEXT        NOT NULL DEFAULT '' CHECK (length(message) <= 1000),
    status      TEXT        NOT NULL DEFAULT 'new'
                CHECK (status IN ('new', 'seen', 'rejected', 'invited', 'withdrawn')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (from_user <> to_user),
    UNIQUE (listing_id, from_user)
);

CREATE INDEX IF NOT EXISTS application_to   ON listings.application (to_user, created_at DESC);
CREATE INDEX IF NOT EXISTS application_from ON listings.application (from_user, created_at DESC);

-- Moderatsiya tarixi — o'zgarmas (kim, nima, nega).
CREATE TABLE IF NOT EXISTS listings.moderation (
    id          BIGSERIAL   PRIMARY KEY,
    listing_id  TEXT        NOT NULL REFERENCES listings.listing (id),
    actor       TEXT        NOT NULL,
    action      TEXT        NOT NULL
                CHECK (action IN ('submit', 'approve', 'reject', 'hide', 'auto_hide', 'restore', 'archive', 'auto_archive')),
    reason      TEXT        NOT NULL DEFAULT '' CHECK (length(reason) <= 500),
    at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS moderation_listing ON listings.moderation (listing_id, at DESC);

-- Shikoyat: bir foydalanuvchi bir e'longa bir marta.
CREATE TABLE IF NOT EXISTS listings.report (
    id          BIGSERIAL   PRIMARY KEY,
    listing_id  TEXT        NOT NULL REFERENCES listings.listing (id),
    reporter    TEXT        NOT NULL,
    reason      TEXT        NOT NULL CHECK (reason IN ('fraud', 'spam', 'offensive', 'wrong_category', 'other')),
    note        TEXT        NOT NULL DEFAULT '' CHECK (length(note) <= 500),
    at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (listing_id, reporter)
);

-- Telefon ochilishi: limit va audit (raqam yig'uvchi botlarga qarshi).
CREATE TABLE IF NOT EXISTS listings.phone_view (
    id          BIGSERIAL   PRIMARY KEY,
    listing_id  TEXT        NOT NULL REFERENCES listings.listing (id),
    viewer      TEXT        NOT NULL,
    at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS phone_view_viewer ON listings.phone_view (viewer, at DESC);
