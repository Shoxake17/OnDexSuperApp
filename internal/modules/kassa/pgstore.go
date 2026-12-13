package kassa

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore — Postgres ombori (`kassa` sxemasi, migratsiya 0090_kassa.sql).
type PGStore struct{ pool *pgxpool.Pool }

func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

const connCols = `restaurant_id, business_id, provider, account, token_enc, token_masked, spot_id, spot_name,
	last_sync_at, last_error, last_sync, created_at, updated_at`

func scanConn(row pgx.Row) (*Connection, error) {
	var c Connection
	var last []byte
	var lastAt *time.Time
	err := row.Scan(&c.RestaurantID, &c.BusinessID, &c.Provider, &c.Account, &c.TokenEnc, &c.TokenMasked,
		&c.SpotID, &c.SpotName, &lastAt, &c.LastError, &last, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if lastAt != nil {
		c.LastSyncAt = *lastAt
	}
	if len(last) > 0 {
		_ = json.Unmarshal(last, &c.LastSync)
	}
	return &c, nil
}

func (p *PGStore) GetConnection(ctx context.Context, restaurantID, provider string) (*Connection, error) {
	c, err := scanConn(p.pool.QueryRow(ctx, `SELECT `+connCols+`
		FROM kassa.connection WHERE restaurant_id = $1 AND provider = $2`, restaurantID, provider))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

func (p *PGStore) Connections(ctx context.Context, provider string) ([]Connection, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+connCols+`
		FROM kassa.connection WHERE provider = $1 ORDER BY restaurant_id`, provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Connection
	for rows.Next() {
		c, err := scanConn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (p *PGStore) SaveConnection(ctx context.Context, c Connection) error {
	last, err := json.Marshal(c.LastSync)
	if err != nil {
		return err
	}
	var lastAt any
	if !c.LastSyncAt.IsZero() {
		lastAt = c.LastSyncAt
	}
	_, err = p.pool.Exec(ctx, `
		INSERT INTO kassa.connection (restaurant_id, provider, account, token_enc, token_masked, spot_id,
		    spot_name, last_sync_at, last_error, last_sync, created_at, updated_at, business_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		ON CONFLICT (restaurant_id, provider) DO UPDATE SET
		    business_id = EXCLUDED.business_id, account = EXCLUDED.account, token_enc = EXCLUDED.token_enc, token_masked = EXCLUDED.token_masked,
		    spot_id = EXCLUDED.spot_id, spot_name = EXCLUDED.spot_name, last_sync_at = EXCLUDED.last_sync_at,
		    last_error = EXCLUDED.last_error, last_sync = EXCLUDED.last_sync, updated_at = EXCLUDED.updated_at`,
		c.RestaurantID, c.Provider, c.Account, c.TokenEnc, c.TokenMasked, c.SpotID, c.SpotName,
		lastAt, c.LastError, last, c.CreatedAt, c.UpdatedAt, c.BusinessID)
	return err
}

func (p *PGStore) DeleteConnection(ctx context.Context, restaurantID, provider string) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM kassa.connection WHERE restaurant_id = $1 AND provider = $2`,
		restaurantID, provider)
	return err
}

func (p *PGStore) ProductMap(ctx context.Context, restaurantID, provider string) (map[string]string, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT external_id, product_id FROM kassa.product_map WHERE restaurant_id = $1 AND provider = $2`,
		restaurantID, provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var ext, pid string
		if err := rows.Scan(&ext, &pid); err != nil {
			return nil, err
		}
		out[ext] = pid
	}
	return out, rows.Err()
}

func (p *PGStore) SaveProductMap(ctx context.Context, restaurantID, provider, externalID, productID string) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO kassa.product_map (restaurant_id, provider, external_id, product_id)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (restaurant_id, provider, external_id) DO UPDATE SET product_id = EXCLUDED.product_id`,
		restaurantID, provider, externalID, productID)
	return err
}

func (p *PGStore) Photos(ctx context.Context, restaurantID, provider string) (map[string]Photo, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT external_id, photo_src, photo_url FROM kassa.product_map
		WHERE restaurant_id = $1 AND provider = $2 AND photo_src <> ''`, restaurantID, provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Photo{}
	for rows.Next() {
		var ext string
		var ph Photo
		if err := rows.Scan(&ext, &ph.Src, &ph.URL); err != nil {
			return nil, err
		}
		out[ext] = ph
	}
	return out, rows.Err()
}

func (p *PGStore) SavePhoto(ctx context.Context, restaurantID, provider, externalID string, ph Photo) error {
	_, err := p.pool.Exec(ctx, `
		UPDATE kassa.product_map SET photo_src = $4, photo_url = $5
		WHERE restaurant_id = $1 AND provider = $2 AND external_id = $3`,
		restaurantID, provider, externalID, ph.Src, ph.URL)
	return err
}
