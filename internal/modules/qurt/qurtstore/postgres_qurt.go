package qurtstore

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/modules/qurt"
)

// PgQurtRepo — qurt mahsulotlari `qurt.products` da (DB-1, 0087). Avval Mongo.
type PgQurtRepo struct {
	pool  *pgxpool.Pool
	newID func() string
}

// NewPgQurtRepo — `newID` yangi mahsulot ID'si uchun.
func NewPgQurtRepo(pool *pgxpool.Pool, newID func() string) *PgQurtRepo {
	return &PgQurtRepo{pool: pool, newID: newID}
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

const qurtProductCols = `id, store_id, external_id, name, description, composition, category, price_tiyin,
	wholesale_tiyin, weight_grams, image_url, available, updated_at, stock, reserved`

func scanQurtProduct(row pgx.Row) (*qurt.Product, error) {
	var p qurt.Product
	err := row.Scan(&p.ID, &p.StoreID, &p.ExternalID, &p.Name, &p.Description, &p.Composition, &p.Category,
		&p.PriceTiyin, &p.WholesaleTiyin, &p.WeightGrams, &p.ImageURL, &p.Available, &p.UpdatedAt,
		&p.Stock, &p.Reserved)
	if err != nil {
		return nil, err
	}
	p.StockLeft = p.Left()
	return &p, nil
}

func (r *PgQurtRepo) query(ctx context.Context, sql string, args ...any) ([]*qurt.Product, error) {
	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*qurt.Product
	for rows.Next() {
		p, err := scanQurtProduct(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Upsert — (do'kon, POS kaliti) bo'yicha. Qoldiq: POS yuborgan bo'lsa
// yoziladi, yubormagan bo'lsa mavjudi saqlanadi (yangi yozuvda 0).
// `reserved` ni POS HECH QACHON o'zgartirmaydi.
func (r *PgQurtRepo) Upsert(ctx context.Context, p *qurt.Product) (*qurt.Product, error) {
	return scanQurtProduct(r.pool.QueryRow(ctx, `
		INSERT INTO qurt.products (id, store_id, external_id, name, description, composition, category,
		                           price_tiyin, wholesale_tiyin, weight_grams, image_url, available,
		                           updated_at, stock, reserved)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12, now(), CASE WHEN $13 THEN $14 ELSE 0 END, 0)
		ON CONFLICT (store_id, external_id) DO UPDATE SET
			name = EXCLUDED.name, description = EXCLUDED.description, composition = EXCLUDED.composition,
			category = EXCLUDED.category, price_tiyin = EXCLUDED.price_tiyin,
			wholesale_tiyin = EXCLUDED.wholesale_tiyin, weight_grams = EXCLUDED.weight_grams,
			image_url = EXCLUDED.image_url, available = EXCLUDED.available, updated_at = now(),
			stock = CASE WHEN $13 THEN $14 ELSE qurt.products.stock END
		RETURNING `+qurtProductCols,
		r.newID(), p.StoreID, p.ExternalID, p.Name, p.Description, p.Composition, p.Category,
		p.PriceTiyin, p.WholesaleTiyin, p.WeightGrams, p.ImageURL, p.Available, p.StockSet, p.Stock))
}

func (r *PgQurtRepo) Delete(ctx context.Context, storeID, externalID string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM qurt.products WHERE store_id = $1 AND external_id = $2`, storeID, externalID)
	return err
}

func (r *PgQurtRepo) DeleteByStore(ctx context.Context, storeID string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM qurt.products WHERE store_id = $1`, storeID)
	return err
}

// List — mijozga ko'rinadigan mahsulotlar. Matn qidiruvi nom yoki tarkibda,
// registrga sezgir emas; foydalanuvchi matni naqsh sifatida talqin
// qilinmaydi (% _ \ ekranlanadi).
func (r *PgQurtRepo) List(ctx context.Context, f qurt.Filter) ([]*qurt.Product, error) {
	if len(f.StoreIDs) == 0 {
		return nil, nil
	}
	sql := `SELECT ` + qurtProductCols + ` FROM qurt.products WHERE store_id = ANY($1) AND available`
	args := []any{f.StoreIDs}
	if f.Category != "" {
		args = append(args, f.Category)
		sql += ` AND category = $` + itoa(len(args))
	}
	if s := strings.TrimSpace(f.Query); s != "" {
		args = append(args, "%"+likeEscape(s)+"%")
		n := itoa(len(args))
		sql += ` AND (name ILIKE $` + n + ` OR composition ILIKE $` + n + `)`
	}
	sql += ` ORDER BY updated_at DESC, id`
	if f.Limit > 0 {
		args = append(args, f.Limit)
		sql += ` LIMIT $` + itoa(len(args))
	}
	if f.Offset > 0 {
		args = append(args, f.Offset)
		sql += ` OFFSET $` + itoa(len(args))
	}
	return r.query(ctx, sql, args...)
}

func (r *PgQurtRepo) Categories(ctx context.Context, storeIDs []string) ([]string, error) {
	if len(storeIDs) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `SELECT DISTINCT category FROM qurt.products
		WHERE store_id = ANY($1) AND available AND category <> '' ORDER BY category`, storeIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (r *PgQurtRepo) GetMany(ctx context.Context, ids []string) ([]*qurt.Product, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return r.query(ctx, `SELECT `+qurtProductCols+` FROM qurt.products WHERE id = ANY($1)`, ids)
}

// Reserve — hammasi yoki hech biri, BITTA tranzaksiyada: har mahsulot
// shartli (stock - reserved >= qty) yangilanadi; birortasi yetmasa tranzaksiya
// bekor - avval band qilinganlari o'z-o'zidan qaytadi (Mongo'dagi qo'lda
// qaytarishga hojat yo'q).
func (r *PgQurtRepo) Reserve(ctx context.Context, items []qurt.Reservation) error {
	need := map[string]int{}
	var order []string
	for _, it := range items {
		if _, ok := need[it.ProductID]; !ok {
			order = append(order, it.ProductID)
		}
		need[it.ProductID] += it.Qty
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		for _, id := range order {
			qty := need[id]
			if qty <= 0 {
				return qurt.ErrInsufficientStock
			}
			tag, err := tx.Exec(ctx, `UPDATE qurt.products SET reserved = reserved + $2
				WHERE id = $1 AND stock - reserved >= $2`, id, qty)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return qurt.ErrInsufficientStock
			}
		}
		return nil
	})
}

// Release — band 0 dan pastga tushmaydi.
func (r *PgQurtRepo) Release(ctx context.Context, items []qurt.Reservation) error {
	for _, it := range items {
		if it.Qty <= 0 {
			continue
		}
		if _, err := r.pool.Exec(ctx, `UPDATE qurt.products SET reserved = GREATEST(reserved - $2, 0)
			WHERE id = $1`, it.ProductID, it.Qty); err != nil {
			return err
		}
	}
	return nil
}

// importProduct — Mongo'dan ko'chirishda: ID, qoldiq va band AYNAN saqlanadi.
func importProduct(ctx context.Context, q execer, p *qurt.Product) error {
	_, err := q.Exec(ctx, `
		INSERT INTO qurt.products (`+qurtProductCols+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT DO NOTHING`,
		p.ID, p.StoreID, p.ExternalID, p.Name, p.Description, p.Composition, p.Category, p.PriceTiyin,
		p.WholesaleTiyin, p.WeightGrams, p.ImageURL, p.Available, p.UpdatedAt, p.Stock, p.Reserved)
	return err
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
