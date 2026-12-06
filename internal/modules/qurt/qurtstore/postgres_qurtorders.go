package qurtstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/modules/qurt/qurtorders"
)

// PgQurtOrderRepo — qurt buyurtmalari `qurt.orders` da (DB-1, 0087). Avval Mongo.
type PgQurtOrderRepo struct{ pool *pgxpool.Pool }

// NewPgQurtOrderRepo — Postgres qurt buyurtma ombori.
func NewPgQurtOrderRepo(pool *pgxpool.Pool) *PgQurtOrderRepo { return &PgQurtOrderRepo{pool: pool} }

// pgQurtItem / pgQurtChange — JSONB ko'rinishi. Domen `Item.ExternalID`
// `json:"-"` (mijozga chiqmaydi), bazada esa SAQLANISHI shart (POS ombori
// shu kalit bilan kamaytiriladi) - shuning uchun alohida teglar.
type pgQurtItem struct {
	ProductID   string `json:"product_id"`
	Name        string `json:"name"`
	Qty         int    `json:"qty"`
	PriceTiyin  int64  `json:"price_tiyin"`
	ImageURL    string `json:"image_url"`
	WeightGrams int    `json:"weight_grams"`
	ExternalID  string `json:"external_id"`
}

type pgQurtChange struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	By     string    `json:"by"`
	ByID   string    `json:"by_id"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

const qurtOrderCols = `id, number, group_id, customer_id, store_id, store_name, items, subtotal_tiyin,
	delivery_fee_tiyin, total_tiyin, payment_method, status, delivery_date, customer_name, customer_phone,
	address, comment, reject_reason, history, reserved, idempotency_key, created_at, updated_at, version,
	courier_id, courier_assigned_at, cash_tiyin, cash_status, cash_settled_at, cash_settled_by`

func orderArgs(o *qurtorders.Order) ([]any, error) {
	items := make([]pgQurtItem, 0, len(o.Items))
	for _, it := range o.Items {
		items = append(items, pgQurtItem(it))
	}
	hist := make([]pgQurtChange, 0, len(o.History))
	for _, h := range o.History {
		hist = append(hist, pgQurtChange{From: string(h.From), To: string(h.To), By: string(h.By),
			ByID: h.ByID, Reason: h.Reason, At: h.At})
	}
	ij, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	hj, err := json.Marshal(hist)
	if err != nil {
		return nil, err
	}
	aj, err := json.Marshal(o.Address)
	if err != nil {
		return nil, err
	}
	return []any{o.ID, o.Number, o.GroupID, o.CustomerID, o.StoreID, o.StoreName, ij, o.SubtotalTiyin,
		o.DeliveryFeeTiyin, o.TotalTiyin, o.PaymentMethod, string(o.Status), o.DeliveryDate, o.CustomerName,
		o.CustomerPhone, aj, o.Comment, o.RejectReason, hj, o.Reserved, o.IdempotencyKey, o.CreatedAt,
		o.UpdatedAt, o.Version, o.CourierID, o.CourierAssignedAt, o.CashTiyin, string(o.CashStatus),
		o.CashSettledAt, o.CashSettledBy}, nil
}

func scanQurtOrder(row pgx.Row) (*qurtorders.Order, error) {
	var o qurtorders.Order
	var status, cash string
	var ij, aj, hj []byte
	err := row.Scan(&o.ID, &o.Number, &o.GroupID, &o.CustomerID, &o.StoreID, &o.StoreName, &ij,
		&o.SubtotalTiyin, &o.DeliveryFeeTiyin, &o.TotalTiyin, &o.PaymentMethod, &status, &o.DeliveryDate,
		&o.CustomerName, &o.CustomerPhone, &aj, &o.Comment, &o.RejectReason, &hj, &o.Reserved,
		&o.IdempotencyKey, &o.CreatedAt, &o.UpdatedAt, &o.Version, &o.CourierID, &o.CourierAssignedAt,
		&o.CashTiyin, &cash, &o.CashSettledAt, &o.CashSettledBy)
	if err != nil {
		return nil, err
	}
	o.Status, o.CashStatus = qurtorders.Status(status), qurtorders.CashStatus(cash)
	var items []pgQurtItem
	if err := json.Unmarshal(ij, &items); err != nil {
		return nil, err
	}
	for _, it := range items {
		o.Items = append(o.Items, qurtorders.Item(it))
	}
	var hist []pgQurtChange
	if err := json.Unmarshal(hj, &hist); err != nil {
		return nil, err
	}
	for _, h := range hist {
		o.History = append(o.History, qurtorders.StatusChange{From: qurtorders.Status(h.From),
			To: qurtorders.Status(h.To), By: qurtorders.Actor(h.By), ByID: h.ByID, Reason: h.Reason, At: h.At})
	}
	if err := json.Unmarshal(aj, &o.Address); err != nil {
		return nil, err
	}
	return &o, nil
}

const qurtOrderInsert = `INSERT INTO qurt.orders (` + qurtOrderCols + `)
	VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30)`

// CreateMany — hammasi BITTA tranzaksiyada: "yarim buyurtma" bo'lishi mumkin
// emas (Mongo'da qo'lda tozalash kerak edi).
func (r *PgQurtOrderRepo) CreateMany(ctx context.Context, list []*qurtorders.Order) error {
	if len(list) == 0 {
		return nil
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		for _, o := range list {
			args, err := orderArgs(o)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, qurtOrderInsert, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *PgQurtOrderRepo) Get(ctx context.Context, id string) (*qurtorders.Order, error) {
	o, err := scanQurtOrder(r.pool.QueryRow(ctx, `SELECT `+qurtOrderCols+` FROM qurt.orders WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, qurtorders.ErrNotFound
	}
	return o, err
}

