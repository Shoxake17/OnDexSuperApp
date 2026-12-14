package catalogstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/catalog/promotions"
)

// execer — pool yoki tranzaksiya (import bitta tranzaksiyada yozadi).
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// ---------------------------------------------------------------- kitoblar

// ListBooks — restoran kitoblari. `withText=false` - matn (400 KB gacha)
// qaytmaydi; sahifa manzillari qaytadi (admin "sahifalar tayyormi" ko'radi).
func (r *PgCatalogRepo) ListBooks(ctx context.Context, restaurantID string, withText bool) ([]*catalog.Book, error) {
	textCol := `''`
	if withText {
		textCol = `text`
	}
	rows, err := r.pool.Query(ctx, `SELECT id, restaurant_id, title, author, cover_url, pdf_url, `+textCol+`,
		pages, active, created_at FROM catalog.books WHERE restaurant_id = $1 ORDER BY title, id`, restaurantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*catalog.Book{}
	for rows.Next() {
		b, err := scanBook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func scanBook(row pgx.Row) (*catalog.Book, error) {
	var b catalog.Book
	err := row.Scan(&b.ID, &b.RestaurantID, &b.Title, &b.Author, &b.CoverURL, &b.PDFURL, &b.Text,
		&b.Pages, &b.Active, &b.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// GetBook — bitta kitob, matni bilan.
func (r *PgCatalogRepo) GetBook(ctx context.Context, id string) (*catalog.Book, error) {
	b, err := scanBook(r.pool.QueryRow(ctx, `SELECT id, restaurant_id, title, author, cover_url, pdf_url,
		text, pages, active, created_at FROM catalog.books WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, catalog.ErrNotFound
	}
	return b, err
}

func (r *PgCatalogRepo) SaveBook(ctx context.Context, b *catalog.Book) error {
	return saveBook(ctx, r.pool, b)
}

func saveBook(ctx context.Context, q execer, b *catalog.Book) error {
	pages := b.Pages
	if pages == nil {
		pages = []string{}
	}
	_, err := q.Exec(ctx, `
		INSERT INTO catalog.books (id, restaurant_id, title, author, cover_url, pdf_url, text, pages, active, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (id) DO UPDATE SET
			restaurant_id = EXCLUDED.restaurant_id, title = EXCLUDED.title, author = EXCLUDED.author,
			cover_url = EXCLUDED.cover_url, pdf_url = EXCLUDED.pdf_url, text = EXCLUDED.text,
			pages = EXCLUDED.pages, active = EXCLUDED.active, created_at = EXCLUDED.created_at`,
		b.ID, b.RestaurantID, b.Title, b.Author, b.CoverURL, b.PDFURL, b.Text, pages, b.Active, b.CreatedAt)
	return err
}

func (r *PgCatalogRepo) DeleteBook(ctx context.Context, id string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM catalog.books WHERE id = $1`, id)
	return err
}

// ---------------------------------------------------------------- aksiyalar

// PgPromotionsRepo — aksiyalar `catalog.promotions` da (DB-1).
type PgPromotionsRepo struct{ pool *pgxpool.Pool }

// NewPgPromotionsRepo — Postgres aksiya ombori.
func NewPgPromotionsRepo(pool *pgxpool.Pool) *PgPromotionsRepo { return &PgPromotionsRepo{pool: pool} }

const promotionCols = `id, restaurant_id, name, description, type, discount_unit, discount_value,
	min_order_amount_tiyin, max_discount_amount_tiyin, start_at, end_at, indefinite, active,
	applies_to_products, applies_to_orders, applies_to_categories, target_product_ids,
	target_categories, min_previous_orders, usage_count, sales_total_tiyin, image_url, created_at, rules`

func scanPromotion(row pgx.Row) (*promotions.Promotion, error) {
	var p promotions.Promotion
	var typ, unit string
	err := row.Scan(&p.ID, &p.RestaurantID, &p.Name, &p.Description, &typ, &unit, &p.DiscountValue,
		&p.MinOrderAmountTiyin, &p.MaxDiscountAmountTiyin, &p.StartAt, &p.EndAt, &p.Indefinite, &p.Active,
		&p.AppliesToProducts, &p.AppliesToOrders, &p.AppliesToCategories, &p.TargetProductIDs,
		&p.TargetCategories, &p.MinPreviousOrders, &p.UsageCount, &p.SalesTotalTiyin, &p.ImageURL, &p.CreatedAt, &p.Rules)
	if err != nil {
		return nil, err
	}
	p.Type, p.DiscountUnit = promotions.Type(typ), promotions.DiscountUnit(unit)
	return &p, nil
}

func (r *PgPromotionsRepo) ListByRestaurant(ctx context.Context, restaurantID string) ([]*promotions.Promotion, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+promotionCols+` FROM catalog.promotions
		WHERE restaurant_id = $1 ORDER BY created_at DESC, id`, restaurantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*promotions.Promotion
	for rows.Next() {
		p, err := scanPromotion(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func (r *PgPromotionsRepo) GetByID(ctx context.Context, id string) (*promotions.Promotion, error) {
	p, err := scanPromotion(r.pool.QueryRow(ctx, `SELECT `+promotionCols+` FROM catalog.promotions WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, promotions.ErrNotFound
	}
	return p, err
}

func (r *PgPromotionsRepo) Save(ctx context.Context, p *promotions.Promotion) error {
	return savePromotion(ctx, r.pool, p)
}

func savePromotion(ctx context.Context, q execer, p *promotions.Promotion) error {
	nz := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return s
	}
	_, err := q.Exec(ctx, `
		INSERT INTO catalog.promotions (`+promotionCols+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)
		ON CONFLICT (id) DO UPDATE SET
			restaurant_id = EXCLUDED.restaurant_id, name = EXCLUDED.name, description = EXCLUDED.description,
			type = EXCLUDED.type, discount_unit = EXCLUDED.discount_unit, discount_value = EXCLUDED.discount_value,
			min_order_amount_tiyin = EXCLUDED.min_order_amount_tiyin,
			max_discount_amount_tiyin = EXCLUDED.max_discount_amount_tiyin,
			start_at = EXCLUDED.start_at, end_at = EXCLUDED.end_at, indefinite = EXCLUDED.indefinite,
			active = EXCLUDED.active, applies_to_products = EXCLUDED.applies_to_products,
			applies_to_orders = EXCLUDED.applies_to_orders, applies_to_categories = EXCLUDED.applies_to_categories,
			target_product_ids = EXCLUDED.target_product_ids, target_categories = EXCLUDED.target_categories,
			min_previous_orders = EXCLUDED.min_previous_orders, usage_count = EXCLUDED.usage_count,
			sales_total_tiyin = EXCLUDED.sales_total_tiyin, image_url = EXCLUDED.image_url,
			created_at = EXCLUDED.created_at, rules = EXCLUDED.rules`,
		p.ID, p.RestaurantID, p.Name, p.Description, string(p.Type), string(p.DiscountUnit), p.DiscountValue,
		p.MinOrderAmountTiyin, p.MaxDiscountAmountTiyin, p.StartAt, p.EndAt, p.Indefinite, p.Active,
		p.AppliesToProducts, p.AppliesToOrders, p.AppliesToCategories, nz(p.TargetProductIDs),
		nz(p.TargetCategories), p.MinPreviousOrders, p.UsageCount, p.SalesTotalTiyin, p.ImageURL, p.CreatedAt, p.Rules)
	return err
}

func (r *PgPromotionsRepo) Delete(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM catalog.promotions WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return promotions.ErrNotFound
	}
	return nil
}

func (r *PgPromotionsRepo) DeleteByRestaurant(ctx context.Context, restaurantID string) (int, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM catalog.promotions WHERE restaurant_id = $1`, restaurantID)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// IncrementUsage — atomik (+1 va summa) - parallel checkout'lar yo'qolmaydi.
func (r *PgPromotionsRepo) IncrementUsage(ctx context.Context, id string, amountTiyin int64) error {
	tag, err := r.pool.Exec(ctx, `UPDATE catalog.promotions
		SET usage_count = usage_count + 1, sales_total_tiyin = sales_total_tiyin + $2 WHERE id = $1`, id, amountTiyin)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return promotions.ErrNotFound
	}
	return nil
}
