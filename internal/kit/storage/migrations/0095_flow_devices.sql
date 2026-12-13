-- ONDEXECOSY-662: OnDexFlow - yamoq qancha qurilmaga yetgani (admin panel).
-- Qurilma ID'si (Shorebird client_id) SAQLANMAYDI: faqat sha256(app_id:client_id).
-- Hodisalar soxtalashtirilishi mumkin - faqat ko'rsatish uchun, qaror uchun emas.
CREATE TABLE IF NOT EXISTS flow.devices (
    app_id       TEXT NOT NULL,
    device       TEXT NOT NULL,
    release_id   TEXT NOT NULL REFERENCES flow.releases(id),
    arch         TEXT NOT NULL,
    patch        INT  NOT NULL DEFAULT 0, -- ishlayotgan yamoq (0 = toza reliz)
    offered      INT  NOT NULL DEFAULT 0, -- oxirgi taklif qilingan yamoq
    failed       INT  NOT NULL DEFAULT 0, -- oxirgi yiqilgan yamoq
    first_seen   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (app_id, device)
);

CREATE INDEX IF NOT EXISTS devices_release_seen_idx ON flow.devices (release_id, last_seen DESC);