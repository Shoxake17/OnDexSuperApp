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
	last_sync_at, last_error, last_sync, created_at, updated_at, orders_from, accept_in, menu_master,
	app_linked, account_login, last_webhook_at, stock_sync, stock_tech_cards, activity, cash_by_cashier`

func scanConn(row pgx.Row) (*Connection, error) {
	var c Connection
	var last []byte
	var lastAt, ordersFrom, hookAt *time.Time
	var act []byte
	err := row.Scan(&c.RestaurantID, &c.BusinessID, &c.Provider, &c.Account, &c.TokenEnc, &c.TokenMasked,
		&c.SpotID, &c.SpotName, &lastAt, &c.LastError, &last, &c.CreatedAt, &c.UpdatedAt, &ordersFrom, &c.AcceptIn, &c.MenuMaster,
		&c.AppLinked, &c.AccountLogin, &hookAt, &c.StockSync, &c.StockTechCards, &act, &c.CashByCashier)
	if err != nil {
		return nil, err
	}
	if hookAt != nil {
		c.LastWebhookAt = *hookAt
	}
	if ordersFrom != nil {
		c.OrdersFrom = *ordersFrom
	}
	if lastAt != nil {
		c.LastSyncAt = *lastAt
	}
	if len(last) > 0 {
		_ = json.Unmarshal(last, &c.LastSync)
	}
	if len(act) > 2 {
		_ = json.Unmarshal(act, &c.Activity)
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
	var lastAt, ordersFrom any
	if !c.LastSyncAt.IsZero() {
		lastAt = c.LastSyncAt
	}
	if !c.OrdersFrom.IsZero() {
		ordersFrom = c.OrdersFrom
	}
	_, err = p.pool.Exec(ctx, `
		INSERT INTO kassa.connection (restaurant_id, provider, account, token_enc, token_masked, spot_id,
		    spot_name, last_sync_at, last_error, last_sync, created_at, updated_at, business_id, orders_from,
		    app_linked, account_login)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		ON CONFLICT (restaurant_id, provider) DO UPDATE SET
		    business_id = EXCLUDED.business_id,
		    orders_from = COALESCE(kassa.connection.orders_from, EXCLUDED.orders_from), account = EXCLUDED.account, token_enc = EXCLUDED.token_enc, token_masked = EXCLUDED.token_masked,
		    spot_id = EXCLUDED.spot_id, spot_name = EXCLUDED.spot_name, last_sync_at = EXCLUDED.last_sync_at,
		    last_error = EXCLUDED.last_error, last_sync = EXCLUDED.last_sync, updated_at = EXCLUDED.updated_at,
		    app_linked = EXCLUDED.app_linked, account_login = EXCLUDED.account_login`,
		c.RestaurantID, c.Provider, c.Account, c.TokenEnc, c.TokenMasked, c.SpotID, c.SpotName,
		lastAt, c.LastError, last, c.CreatedAt, c.UpdatedAt, c.BusinessID, ordersFrom, c.AppLinked, c.AccountLogin)
	return err
}

// ── Poster webhook voqealari (ONDEXECOSY-684) ───────────────────────────

func (p *PGStore) SaveWebhookEvent(ctx context.Context, ev WebhookEvent) (bool, error) {
	tag, err := p.pool.Exec(ctx, `
		INSERT INTO kassa.poster_event (account_number, account, object, object_id, action, data, sent_at, received_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (account_number, object, object_id, action, sent_at) DO NOTHING`,
		ev.AccountNumber, ev.Account, ev.Object, ev.ObjectID, ev.Action, ev.Data, ev.SentAt, ev.ReceivedAt)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (p *PGStore) PendingWebhookEvents(ctx context.Context, limit int) ([]WebhookEvent, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT id, account_number, account, object, object_id, action, data, sent_at, received_at
		FROM kassa.poster_event WHERE processed_at IS NULL ORDER BY id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WebhookEvent
	for rows.Next() {
		var e WebhookEvent
		if err := rows.Scan(&e.ID, &e.AccountNumber, &e.Account, &e.Object, &e.ObjectID, &e.Action, &e.Data,
			&e.SentAt, &e.ReceivedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (p *PGStore) MarkWebhookEvents(ctx context.Context, ids []int64, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := p.pool.Exec(ctx, `UPDATE kassa.poster_event SET processed_at = $2 WHERE id = ANY($1)`, ids, at)
	return err
}

func (p *PGStore) PruneWebhookEvents(ctx context.Context, before time.Time) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM kassa.poster_event WHERE processed_at IS NOT NULL AND processed_at < $1`, before)
	return err
}

