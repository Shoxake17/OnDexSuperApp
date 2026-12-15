package catalogstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/catalog/search"
)

// maxSearchResults — `SearchProducts` qaytaradigan eng ko'p natija (bug.md
// 12-band): javob hajmini va skanerlash ishini chegaralaydi - ochiq endpoint.
const maxSearchResults = 100

// PgCatalogRepo — katalog (restoranlar, menyu, kafe kitoblari) PostgreSQL'da,
// `catalog` sxemasida (DB-1, 0087). Avval MongoDB'da edi.
//
// Jadval nomlari DOIM sxema bilan: search_path'ga bog'liq emas.
type PgCatalogRepo struct {
	pool *pgxpool.Pool
	// search — MeiliSearch (ixtiyoriy). nil bo'lsa qidiruv SQL orqali.
	search *search.Client
}

// NewPgCatalogRepo — Postgres katalog ombori.
func NewPgCatalogRepo(pool *pgxpool.Pool) *PgCatalogRepo { return &PgCatalogRepo{pool: pool} }

// SetSearchClient — MeiliSearch'ni ulaydi (nil - uzadi).
func (r *PgCatalogRepo) SetSearchClient(c *search.Client) { r.search = c }

const restaurantCols = `id, name, address, lat, lng, open, logo_url, cover_url, tags, kind, description,
	working_hours, payment_methods, pickup, rating, rating_count, eta_min_minutes, eta_max_minutes,
	multicard_store_id, multicard_app_id, multicard_secret_enc, multicard_store_title,
	multicard_account_masked, multicard_tax_mxik, multicard_tax_package_code,
	scene_3d_url, scene_3d_sha256, scene_3d_bytes`

func scanRestaurant(row pgx.Row) (*catalog.Restaurant, error) {
	var x catalog.Restaurant
	var kind string
	var wh, pm, pk []byte
	err := row.Scan(&x.ID, &x.Name, &x.Address, &x.Lat, &x.Lng, &x.Open, &x.LogoURL, &x.CoverURL, &x.Tags,
		&kind, &x.Description, &wh, &pm, &pk, &x.Rating, &x.RatingCount, &x.ETAMinMinutes, &x.ETAMaxMinutes,
		&x.MulticardStoreID, &x.MulticardAppID, &x.MulticardSecretEnc, &x.MulticardStoreTitle,
		&x.MulticardAccountMasked, &x.MulticardTaxMXIK, &x.MulticardTaxPackageCode,
		&x.Scene3DURL, &x.Scene3DSHA256, &x.Scene3DBytes)
	if err != nil {
		return nil, err
	}
	x.Kind = catalog.RestaurantKind(kind)
	if err := unmarshalOpt(wh, &x.WorkingHours); err != nil {
		return nil, fmt.Errorf("working_hours %s: %w", x.ID, err)
	}
	var ppm *pgPaymentMethods
	if err := unmarshalOpt(pm, &ppm); err != nil {
		return nil, fmt.Errorf("payment_methods %s: %w", x.ID, err)
	}
	x.PaymentMethods = ppm.toDomain()
	if err := unmarshalOpt(pk, &x.Pickup); err != nil {
		return nil, fmt.Errorf("pickup %s: %w", x.ID, err)
	}
	return &x, nil
}

// pgPaymentMethods — to'lov usullarining BAZADAGI ko'rinishi. `OnDexWallet`
// ATAYLAB yo'q: u platforma qoidasi (doim yoqilgan, `PaymentMethods.MarshalJSON`),
// restoran sozlamasi emas - Mongo'da ham saqlanmasdi (`bson:"-"`). Domen
// tipini to'g'ridan-to'g'ri JSON qilsak MarshalJSON uni `true` yozib qo'yardi.
type pgPaymentMethods struct {
	Cash         bool `json:"cash"`
	CardTerminal bool `json:"card_terminal"`
	CardOnline   bool `json:"card_online"`
	Payme        bool `json:"payme"`
	Click        bool `json:"click"`
	Uzum         bool `json:"uzum"`
}

