-- ONDEXECOSY-550 (FF-8 B): refresh qayta urinish kaliti.
--
-- 2026-11-30: mijoz refresh yubordi, server tokenni almashtirdi, javob esa
-- telefonga yetmadi (Android jarayonni muzlatgan). Keyingi refresh ESKI
-- token bilan keldi va o'g'irlik deb sessiya yopildi.
--
-- Klient har refresh so'rovi uchun tasodifiy kalit yaratib, uni token bilan
-- birga saqlaydi. Shu yerda o'sha kalitning XESHI turadi: eski token xuddi
-- shu kalit bilan qayta kelsa — halol takror (yangi token beriladi), kalitsiz
-- yoki boshqa kalit bilan — avvalgidek o'g'irlik.
ALTER TABLE auth_sessions ADD COLUMN IF NOT EXISTS prev_retry_hash BYTEA;
ALTER TABLE auth_sessions DROP CONSTRAINT IF EXISTS auth_sessions_prev_retry_hash_check;
ALTER TABLE auth_sessions ADD CONSTRAINT auth_sessions_prev_retry_hash_check
    CHECK (prev_retry_hash IS NULL OR length(prev_retry_hash) = 32);