func (p *PGStore) TouchWebhook(ctx context.Context, restaurantID, provider string, at time.Time, kinds []string) error {
	act := make(map[string]time.Time, len(kinds))
	for _, k := range kinds {
		act[k] = at.UTC()
	}
	b, err := json.Marshal(act)
	if err != nil {
		return err
	}
	_, err = p.pool.Exec(ctx, `UPDATE kassa.connection SET last_webhook_at = $3, activity = activity || $4::jsonb
		WHERE restaurant_id = $1 AND provider = $2`, restaurantID, provider, at, b)
	return err
}

func (p *PGStore) SetAcceptIn(ctx context.Context, restaurantID, provider, acceptIn string) error {
	tag, err := p.pool.Exec(ctx, `UPDATE kassa.connection SET accept_in = $3, updated_at = now()
		WHERE restaurant_id = $1 AND provider = $2`, restaurantID, provider, acceptIn)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *PGStore) SetMenuMaster(ctx context.Context, restaurantID, provider, menuMaster string) error {
	tag, err := p.pool.Exec(ctx, `UPDATE kassa.connection SET menu_master = $3, updated_at = now()
		WHERE restaurant_id = $1 AND provider = $2`, restaurantID, provider, menuMaster)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *PGStore) SetStockSync(ctx context.Context, restaurantID, provider string, on, techCards bool) error {
	tag, err := p.pool.Exec(ctx, `UPDATE kassa.connection SET stock_sync = $3, stock_tech_cards = $4, updated_at = now()
		WHERE restaurant_id = $1 AND provider = $2`, restaurantID, provider, on, techCards)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *PGStore) SetCashByCashier(ctx context.Context, restaurantID, provider string, on bool) error {
	tag, err := p.pool.Exec(ctx, `UPDATE kassa.connection SET cash_by_cashier = $3, updated_at = now()
		WHERE restaurant_id = $1 AND provider = $2`, restaurantID, provider, on)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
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

const pushCols = `restaurant_id, provider, order_id, order_number, external_id, state, poster_status,
	attempts, next_attempt_at, last_error, warning, created_at, updated_at,
	transaction_id, poster_stage, check_status, pushed_stage, done, prepaid, total_tiyin, dine_in`

func scanPush(row pgx.Row) (*OrderPush, error) {
	var p OrderPush
	var next *time.Time
	if err := row.Scan(&p.RestaurantID, &p.Provider, &p.OrderID, &p.OrderNumber, &p.ExternalID, &p.State,
		&p.PosterStatus, &p.Attempts, &next, &p.LastError, &p.Warning, &p.CreatedAt, &p.UpdatedAt,
		&p.TransactionID, &p.PosterStage, &p.CheckStatus, &p.PushedStage, &p.Done, &p.Prepaid, &p.TotalTiyin, &p.DineIn); err != nil {
		return nil, err
	}
	if next != nil {
		p.NextAttemptAt = *next
	}
	return &p, nil
}

func pushArgs(p OrderPush) []any {
	var next any
	if !p.NextAttemptAt.IsZero() {
		next = p.NextAttemptAt
	}
	return []any{p.RestaurantID, p.Provider, p.OrderID, p.OrderNumber, p.ExternalID, p.State, p.PosterStatus,
		p.Attempts, next, truncate(p.LastError, 500), truncate(p.Warning, 1000), p.CreatedAt, p.UpdatedAt,
		p.TransactionID, p.PosterStage, p.CheckStatus, p.PushedStage, p.Done, p.Prepaid, p.TotalTiyin, p.DineIn}
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func (p *PGStore) ClaimOrderPush(ctx context.Context, op OrderPush) (bool, error) {
	tag, err := p.pool.Exec(ctx, `INSERT INTO kassa.order_push (`+pushCols+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
		ON CONFLICT (provider, order_id) DO NOTHING`, pushArgs(op)...)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (p *PGStore) GetOrderPush(ctx context.Context, provider, orderID string) (*OrderPush, error) {
	op, err := scanPush(p.pool.QueryRow(ctx, `SELECT `+pushCols+` FROM kassa.order_push
		WHERE provider = $1 AND order_id = $2`, provider, orderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return op, err
}

func (p *PGStore) SaveOrderPush(ctx context.Context, op OrderPush) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO kassa.order_push (`+pushCols+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
		ON CONFLICT (provider, order_id) DO UPDATE SET
		    transaction_id = EXCLUDED.transaction_id, poster_stage = EXCLUDED.poster_stage,
		    check_status = EXCLUDED.check_status, pushed_stage = EXCLUDED.pushed_stage, done = EXCLUDED.done,
		    prepaid = EXCLUDED.prepaid, total_tiyin = EXCLUDED.total_tiyin, dine_in = EXCLUDED.dine_in,
		    external_id = EXCLUDED.external_id, state = EXCLUDED.state, poster_status = EXCLUDED.poster_status,
		    attempts = EXCLUDED.attempts, next_attempt_at = EXCLUDED.next_attempt_at,
		    last_error = EXCLUDED.last_error, warning = EXCLUDED.warning, updated_at = EXCLUDED.updated_at`,
		pushArgs(op)...)
	return err
}

func (p *PGStore) listPushes(ctx context.Context, q string, args ...any) ([]OrderPush, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+pushCols+` FROM kassa.order_push `+q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrderPush
	for rows.Next() {
		op, err := scanPush(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *op)
	}
	return out, rows.Err()
}

func (p *PGStore) OrderPushes(ctx context.Context, restaurantID, provider string, limit int) ([]OrderPush, error) {
	return p.listPushes(ctx, `WHERE restaurant_id = $1 AND provider = $2 ORDER BY created_at DESC LIMIT $3`,
		restaurantID, provider, limit)
}

func (p *PGStore) OpenOrderPushes(ctx context.Context, restaurantID, provider string, since time.Time) ([]OrderPush, error) {
	return p.listPushes(ctx, `WHERE restaurant_id = $1 AND provider = $2 AND state = 'sent'
		AND NOT done AND created_at >= $3`, restaurantID, provider, since)
}

func (p *PGStore) SavePOSSales(ctx context.Context, sales []POSSale) error {
	if len(sales) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, s := range sales {
		b.Queue(`INSERT INTO kassa.pos_sale (restaurant_id, provider, transaction_id, closed_at, service_mode,
			cash_tiyin, card_tiyin, other_tiyin) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (restaurant_id, provider, transaction_id) DO UPDATE SET closed_at = EXCLUDED.closed_at,
			    service_mode = EXCLUDED.service_mode, cash_tiyin = EXCLUDED.cash_tiyin,
			    card_tiyin = EXCLUDED.card_tiyin, other_tiyin = EXCLUDED.other_tiyin`,
			s.RestaurantID, s.Provider, s.TransactionID, s.ClosedAt, s.ServiceMode, s.CashTiyin, s.CardTiyin, s.OtherTiyin)
	}
	return p.pool.SendBatch(ctx, b).Close()
}

func (p *PGStore) POSSales(ctx context.Context, restaurantID, provider string, from, to time.Time) ([]POSSale, error) {
	rows, err := p.pool.Query(ctx, `SELECT restaurant_id, provider, transaction_id, closed_at, service_mode,
		cash_tiyin, card_tiyin, other_tiyin FROM kassa.pos_sale
		WHERE restaurant_id = $1 AND provider = $2 AND closed_at >= $3 AND closed_at < $4
		ORDER BY closed_at LIMIT 100000`, restaurantID, provider, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []POSSale
	for rows.Next() {
		var s POSSale
		if err := rows.Scan(&s.RestaurantID, &s.Provider, &s.TransactionID, &s.ClosedAt, &s.ServiceMode,
			&s.CashTiyin, &s.CardTiyin, &s.OtherTiyin); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (p *PGStore) LatestPOSSale(ctx context.Context, restaurantID, provider string) (time.Time, error) {
	var at *time.Time
	err := p.pool.QueryRow(ctx, `SELECT max(closed_at) FROM kassa.pos_sale WHERE restaurant_id = $1 AND provider = $2`,
		restaurantID, provider).Scan(&at)
	if err != nil || at == nil {
		return time.Time{}, err
	}
	return *at, nil
}