func toPgPayment(p *catalog.PaymentMethods) *pgPaymentMethods {
	if p == nil {
		return nil
	}
	return &pgPaymentMethods{Cash: p.Cash, CardTerminal: p.CardTerminal, CardOnline: p.CardOnline,
		Payme: p.Payme, Click: p.Click, Uzum: p.Uzum}
}

func (p *pgPaymentMethods) toDomain() *catalog.PaymentMethods {
	if p == nil {
		return nil
	}
	return &catalog.PaymentMethods{Cash: p.Cash, CardTerminal: p.CardTerminal, CardOnline: p.CardOnline,
		Payme: p.Payme, Click: p.Click, Uzum: p.Uzum}
}

// unmarshalOpt — NULL/bo'sh JSONB -> nil ko'rsatkich (Mongo'dagi "maydon yo'q").
func unmarshalOpt[T any](raw []byte, dst **T) error {
	if len(raw) == 0 || string(raw) == "null" {
		*dst = nil
		return nil
	}
	v := new(T)
	if err := json.Unmarshal(raw, v); err != nil {
		return err
	}
	*dst = v
	return nil
}

// marshalOpt — nil -> SQL NULL.
func marshalOpt[T any](v *T) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}

func (r *PgCatalogRepo) ListRestaurants(ctx context.Context) ([]*catalog.Restaurant, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+restaurantCols+` FROM catalog.restaurants ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*catalog.Restaurant
	for rows.Next() {
		x, err := scanRestaurant(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, x)
	}
	return list, rows.Err()
}

func (r *PgCatalogRepo) GetRestaurant(ctx context.Context, id string) (*catalog.Restaurant, error) {
	x, err := scanRestaurant(r.pool.QueryRow(ctx,
		`SELECT `+restaurantCols+` FROM catalog.restaurants WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, catalog.ErrNotFound
	}
	return x, err
}

// SaveRestaurant — yangi yoki to'liq almashtirish (Mongo ReplaceOne bilan bir xil:
// bo'shatilgan maydon bo'sh bo'lib yoziladi, eski qiymat qolmaydi).
func (r *PgCatalogRepo) SaveRestaurant(ctx context.Context, x *catalog.Restaurant) error {
	return saveRestaurant(ctx, r.pool, x)
}

