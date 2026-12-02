package outbox

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Execer — tranzaksiya (pgx.Tx) yoki pool: hodisa holat bilan BIR
// tranzaksiyada yozilishi uchun chaqiruvchi o'z `tx` ini beradi.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Insert — hodisalarni `q` (odatda holatni yozayotgan tranzaksiya) orqali
// yozadi. Jadval nomi sxema bilan - search_path'ga bog'liq emas.
func Insert(ctx context.Context, q Execer, evs ...Event) error {
	for _, e := range evs {
		if _, err := q.Exec(ctx, `
			INSERT INTO outbox.events (id, topic, key, payload, created_at)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (id) DO NOTHING`,
			e.ID, e.Topic, e.Key, []byte(e.Payload), e.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

// PgStore — Postgres'dagi `outbox.events` (0086).
type PgStore struct{ pool *pgxpool.Pool }

// NewPgStore — Postgres outbox.
func NewPgStore(pool *pgxpool.Pool) *PgStore { return &PgStore{pool: pool} }

// Claim — har kalitning eng eski kutayotgan hodisasi (oldingisi hali
// bajarilmagan bo'lsa keyingisi olinmaydi - kalit bo'yicha tartib).
// `next_attempt_at` lease vazifasini ham bajaradi: jarayon o'lsa hodisa
// lease tugagach yana olinadi.
func (s *PgStore) Claim(ctx context.Context, limit int, lease time.Duration) ([]Delivery, error) {
	rows, err := s.pool.Query(ctx, `
		UPDATE outbox.events e
		   SET attempts = e.attempts + 1,
		       next_attempt_at = now() + make_interval(secs => $2)
		 WHERE e.seq IN (
		       SELECT c.seq FROM outbox.events c
		        WHERE c.status = 'pending' AND c.next_attempt_at <= now()
		          AND NOT EXISTS (
		              SELECT 1 FROM outbox.events p
		               WHERE p.key = c.key AND p.status = 'pending' AND p.seq < c.seq)
		        ORDER BY c.seq
		        LIMIT $1
		        FOR UPDATE SKIP LOCKED)
		RETURNING e.id, e.topic, e.key, e.payload, e.created_at, e.attempts`,
		limit, lease.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Delivery, error) {
		var d Delivery
		var payload []byte
		err := r.Scan(&d.ID, &d.Topic, &d.Key, &payload, &d.CreatedAt, &d.Attempt)
		d.Payload = payload
		return d, err
	})
}

// Done — bajarildi.
func (s *PgStore) Done(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE outbox.events SET status = 'done', done_at = now(), last_error = NULL WHERE id = $1`, id)
	return err
}

// Retry — keyinroq qayta (yoki dead).
func (s *PgStore) Retry(ctx context.Context, id string, next time.Time, lastErr string, dead bool) error {
	status := "pending"
	if dead {
		status = "dead"
	}
	_, err := s.pool.Exec(ctx,
		`UPDATE outbox.events SET status = $2, next_attempt_at = $3, last_error = $4 WHERE id = $1`,
		id, status, next, truncate(lastErr, 2000))
	return err
}

// Purge — eski bajarilganlarni bo'laklab o'chiradi (uzun qulf bo'lmasin).
func (s *PgStore) Purge(ctx context.Context, before time.Time) (int64, error) {
	var total int64
	for {
		tag, err := s.pool.Exec(ctx, `
			DELETE FROM outbox.events WHERE seq IN (
			    SELECT seq FROM outbox.events
			     WHERE status = 'done' AND done_at < $1
			     LIMIT 5000)`, before)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < 5000 {
			return total, nil
		}
	}
}

// Stats — kutayotgan/o'lik.
func (s *PgStore) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'pending'),
		       count(*) FILTER (WHERE status = 'dead')
		  FROM outbox.events WHERE status <> 'done'`).Scan(&st.Pending, &st.Dead)
	return st, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
