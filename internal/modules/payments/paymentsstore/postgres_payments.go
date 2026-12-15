package paymentsstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/kit/outbox"
	"chustapp/internal/modules/payments"
)

// PostgresPaymentRepo — to'lov urinishlari (migratsiya 0038).
type PostgresPaymentRepo struct{ pool *pgxpool.Pool }

func NewPostgresPaymentRepo(pool *pgxpool.Pool) *PostgresPaymentRepo {
	return &PostgresPaymentRepo{pool: pool}
}

// order_id / reservation_id — aynan bittasi (0076, CHECK payments_one_subject);
// Go tomonida bo'sh satr = NULL.
const paymentColumns = `id, order_id, customer_id, restaurant_id, provider,
	provider_payment_id, amount_tiyin, status, pay_url, needs_review, review_reason,
	created_at, updated_at, paid_at, expires_at, raw, reservation_id, bill_share_id, receipt_url`

const paymentSelect = `id, COALESCE(order_id, ''), customer_id, restaurant_id, provider,
	provider_payment_id, amount_tiyin, status, pay_url, needs_review, review_reason,
	created_at, updated_at, paid_at, expires_at, raw, COALESCE(reservation_id, ''), COALESCE(bill_share_id, ''), receipt_url`

func scanPayment(row interface{ Scan(...any) error }) (*payments.Payment, error) {
	var p payments.Payment
	var paidAt *time.Time
	var raw []byte
	err := row.Scan(&p.ID, &p.OrderID, &p.CustomerID, &p.RestaurantID, &p.Provider,
		&p.ProviderPaymentID, &p.AmountTiyin, &p.Status, &p.PayURL, &p.NeedsReview,
		&p.ReviewReason, &p.CreatedAt, &p.UpdatedAt, &paidAt, &p.ExpiresAt, &raw, &p.ReservationID, &p.BillShareID, &p.ReceiptURL)
	if err != nil {
		return nil, err
	}
	p.PaidAt = paidAt
	p.Raw = raw
	return &p, nil
}

func (r *PostgresPaymentRepo) Create(ctx context.Context, p *payments.Payment) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO payments (`+paymentColumns+`)
		VALUES ($1,NULLIF($2,''),$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,NULLIF($17,''),NULLIF($18,''),$19)`,
		p.ID, p.OrderID, p.CustomerID, p.RestaurantID, p.Provider,
		p.ProviderPaymentID, p.AmountTiyin, p.Status, p.PayURL, p.NeedsReview,
		p.ReviewReason, p.CreatedAt, p.UpdatedAt, p.PaidAt, p.ExpiresAt, rawOrNil(p.Raw), p.ReservationID, p.BillShareID, p.ReceiptURL)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		// Bir xil provayder to'lovi ikkinchi yozuvga bog'lanmaydi
		// (unique indeks) — bu ma'lumot buzilishining oldini oladi.
		return errors.New("bu to'lov allaqachon qayd etilgan")
	}
	return err
}

func (r *PostgresPaymentRepo) Update(ctx context.Context, p *payments.Payment) error {
	return r.update(ctx, r.pool, p)
}

// UpdateWithEvents — to'lov holati va outbox hodisasi BIR tranzaksiyada (MM-2.2).
func (r *PostgresPaymentRepo) UpdateWithEvents(ctx context.Context, p *payments.Payment, evs []outbox.Event) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := r.update(ctx, tx, p); err != nil {
			return err
		}
		return outbox.Insert(ctx, tx, evs...)
	})
}

func (r *PostgresPaymentRepo) update(ctx context.Context, q outbox.Execer, p *payments.Payment) error {
	_, err := q.Exec(ctx, `
		UPDATE payments SET
			provider_payment_id = $2, amount_tiyin = $3, status = $4, pay_url = $5,
			needs_review = $6, review_reason = $7, updated_at = $8, paid_at = $9,
			expires_at = $10, raw = COALESCE($11, raw), receipt_url = $12
		WHERE id = $1`,
		p.ID, p.ProviderPaymentID, p.AmountTiyin, p.Status, p.PayURL,
		p.NeedsReview, p.ReviewReason, p.UpdatedAt, p.PaidAt, p.ExpiresAt, rawOrNil(p.Raw), p.ReceiptURL)
	return err
}

func (r *PostgresPaymentRepo) GetByID(ctx context.Context, id string) (*payments.Payment, error) {
	p, err := scanPayment(r.pool.QueryRow(ctx,
		`SELECT `+paymentSelect+` FROM payments WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, payments.ErrNotFound
	}
	return p, err
}

func (r *PostgresPaymentRepo) GetByProviderID(ctx context.Context, provider, providerPaymentID string) (*payments.Payment, error) {
	if providerPaymentID == "" {
		return nil, payments.ErrNotFound
	}
	p, err := scanPayment(r.pool.QueryRow(ctx,
		`SELECT `+paymentSelect+` FROM payments
		 WHERE provider = $1 AND provider_payment_id = $2`, provider, providerPaymentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, payments.ErrNotFound
	}
	return p, err
}

func (r *PostgresPaymentRepo) ListByOrder(ctx context.Context, orderID string) ([]*payments.Payment, error) {
	return r.list(ctx, `SELECT `+paymentSelect+` FROM payments WHERE order_id = $1 ORDER BY created_at DESC`, orderID)
}

func (r *PostgresPaymentRepo) ListByReservation(ctx context.Context, reservationID string) ([]*payments.Payment, error) {
	return r.list(ctx, `SELECT `+paymentSelect+` FROM payments WHERE reservation_id = $1 ORDER BY created_at DESC`, reservationID)
}

func (r *PostgresPaymentRepo) ListByBillShare(ctx context.Context, shareID string) ([]*payments.Payment, error) {
	return r.list(ctx, `SELECT `+paymentSelect+` FROM payments WHERE bill_share_id = $1 ORDER BY created_at DESC`, shareID)
}

func (r *PostgresPaymentRepo) list(ctx context.Context, q string, arg any) ([]*payments.Payment, error) {
	rows, err := r.pool.Query(ctx, q, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*payments.Payment
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *PostgresPaymentRepo) ListExpired(ctx context.Context, now time.Time, limit int) ([]*payments.Payment, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := r.pool.Query(ctx,
		`SELECT `+paymentSelect+` FROM payments
		 WHERE status = $1 AND expires_at < $2
		 ORDER BY expires_at LIMIT $3`, payments.StatusPending, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*payments.Payment
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// rawOrNil — bo'sh baytlarni JSONB ustuniga `NULL` sifatida yozadi:
// bo'sh massiv yaroqsiz JSON bo'lib, INSERT'ni yiqitardi.
func rawOrNil(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}
