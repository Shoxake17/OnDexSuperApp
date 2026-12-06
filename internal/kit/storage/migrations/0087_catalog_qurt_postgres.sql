-- DB-1 (egasi qarori 2026-12-04): OnDex ekotizimida BITTA baza - PostgreSQL.
--
-- Avval katalog (restoran, menyu, aksiya, kafe kitoblari) va qurt (mahsulot,
-- buyurtma) MongoDB'da edi. Ular endi o'z modul sxemalarida:
--   catalog.restaurants / products / promotions / books
--   qurt.products / orders
-- Ma'lumot birinchi ishga tushishda Mongo'dan BIR MARTA ko'chiriladi
-- (catalog.import_log belgisi), keyin Mongo butunlay olib tashlanadi.
--
-- Ichki tuzilmalar (ish vaqti, to'lov usullari, olib ketish sozlamalari,
-- buyurtma qatorlari, manzil, holat tarixi) JSONB: ular doim butun holda
-- o'qiladi/yoziladi va ichidan qidirilmaydi.
--
-- Mahsulot -> restoran FOREIGN KEY ATAYLAB yo'q: Mongo'da ham yo'q edi va
-- restoranni o'chirish taomlarini o'zi o'chiradi (DeleteRestaurant).

CREATE SCHEMA IF NOT EXISTS catalog;
CREATE SCHEMA IF NOT EXISTS qurt;

