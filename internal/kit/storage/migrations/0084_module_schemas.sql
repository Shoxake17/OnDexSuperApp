-- MM-2.1 (ADR-003): har modul jadvallari O'Z sxemasida.
--
-- Avval 40 ta jadval `public` da edi (modul chegarasi faqat kodda). Endi
-- egasi bo'lgan modul sxemasiga ko'chadi. Ma'lumot KO'CHIRILMAYDI -
-- `ALTER TABLE ... SET SCHEMA` faqat katalog yozuvini o'zgartiradi (indeks,
-- cheklov, sequence, trigger jadval bilan birga ketadi; FK'lar OID bo'yicha).
--
-- ┌─ ESKI KOD BILAN MOSLIK (deploy paytida eski konteyner ishlab turadi) ─┐
-- `public` da xuddi shu nomli ODDIY VIEW qoladi (`SELECT *`): u avtomatik
-- yangilanadigan (INSERT/UPDATE/DELETE, ON CONFLICT, RETURNING, FOR UPDATE
-- asosiy jadvalga o'tadi). Yangi kod `search_path` orqali (modul sxemalari
-- `public` DAN OLDIN - `kit/storage.SearchPath`) to'g'ridan-to'g'ri jadvalga
-- boradi. View'lar keyingi migratsiyada (barcha konteynerlar yangilangach)
-- olib tashlanadi.
-- └──────────────────────────────────────────────────────────────────────┘
--
-- Har jadval faqat `public` da ODDIY jadval bo'lsa ko'chiriladi - qayta
-- ishga tushirish yoki qisman holat xavfsiz.

CREATE SCHEMA IF NOT EXISTS identity;
CREATE SCHEMA IF NOT EXISTS notify;
CREATE SCHEMA IF NOT EXISTS orders;
CREATE SCHEMA IF NOT EXISTS payments;
CREATE SCHEMA IF NOT EXISTS wallet;
CREATE SCHEMA IF NOT EXISTS couriers;
CREATE SCHEMA IF NOT EXISTS catalog;
CREATE SCHEMA IF NOT EXISTS tables;
CREATE SCHEMA IF NOT EXISTS partner;
CREATE SCHEMA IF NOT EXISTS merchant;
CREATE SCHEMA IF NOT EXISTS support;
CREATE SCHEMA IF NOT EXISTS assistant;

DO $$
DECLARE
    m RECORD;
BEGIN
    FOR m IN SELECT * FROM (VALUES
        -- identity: akkaunt, sessiya, MFA, tashkilot/a'zolik, audit
        ('identity', 'users'),
        ('identity', 'auth_sessions'),
        ('identity', 'oauth_codes'),
        ('identity', 'phone_codes'),
        ('identity', 'mfa_factors'),
        ('identity', 'mfa_recovery_codes'),
        ('identity', 'memberships'),
        ('identity', 'organizations'),
        ('identity', 'roles'),
        ('identity', 'businesses'),
        ('identity', 'merchant_login_prefs'),
        ('identity', 'webauthn_credentials'),
        ('identity', 'webauthn_used_challenges'),
        ('identity', 'user_avatars'),
        ('identity', 'user_devices'),
        ('identity', 'audit_log'),
        -- notify: bildirishnomalar va push tokenlar
        ('notify', 'notifications'),
        ('notify', 'restaurant_notifications'),
        ('notify', 'device_tokens'),
        -- orders: buyurtma va kuzatuv marshruti
        ('orders', 'orders'),
        ('orders', 'order_routes'),
        ('payments', 'payments'),
        ('wallet', 'wallet_transactions'),
        ('couriers', 'couriers'),
        -- catalog: sevimlilar, bannerlar, reytinglar
        ('catalog', 'favorites'),
        ('catalog', 'promo_banners'),
        ('catalog', 'restaurant_ratings'),
        ('tables', 'restaurant_tables'),
        -- partner: tashqi AI agent API
        ('partner', 'agent_audit'),
        ('partner', 'agent_grants'),
        ('partner', 'agent_link_requests'),
        ('partner', 'agent_order_drafts'),
        ('partner', 'agent_partners'),
        -- merchant: xodimlar
        ('merchant', 'staff_events'),
        ('merchant', 'staff_members'),
        ('support', 'support_attachments'),
        ('support', 'support_contacts'),
        ('support', 'support_messages'),
        ('support', 'support_threads'),
        ('assistant', 'voice_clips')
    ) AS t(sch, tbl)
    LOOP
        IF EXISTS (
            SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
            WHERE n.nspname = 'public' AND c.relname = m.tbl AND c.relkind IN ('r', 'p')
        ) THEN
            EXECUTE format('ALTER TABLE public.%I SET SCHEMA %I', m.tbl, m.sch);
            EXECUTE format('CREATE VIEW public.%I AS SELECT * FROM %I.%I', m.tbl, m.sch, m.tbl);
            EXECUTE format('COMMENT ON VIEW public.%I IS %L', m.tbl,
                'MM-2.1 moslik: jadval ' || m.sch || '.' || m.tbl || ' ga ko''chdi; eski kod uchun, keyin olib tashlanadi');
        END IF;
    END LOOP;
END $$;

-- psql va boshqa vositalar ham modul jadvallarini nomi bilan topsin.
-- Ilova buni o'zi ham o'rnatadi (`kit/storage.NewPool`); egasi bo'lmagan
-- rolda ALTER DATABASE ruxsati bo'lmasa migratsiya yiqilmaydi.
DO $$
BEGIN
    EXECUTE format('ALTER DATABASE %I SET search_path TO identity, notify, orders, payments, wallet, couriers, catalog, tables, partner, merchant, support, assistant, public',
        current_database());
EXCEPTION WHEN insufficient_privilege THEN
    RAISE NOTICE 'search_path bazaga o''rnatilmadi (ruxsat yo''q) - ilova o''zi o''rnatadi';
END $$;
