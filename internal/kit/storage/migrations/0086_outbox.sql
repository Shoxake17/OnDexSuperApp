-- MM-2.2 (ADR-003): tranzaksion outbox - modullararo hodisalar kafolatli.
--
-- Modul holatini saqlayotgan tranzaksiyaning O'ZIDA bu yerga hodisa
-- yozadi (`kit/outbox.Insert`). Dispatcher uni alohida bajaradi:
-- xatoda kechikish bilan qayta urinadi, chegaradan keyin `dead`.
--
-- `seq` - global tartib; bitta `key` hodisalari seq bo'yicha ketma-ket.
-- `next_attempt_at` - ham qayta urinish vaqti, ham lease (band qilingan
-- hodisa jarayon o'lsa shu vaqtdan keyin yana olinadi).

CREATE SCHEMA IF NOT EXISTS outbox;

CREATE TABLE IF NOT EXISTS outbox.events (
    seq             BIGSERIAL   PRIMARY KEY,
    id              TEXT        NOT NULL UNIQUE,
    topic           TEXT        NOT NULL,
    key             TEXT        NOT NULL,
    payload         JSONB       NOT NULL,
    status          TEXT        NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending', 'done', 'dead')),
    attempts        INT         NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error      TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    done_at         TIMESTAMPTZ
);

-- Claim: tayyor hodisalar seq tartibida.
CREATE INDEX IF NOT EXISTS outbox_events_ready
    ON outbox.events (next_attempt_at, seq) WHERE status = 'pending';

-- Kalit bo'yicha tartib tekshiruvi (oldingi kutayotgan hodisa bormi).
CREATE INDEX IF NOT EXISTS outbox_events_key_pending
    ON outbox.events (key, seq) WHERE status = 'pending';

-- Tozalash va kuzatuv.
CREATE INDEX IF NOT EXISTS outbox_events_done
    ON outbox.events (done_at) WHERE status = 'done';
CREATE INDEX IF NOT EXISTS outbox_events_dead
    ON outbox.events (created_at) WHERE status = 'dead';