func (r *PgQurtOrderRepo) list(ctx context.Context, sql string, args ...any) ([]*qurtorders.Order, error) {
	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*qurtorders.Order
	for rows.Next() {
		o, err := scanQurtOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (r *PgQurtOrderRepo) List(ctx context.Context, f qurtorders.Filter) ([]*qurtorders.Order, error) {
	sql := `SELECT ` + qurtOrderCols + ` FROM qurt.orders WHERE TRUE`
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		sql += ` AND ` + cond + ` $` + itoa(len(args))
	}
	if f.StoreID != "" {
		add("store_id =", f.StoreID)
	}
	if f.CustomerID != "" {
		add("customer_id =", f.CustomerID)
	}
	if f.DeliveryDate != "" {
		add("delivery_date =", f.DeliveryDate)
	}
	if f.CourierID != "" {
		add("courier_id =", f.CourierID)
	}
	if f.CashStatus != "" {
		add("cash_status =", string(f.CashStatus))
	}
	if !f.CreatedBefore.IsZero() {
		add("created_at <", f.CreatedBefore)
	}
	if len(f.Statuses) > 0 {
		st := make([]string, len(f.Statuses))
		for i, s := range f.Statuses {
			st[i] = string(s)
		}
		args = append(args, st)
		sql += ` AND status = ANY($` + itoa(len(args)) + `)`
	}
	sql += ` ORDER BY created_at DESC, id DESC`
	if f.Limit > 0 {
		args = append(args, f.Limit)
		sql += ` LIMIT $` + itoa(len(args))
	}
	if f.Offset > 0 {
		args = append(args, f.Offset)
		sql += ` OFFSET $` + itoa(len(args))
	}
	return r.list(ctx, sql, args...)
}

func (r *PgQurtOrderRepo) ByIdempotency(ctx context.Context, customerID, key string) ([]*qurtorders.Order, error) {
	return r.list(ctx, `SELECT `+qurtOrderCols+` FROM qurt.orders
		WHERE customer_id = $1 AND idempotency_key = $2 ORDER BY created_at, id`, customerID, key)
}

// Update — optimistik qulf: bazadagi versiya `o.Version-1` bo'lsagina yozadi.
func (r *PgQurtOrderRepo) Update(ctx context.Context, o *qurtorders.Order) error {
	args, err := orderArgs(o)
	if err != nil {
		return err
	}
	args = append(args, o.Version-1)
	tag, err := r.pool.Exec(ctx, `UPDATE qurt.orders SET
		number = $2, group_id = $3, customer_id = $4, store_id = $5, store_name = $6, items = $7,
		subtotal_tiyin = $8, delivery_fee_tiyin = $9, total_tiyin = $10, payment_method = $11, status = $12,
		delivery_date = $13, customer_name = $14, customer_phone = $15, address = $16, comment = $17,
		reject_reason = $18, history = $19, reserved = $20, idempotency_key = $21, created_at = $22,
		updated_at = $23, version = $24, courier_id = $25, courier_assigned_at = $26, cash_tiyin = $27,
		cash_status = $28, cash_settled_at = $29, cash_settled_by = $30
		WHERE id = $1 AND version = $31`, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if _, gerr := r.Get(ctx, o.ID); errors.Is(gerr, qurtorders.ErrNotFound) {
			return qurtorders.ErrNotFound
		}
		return qurtorders.ErrConflict
	}
	return nil
}

// importOrder — Mongo'dan ko'chirishda (mavjud bo'lsa tegilmaydi).
func importOrder(ctx context.Context, q execer, o *qurtorders.Order) error {
	args, err := orderArgs(o)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, qurtOrderInsert+` ON CONFLICT (id) DO NOTHING`, args...)
	return err
}
