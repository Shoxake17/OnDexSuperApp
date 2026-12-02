-- MM-2.1 yakuni: 0084 qoldirgan `public` moslik view'lari olib tashlanadi.
--
-- 0084 jadvallarni modul sxemalariga ko'chirib, deploy paytida ishlab turgan
-- ESKI konteyner uchun `public.<jadval>` view'larini qoldirgan edi. Endi
-- barcha konteyner va server vositalari (cmd/*) `kit/storage.NewPool`
-- orqali ulanadi (search_path: modul sxemalari, keyin public) - view kerak
-- emas. Qolsa zarar ham beradi: `SELECT *` view yaratilgan paytdagi
-- ustunlarni qotirib qo'yadi, yangi ustun view'da ko'rinmaydi.
--
-- Faqat 0084 yaratgan view'lar o'chiriladi (izohi bo'yicha) - shu nomli
-- boshqa obyektga tegilmaydi.

DO $$
DECLARE
    v RECORD;
BEGIN
    FOR v IN
        SELECT c.relname
        FROM pg_class c
        JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = 'public'
          AND c.relkind = 'v'
          AND obj_description(c.oid, 'pg_class') LIKE 'MM-2.1 moslik:%'
    LOOP
        EXECUTE format('DROP VIEW public.%I', v.relname);
    END LOOP;
END $$;