func saveRestaurant(ctx context.Context, q execer, x *catalog.Restaurant) error {
	wh, err := marshalOpt(x.WorkingHours)
	if err != nil {
		return err
	}
	pm, err := marshalOpt(toPgPayment(x.PaymentMethods))
	if err != nil {
		return err
	}
	pk, err := marshalOpt(x.Pickup)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO catalog.restaurants (`+restaurantCols+`, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,
		        $19,$20,$21,$22,$23,$24,$25,$26,$27,$28, now())
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name, address = EXCLUDED.address, lat = EXCLUDED.lat, lng = EXCLUDED.lng,
			open = EXCLUDED.open, logo_url = EXCLUDED.logo_url, cover_url = EXCLUDED.cover_url,
			tags = EXCLUDED.tags, kind = EXCLUDED.kind, description = EXCLUDED.description,
			working_hours = EXCLUDED.working_hours, payment_methods = EXCLUDED.payment_methods,
			pickup = EXCLUDED.pickup, rating = EXCLUDED.rating, rating_count = EXCLUDED.rating_count,
			eta_min_minutes = EXCLUDED.eta_min_minutes, eta_max_minutes = EXCLUDED.eta_max_minutes,
			multicard_store_id = EXCLUDED.multicard_store_id, multicard_app_id = EXCLUDED.multicard_app_id,
			multicard_secret_enc = EXCLUDED.multicard_secret_enc,
			multicard_store_title = EXCLUDED.multicard_store_title,
			multicard_account_masked = EXCLUDED.multicard_account_masked,
			multicard_tax_mxik = EXCLUDED.multicard_tax_mxik,
			multicard_tax_package_code = EXCLUDED.multicard_tax_package_code,
			scene_3d_url = EXCLUDED.scene_3d_url, scene_3d_sha256 = EXCLUDED.scene_3d_sha256,
			scene_3d_bytes = EXCLUDED.scene_3d_bytes, updated_at = now()`,
		x.ID, x.Name, x.Address, x.Lat, x.Lng, x.Open, x.LogoURL, x.CoverURL, x.Tags,
		string(x.Kind), x.Description, wh, pm, pk, x.Rating, x.RatingCount, x.ETAMinMinutes, x.ETAMaxMinutes,
		x.MulticardStoreID, x.MulticardAppID, x.MulticardSecretEnc, x.MulticardStoreTitle,
		x.MulticardAccountMasked, x.MulticardTaxMXIK, x.MulticardTaxPackageCode,
		x.Scene3DURL, x.Scene3DSHA256, x.Scene3DBytes)
	return err
}

// DeleteRestaurant — menyu va restoran BITTA tranzaksiyada (Mongo'da bu
// imkonsiz edi).
func (r *PgCatalogRepo) DeleteRestaurant(ctx context.Context, id string) error {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM catalog.restaurants WHERE id = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return catalog.ErrNotFound
		}
		_, err = tx.Exec(ctx, `DELETE FROM catalog.products WHERE restaurant_id = $1`, id)
		return err
	})
	if err != nil {
		return err
	}
	if r.search != nil {
		if err := r.search.DeleteByRestaurant(ctx, id); err != nil {
			slog.Warn("MeiliSearch'dan restoran taomlarini o'chirish muvaffaqiyatsiz", "restaurant_id", id, "err", err)
		}
	}
	return nil
}

const productCols = `id, restaurant_id, name, category, price_tiyin, discount_price_tiyin,
	wholesale_price_tiyin, stock, weight, weight_unit, description, prep_time_text, image_url,
	available, model_3d_url, model_3d_status, model_3d_task_id, modifiers, fiscal_mxik, fiscal_package_code`

func scanProduct(row pgx.Row) (*catalog.Product, error) {
	var p catalog.Product
	var mods []byte
	err := row.Scan(&p.ID, &p.RestaurantID, &p.Name, &p.Category, &p.PriceTiyin, &p.DiscountPriceTiyin,
		&p.WholesalePriceTiyin, &p.Stock, &p.Weight, &p.WeightUnit, &p.Description, &p.PrepTimeText,
		&p.ImageURL, &p.Available, &p.Model3DURL, &p.Model3DStatus, &p.Model3DTaskID, &mods, &p.MXIK, &p.PackageCode)
	if err != nil {
		return nil, err
	}
	if len(mods) > 2 { // "[]" - qo'shimchasiz
		if err := json.Unmarshal(mods, &p.Modifiers); err != nil {
			return nil, err
		}
	}
	return &p, nil
}

func (r *PgCatalogRepo) products(ctx context.Context, sql string, args ...any) ([]*catalog.Product, error) {
	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*catalog.Product
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func (r *PgCatalogRepo) ListProducts(ctx context.Context, restaurantID string) ([]*catalog.Product, error) {
	return r.products(ctx, `SELECT `+productCols+` FROM catalog.products
		WHERE restaurant_id = $1 ORDER BY name, id`, restaurantID)
}

func (r *PgCatalogRepo) GetProductsByIDs(ctx context.Context, ids []string) ([]*catalog.Product, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return r.products(ctx, `SELECT `+productCols+` FROM catalog.products WHERE id = ANY($1)`, ids)
}

func (r *PgCatalogRepo) SaveProduct(ctx context.Context, p *catalog.Product) error {
	if err := saveProduct(ctx, r.pool, p); err != nil {
		return err
	}
	r.indexProductBestEffort(ctx, p)
	return nil
}

func saveProduct(ctx context.Context, q execer, p *catalog.Product) error {
	_, err := q.Exec(ctx, `
		INSERT INTO catalog.products (`+productCols+`, search_name, search_category, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22, now())
		ON CONFLICT (id) DO UPDATE SET
			restaurant_id = EXCLUDED.restaurant_id, name = EXCLUDED.name, category = EXCLUDED.category,
			price_tiyin = EXCLUDED.price_tiyin, discount_price_tiyin = EXCLUDED.discount_price_tiyin,
			wholesale_price_tiyin = EXCLUDED.wholesale_price_tiyin, stock = EXCLUDED.stock,
			weight = EXCLUDED.weight, weight_unit = EXCLUDED.weight_unit,
			description = EXCLUDED.description, prep_time_text = EXCLUDED.prep_time_text,
			image_url = EXCLUDED.image_url, available = EXCLUDED.available,
			model_3d_url = EXCLUDED.model_3d_url, model_3d_status = EXCLUDED.model_3d_status,
			model_3d_task_id = EXCLUDED.model_3d_task_id, modifiers = EXCLUDED.modifiers,
			fiscal_mxik = EXCLUDED.fiscal_mxik, fiscal_package_code = EXCLUDED.fiscal_package_code,
			search_name = EXCLUDED.search_name, search_category = EXCLUDED.search_category,
			updated_at = now()`,
		p.ID, p.RestaurantID, p.Name, p.Category, p.PriceTiyin, p.DiscountPriceTiyin,
		p.WholesalePriceTiyin, p.Stock, p.Weight, p.WeightUnit, p.Description, p.PrepTimeText,
		p.ImageURL, p.Available, p.Model3DURL, p.Model3DStatus, p.Model3DTaskID, modifiersJSON(p.Modifiers),
		p.MXIK, p.PackageCode,
		catalog.NormalizeForSearch(p.Name), catalog.NormalizeForSearch(p.Category))
	return err
}

func modifiersJSON(m []catalog.ModifierGroup) []byte {
	if len(m) == 0 {
		return []byte("[]")
	}
	b, err := json.Marshal(m)
	if err != nil {
		return []byte("[]")
	}
	return b
}

func (r *PgCatalogRepo) DeleteProduct(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM catalog.products WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return catalog.ErrNotFound
	}
	if r.search != nil {
		if err := r.search.DeleteProduct(ctx, id); err != nil {
			slog.Warn("MeiliSearch'dan o'chirish muvaffaqiyatsiz", "product_id", id, "err", err)
		}
	}
	return nil
}

// SearchProducts — nom yoki turkum bo'yicha (catalog.NormalizeForSearch
// solishtiruvi, Mongo skaneri bilan bir xil semantika). MeiliSearch ulangan
// bo'lsa avval u; yiqilsa SQL'ga qaytiladi. Natija `maxSearchResults` bilan
// chegaralangan - ochiq endpoint bazani band qila olmaydi (bug.md 12).
func (r *PgCatalogRepo) SearchProducts(ctx context.Context, query string) ([]*catalog.ProductSearchResult, error) {
	nq := catalog.NormalizeForSearch(query)
	if nq == "" {
		return nil, nil
	}
	var list []*catalog.Product
	var err error
	if r.search != nil {
		list, err = r.searchViaMeili(ctx, query)
		if err != nil {
			slog.Warn("MeiliSearch so'rovi muvaffaqiyatsiz - SQL qidiruviga qaytildi", "err", err)
			list = nil
		}
	}
	if r.search == nil || err != nil {
		// nq faqat harf va raqamdan iborat (NormalizeForSearch) - LIKE
		// maxsus belgilari (% _) bo'lishi mumkin emas.
		list, err = r.products(ctx, `SELECT `+productCols+` FROM catalog.products
			WHERE available AND (search_name LIKE '%' || $1 || '%' OR search_category LIKE '%' || $1 || '%')
			ORDER BY name, id LIMIT $2`, nq, maxSearchResults)
		if err != nil {
			return nil, err
		}
	}
	return r.attachRestaurants(ctx, list)
}

// searchViaMeili — indeks faqat "qaysi ID'lar mos" javobini beradi; narx va
// mavjudlik har doim bazadan (Meili tartibi saqlanadi).
func (r *PgCatalogRepo) searchViaMeili(ctx context.Context, query string) ([]*catalog.Product, error) {
	ids, err := r.search.Search(ctx, query)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	found, err := r.GetProductsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*catalog.Product, len(found))
	for _, p := range found {
		byID[p.ID] = p
	}
	out := make([]*catalog.Product, 0, len(ids))
	for _, id := range ids {
		if p, ok := byID[id]; ok && p.Available {
			out = append(out, p)
		}
	}
	return out, nil
}

// attachRestaurants — natijaga restoran ma'lumoti (BITTA so'rov). Ulgurji narx
// va 3D ichki holati `PublicView` bilan kesiladi (qidiruv - ochiq endpoint).
func (r *PgCatalogRepo) attachRestaurants(ctx context.Context, list []*catalog.Product) ([]*catalog.ProductSearchResult, error) {
	if len(list) == 0 {
		return nil, nil
	}
	var restIDs []string
	seen := map[string]bool{}
	out := make([]*catalog.ProductSearchResult, 0, len(list))
	for _, p := range list {
		if p.RestaurantID != "" && !seen[p.RestaurantID] {
			seen[p.RestaurantID] = true
			restIDs = append(restIDs, p.RestaurantID)
		}
		out = append(out, &catalog.ProductSearchResult{Product: p.PublicView()})
	}
	rows, err := r.pool.Query(ctx, `SELECT `+restaurantCols+` FROM catalog.restaurants WHERE id = ANY($1)`, restIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rests := map[string]*catalog.Restaurant{}
	for rows.Next() {
		x, err := scanRestaurant(rows)
		if err != nil {
			return nil, err
		}
		rests[x.ID] = x
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, it := range out {
		if rest, ok := rests[it.RestaurantID]; ok {
			it.AttachRestaurant(rest)
		}
	}
	return out, nil
}

// ReindexSearch — barcha mahsulotlarni MeiliSearch'ga qayta yuklaydi.
func (r *PgCatalogRepo) ReindexSearch(ctx context.Context) error {
	if r.search == nil {
		return nil
	}
	rows, err := r.pool.Query(ctx, `SELECT id, restaurant_id, name, category, available FROM catalog.products`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var docs []search.ProductDoc
	for rows.Next() {
		var d search.ProductDoc
		if err := rows.Scan(&d.ID, &d.RestaurantID, &d.Name, &d.Category, &d.Available); err != nil {
			return err
		}
		docs = append(docs, d)
	}
	if err := rows.Err(); err != nil || len(docs) == 0 {
		return err
	}
	return r.search.IndexProducts(ctx, docs)
}

func (r *PgCatalogRepo) indexProductBestEffort(ctx context.Context, p *catalog.Product) {
	if r.search == nil {
		return
	}
	if err := r.search.IndexProducts(ctx, []search.ProductDoc{{
		ID: p.ID, RestaurantID: p.RestaurantID, Name: p.Name, Category: p.Category, Available: p.Available,
	}}); err != nil {
		slog.Warn("MeiliSearch indekslash muvaffaqiyatsiz", "product_id", p.ID, "err", err)
	}
}

// SeedDemoCatalogPg — dev uchun demo restoran va menyu; mavjudiga tegmaydi.
func SeedDemoCatalogPg(ctx context.Context, pool *pgxpool.Pool) error {
	for _, x := range DemoRestaurants() {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog.restaurants WHERE id = $1)`, x.ID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if err := saveRestaurant(ctx, pool, &x); err != nil {
				return err
			}
		}
	}
	for _, p := range DemoProducts() {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog.products WHERE id = $1)`, p.ID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if err := saveProduct(ctx, pool, &p); err != nil {
				return err
			}
		}
	}
	return nil
}
