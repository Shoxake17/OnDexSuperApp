package flags

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore — Postgres ombori (`flags` sxemasi, migratsiya 0088).
type PGStore struct{ pool *pgxpool.Pool }

func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

const flagCols = `key, description, enabled, rollout_percent, allow_businesses,
	deny_businesses, allow_users, public, updated_at, updated_by`

func scanFlag(row pgx.Row) (Flag, error) {
	var f Flag
	err := row.Scan(&f.Key, &f.Description, &f.Enabled, &f.RolloutPercent, &f.AllowBusinesses,
		&f.DenyBusinesses, &f.AllowUsers, &f.Public, &f.UpdatedAt, &f.UpdatedBy)
	return f, err
}

func (p *PGStore) List(ctx context.Context) ([]Flag, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+flagCols+` FROM flags.flag`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Flag
	for rows.Next() {
		f, err := scanFlag(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Upsert — flag va audit yozuvi BITTA tranzaksiyada (FOR UPDATE bilan:
// parallel o'zgarishda "oldin" holati to'g'ri yoziladi).
func (p *PGStore) Upsert(ctx context.Context, f Flag, actor, reason string) (*Flag, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Kalit bo'yicha qulf: flag hali YO'Q bo'lganda FOR UPDATE qatorni
	// qulflay olmaydi — ikki parallel yaratish ikkalasi ham "oldin bo'sh"
	// deb audit yozardi. Advisory qulf tranzaksiya oxirida o'zi ochiladi.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('flags:' || $1, 0))`, f.Key); err != nil {
		return nil, err
	}

	var before *Flag
	old, err := scanFlag(tx.QueryRow(ctx, `SELECT `+flagCols+` FROM flags.flag WHERE key = $1 FOR UPDATE`, f.Key))
	switch {
	case err == nil:
		before = &old
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO flags.flag (`+flagCols+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (key) DO UPDATE SET
			description = EXCLUDED.description, enabled = EXCLUDED.enabled,
			rollout_percent = EXCLUDED.rollout_percent, allow_businesses = EXCLUDED.allow_businesses,
			deny_businesses = EXCLUDED.deny_businesses, allow_users = EXCLUDED.allow_users,
			public = EXCLUDED.public, updated_at = EXCLUDED.updated_at, updated_by = EXCLUDED.updated_by`,
		f.Key, f.Description, f.Enabled, f.RolloutPercent, f.AllowBusinesses,
		f.DenyBusinesses, f.AllowUsers, f.Public, f.UpdatedAt, f.UpdatedBy); err != nil {
		return nil, err
	}

	var beforeJSON []byte
	if before != nil {
		if beforeJSON, err = json.Marshal(before); err != nil {
			return nil, err
		}
	}
	afterJSON, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO flags.audit (key, actor, reason, before, after) VALUES ($1, $2, $3, $4, $5)`,
		f.Key, actor, reason, beforeJSON, afterJSON); err != nil {
		return nil, err
	}
	return before, tx.Commit(ctx)
}

func (p *PGStore) Audit(ctx context.Context, key string, limit int) ([]AuditEntry, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT id, key, actor, reason, before, after, at FROM flags.audit
		WHERE ($1 = '' OR key = $1) ORDER BY at DESC, id DESC LIMIT $2`, key, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var before, after []byte
		if err := rows.Scan(&e.ID, &e.Key, &e.Actor, &e.Reason, &before, &after, &e.At); err != nil {
			return nil, err
		}
		if len(before) > 0 {
			e.Before = &Flag{}
			if err := json.Unmarshal(before, e.Before); err != nil {
				return nil, err
			}
		}
		if err := json.Unmarshal(after, &e.After); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