CREATE TABLE IF NOT EXISTS catalog.restaurants (
    id                         TEXT PRIMARY KEY,
    name                       TEXT NOT NULL DEFAULT '',
    address                    TEXT NOT NULL DEFAULT '',
    lat                        DOUBLE PRECISION NOT NULL DEFAULT 0,
    lng                        DOUBLE PRECISION NOT NULL DEFAULT 0,
    open                       BOOLEAN NOT NULL DEFAULT FALSE,
    logo_url                   TEXT NOT NULL DEFAULT '',
    cover_url                  TEXT NOT NULL DEFAULT '',
    tags                       TEXT NOT NULL DEFAULT '',
    kind                       TEXT NOT NULL DEFAULT '',
    description                TEXT NOT NULL DEFAULT '',
    working_hours              JSONB,
    payment_methods            JSONB,
    pickup                     JSONB,
    rating                     DOUBLE PRECISION NOT NULL DEFAULT 0,
    rating_count               INTEGER NOT NULL DEFAULT 0,
    eta_min_minutes            INTEGER NOT NULL DEFAULT 0,
    eta_max_minutes            INTEGER NOT NULL DEFAULT 0,
    multicard_store_id         TEXT NOT NULL DEFAULT '',
    multicard_app_id           TEXT NOT NULL DEFAULT '',
    multicard_secret_enc       TEXT NOT NULL DEFAULT '',
    multicard_store_title      TEXT NOT NULL DEFAULT '',
    multicard_account_masked   TEXT NOT NULL DEFAULT '',
    multicard_tax_mxik         TEXT NOT NULL DEFAULT '',
    multicard_tax_package_code TEXT NOT NULL DEFAULT '',
    scene_3d_url               TEXT NOT NULL DEFAULT '',
    scene_3d_sha256            TEXT NOT NULL DEFAULT '',
    scene_3d_bytes             BIGINT NOT NULL DEFAULT 0,
    updated_at                 TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS catalog_restaurants_name ON catalog.restaurants (name);

CREATE TABLE IF NOT EXISTS catalog.products (
    id                    TEXT PRIMARY KEY,
    restaurant_id         TEXT NOT NULL DEFAULT '',
    name                  TEXT NOT NULL DEFAULT '',
    category              TEXT NOT NULL DEFAULT '',
    price_tiyin           BIGINT NOT NULL DEFAULT 0,
    discount_price_tiyin  BIGINT NOT NULL DEFAULT 0,
    wholesale_price_tiyin BIGINT NOT NULL DEFAULT 0,
    stock                 INTEGER NOT NULL DEFAULT 0,
    weight                DOUBLE PRECISION NOT NULL DEFAULT 0,
    weight_unit           TEXT NOT NULL DEFAULT '',
    description           TEXT NOT NULL DEFAULT '',
    prep_time_text        TEXT NOT NULL DEFAULT '',
    image_url             TEXT NOT NULL DEFAULT '',
    available             BOOLEAN NOT NULL DEFAULT FALSE,
    model_3d_url          TEXT NOT NULL DEFAULT '',
    model_3d_status       TEXT NOT NULL DEFAULT '',
    model_3d_task_id      TEXT NOT NULL DEFAULT '',
    -- Qidiruv uchun: catalog.NormalizeForSearch natijasi (faqat harf/raqam,
    -- kichik harf) - Go yozish paytida hisoblaydi.
    search_name           TEXT NOT NULL DEFAULT '',
    search_category       TEXT NOT NULL DEFAULT '',
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS catalog_products_restaurant ON catalog.products (restaurant_id, name);
CREATE INDEX IF NOT EXISTS catalog_products_available ON catalog.products (name) WHERE available;

CREATE TABLE IF NOT EXISTS catalog.promotions (
    id                        TEXT PRIMARY KEY,
    restaurant_id             TEXT NOT NULL DEFAULT '',
    name                      TEXT NOT NULL DEFAULT '',
    description               TEXT NOT NULL DEFAULT '',
    type                      TEXT NOT NULL DEFAULT '',
    discount_unit             TEXT NOT NULL DEFAULT '',
    discount_value            BIGINT NOT NULL DEFAULT 0,
    min_order_amount_tiyin    BIGINT NOT NULL DEFAULT 0,
    max_discount_amount_tiyin BIGINT NOT NULL DEFAULT 0,
    start_at                  TIMESTAMPTZ NOT NULL DEFAULT 'epoch',
    end_at                    TIMESTAMPTZ NOT NULL DEFAULT 'epoch',
    indefinite                BOOLEAN NOT NULL DEFAULT FALSE,
    active                    BOOLEAN NOT NULL DEFAULT FALSE,
    applies_to_products       BOOLEAN NOT NULL DEFAULT FALSE,
    applies_to_orders         BOOLEAN NOT NULL DEFAULT FALSE,
    applies_to_categories     BOOLEAN NOT NULL DEFAULT FALSE,
    target_product_ids        TEXT[] NOT NULL DEFAULT '{}',
    target_categories         TEXT[] NOT NULL DEFAULT '{}',
    min_previous_orders       BIGINT NOT NULL DEFAULT 0,
    usage_count               BIGINT NOT NULL DEFAULT 0,
    sales_total_tiyin         BIGINT NOT NULL DEFAULT 0,
    image_url                 TEXT NOT NULL DEFAULT '',
    created_at                TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS catalog_promotions_restaurant ON catalog.promotions (restaurant_id, created_at DESC);

CREATE TABLE IF NOT EXISTS catalog.books (
    id            TEXT PRIMARY KEY,
    restaurant_id TEXT NOT NULL DEFAULT '',
    title         TEXT NOT NULL DEFAULT '',
    author        TEXT NOT NULL DEFAULT '',
    cover_url     TEXT NOT NULL DEFAULT '',
    pdf_url       TEXT NOT NULL DEFAULT '',
    text          TEXT NOT NULL DEFAULT '',
    pages         TEXT[] NOT NULL DEFAULT '{}',
    active        BOOLEAN NOT NULL DEFAULT FALSE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS catalog_books_restaurant ON catalog.books (restaurant_id, title);

-- Bir martalik ko'chirishlar jurnali (masalan 'mongo-catalog'): qayta
-- ishga tushishda takrorlanmaydi (Postgres'da o'chirilgan yozuv Mongo'dan
-- qaytib kelmasin).
CREATE TABLE IF NOT EXISTS catalog.import_log (
    name    TEXT PRIMARY KEY,
    done_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    details JSONB
);

CREATE TABLE IF NOT EXISTS qurt.products (
    id              TEXT PRIMARY KEY,
    store_id        TEXT NOT NULL,
    external_id     TEXT NOT NULL,
    name            TEXT NOT NULL DEFAULT '',
    description     TEXT NOT NULL DEFAULT '',
    composition     TEXT NOT NULL DEFAULT '',
    category        TEXT NOT NULL DEFAULT '',
    price_tiyin     BIGINT NOT NULL DEFAULT 0,
    wholesale_tiyin BIGINT NOT NULL DEFAULT 0,
    weight_grams    INTEGER NOT NULL DEFAULT 0,
    image_url       TEXT NOT NULL DEFAULT '',
    available       BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    stock           INTEGER NOT NULL DEFAULT 0,
    reserved        INTEGER NOT NULL DEFAULT 0,
    -- POS qayta yuborsa takrorlanmasin (Mongo'dagi unique indeks bilan bir xil).
    UNIQUE (store_id, external_id)
);
CREATE INDEX IF NOT EXISTS qurt_products_list ON qurt.products (store_id, available, category);

CREATE TABLE IF NOT EXISTS qurt.orders (
    id                  TEXT PRIMARY KEY,
    number              TEXT NOT NULL DEFAULT '',
    group_id            TEXT NOT NULL DEFAULT '',
    customer_id         TEXT NOT NULL DEFAULT '',
    store_id            TEXT NOT NULL DEFAULT '',
    store_name          TEXT NOT NULL DEFAULT '',
    items               JSONB NOT NULL DEFAULT '[]',
    subtotal_tiyin      BIGINT NOT NULL DEFAULT 0,
    delivery_fee_tiyin  BIGINT NOT NULL DEFAULT 0,
    total_tiyin         BIGINT NOT NULL DEFAULT 0,
    payment_method      TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT '',
    delivery_date       TEXT NOT NULL DEFAULT '',
    customer_name       TEXT NOT NULL DEFAULT '',
    customer_phone      TEXT NOT NULL DEFAULT '',
    address             JSONB NOT NULL DEFAULT '{}',
    comment             TEXT NOT NULL DEFAULT '',
    reject_reason       TEXT NOT NULL DEFAULT '',
    history             JSONB NOT NULL DEFAULT '[]',
    reserved            BOOLEAN NOT NULL DEFAULT FALSE,
    idempotency_key     TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    version             INTEGER NOT NULL DEFAULT 0,
    courier_id          TEXT NOT NULL DEFAULT '',
    courier_assigned_at TIMESTAMPTZ,
    cash_tiyin          BIGINT NOT NULL DEFAULT 0,
    cash_status         TEXT NOT NULL DEFAULT '',
    cash_settled_at     TIMESTAMPTZ,
    cash_settled_by     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS qurt_orders_store ON qurt.orders (store_id, status, created_at DESC);
CREATE INDEX IF NOT EXISTS qurt_orders_customer ON qurt.orders (customer_id, created_at DESC);
CREATE INDEX IF NOT EXISTS qurt_orders_delivery ON qurt.orders (delivery_date, status);
CREATE INDEX IF NOT EXISTS qurt_orders_idem ON qurt.orders (customer_id, idempotency_key);
CREATE INDEX IF NOT EXISTS qurt_orders_courier ON qurt.orders (courier_id, cash_status, status);
