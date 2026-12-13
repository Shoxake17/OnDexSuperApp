package couriersstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/modules/couriers"
)

type PgCourierRepo struct{ pool *pgxpool.Pool }

func NewPgCourierRepo(pool *pgxpool.Pool) *PgCourierRepo { return &PgCourierRepo{pool: pool} }

// courierColumns — `online` Courier.Available ga o'qiladi (liniya holati),
// `available` ustuni esa dispatch uchun hosila: online AND NOT busy (0093).
const courierColumns = `id, name, lat, lng, online, approved, vehicle_type, rating, completed_orders, restaurant_id, busy`

func (r *PgCourierRepo) GetByID(ctx context.Context, id string) (*couriers.Courier, error) {
	var c couriers.Courier
	err := r.pool.QueryRow(ctx,
		`SELECT `+courierColumns+` FROM couriers WHERE id = $1`, id,
	).Scan(&c.ID, &c.Name, &c.Lat, &c.Lng, &c.Available, &c.Approved,
		&c.VehicleType, &c.Rating, &c.CompletedOrders, &c.RestaurantID, &c.Busy)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, couriers.ErrNoCourier
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *PgCourierRepo) Create(ctx context.Context, c *couriers.Courier) error {
	if c.VehicleType == "" {
		c.VehicleType = couriers.VehicleMoped
	}
	if c.Rating == 0 {
		c.Rating = 5.0
	}
	_, err := r.pool.Exec(ctx,
		`INSERT INTO couriers (id, name, lat, lng, available, approved, vehicle_type, rating, completed_orders, restaurant_id, online, busy)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		c.ID, c.Name, c.Lat, c.Lng, c.Available && !c.Busy, c.Approved, c.VehicleType, c.Rating, c.CompletedOrders, c.RestaurantID,
		c.Available, c.Busy)
	return err
}

// SetName — restoran xodim yozuvidagi ism o'zgarganda.
func (r *PgCourierRepo) SetName(ctx context.Context, id, name string) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE couriers SET name = $2, updated_at = now() WHERE id = $1 AND deleted_at IS NULL`, id, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return couriers.ErrNoCourier
	}
	return nil
}

func (r *PgCourierRepo) ListAll(ctx context.Context) ([]*couriers.Courier, error) {
	// `deleted_at IS NULL` — o'chirilgan kuryer superadmin ro'yxatida
	// ham ko'rinmaydi (yozuv faqat buyurtma tarixi uchun qoladi,
	// qarang: `SoftDelete`).
	rows, err := r.pool.Query(ctx,
		`SELECT `+courierColumns+` FROM couriers WHERE deleted_at IS NULL ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCouriers(rows)
}

// IncrementCompletedOrders — buyurtma "delivered" bo'lganda +1. Haqiqiy,
// obyektiv tajriba hisoblagichi — ScoreCandidates shundan foydalanadi.
func (r *PgCourierRepo) IncrementCompletedOrders(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE couriers SET completed_orders = completed_orders + 1, updated_at = now() WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return couriers.ErrNoCourier
	}
	return nil
}

// SoftDelete — interfeys izohiga qarang (`couriers.Repository`).
//
// Ism ATAYLAB bo'sh satrga emas, aniq belgiga almashtiriladi: buyurtma
// tarixida "kuryer: —" o'rniga "o'chirilgan akkaunt" ko'rinishi kerak,
// aks holda ma'lumot yo'qolgandek tuyulardi.
func (r *PgCourierRepo) SoftDelete(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE couriers
		    SET deleted_at = now(), name = 'O''chirilgan kuryer',
		        available = FALSE, online = FALSE, busy = FALSE, approved = FALSE, updated_at = now()
		  WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return couriers.ErrNoCourier
	}
	return nil
}

func (r *PgCourierRepo) SetApproved(ctx context.Context, id string, approved bool) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE couriers SET approved = $2, updated_at = now() WHERE id = $1`, id, approved)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return couriers.ErrNoCourier
	}
	return nil
}

// ListAvailable — barcha tasdiqlangan va onlayn kuryerlar — bu FAQAT
// nomzodlar havuzi. Ularning qaysi biriga birinchi navbatda taklif
// yuborilishi ETA/reyting/tajriba asosida ScoreCandidates orqali
// hisoblanadi (dispatch.go).
func (r *PgCourierRepo) ListAvailable(ctx context.Context) ([]*couriers.Courier, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+courierColumns+`
		FROM couriers
		WHERE available AND approved AND deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCouriers(rows)
}

// ListAvailableNear — nomzodlarni YAQINLIK bo'yicha DB darajasida
// tanlaydi (migration 0029).
//
// ┌─ SO'ROV NEGA AYNAN SHUNDAY ───────────────────────────────────────┐
//
//	ST_MakePoint($2, $1)  — argumentlar (LNG, LAT), ya'ni X, Y.
//	                        Almashtirilsa kod xatosiz ishlaydi, lekin
//	                        kuryerlar butunlay boshqa joyda bo'ladi.
//	                        Test bilan qoplangan.
//	::geography           — metrlarda hisoblash uchun (geometry bo'lsa
//	                        natija GRADUSDA chiqardi va radius ma'nosiz
//	                        bo'lardi).
//	ST_DWithin            — GiST indeksdan foydalanadi (`&&` +
//	                        `_st_expand`). `ST_Distance(...) < r`
//	                        yozilsa indeks ISHLATILMASDI va har so'rov
//	                        to'liq jadval skanerlashga aylanardi.
//	ORDER BY <->          — eng yaqinidan boshlab.
//	LIMIT                 — Google Distance Matrix pullik, nomzodlar
//	                        soni CHEKLANISHI shart.
//
// └───────────────────────────────────────────────────────────────────┘
//
// `restaurant_id = $6` — havuz QAT'IY (`couriers.Repository` izohi):
// restoran kuryeri boshqa restoranning buyurtmasini hech qachon ko'rmaydi.
func (r *PgCourierRepo) ListAvailableNear(ctx context.Context, pool string, lat, lng float64,
	radiusMeters float64, maxAge time.Duration, limit int) ([]*couriers.Courier, error) {

	// Chegaralar — chaqiruvchi xato qiymat bersa ham so'rov xavfsiz
	// qolsin (LIMIT 0 hech narsa qaytarmasdi, manfiy radius esa
	// PostGIS'da xatoga olib kelardi).
	if limit <= 0 {
		limit = 20
	}
	if radiusMeters <= 0 {
		radiusMeters = 5000
	}

	// maxAge = 0 -> eskilik tekshirilmaydi. `$5::interval` NULL
	// bo'lganda shart o'z-o'zidan TRUE bo'ladi.
	var age any
	if maxAge > 0 {
		age = fmt.Sprintf("%d seconds", int(maxAge.Seconds()))
	}

	rows, err := r.pool.Query(ctx, `
		SELECT `+courierColumns+`
		FROM couriers
		WHERE available AND approved AND deleted_at IS NULL
		  AND restaurant_id = $6
		  AND ($5::interval IS NULL
		       OR location_updated_at IS NULL
		       OR location_updated_at > now() - $5::interval)
		  AND ST_DWithin(
		        location,
		        ST_SetSRID(ST_MakePoint($2, $1), 4326)::geography,
		        $3)
		ORDER BY location <-> ST_SetSRID(ST_MakePoint($2, $1), 4326)::geography
		LIMIT $4`,
		lat, lng, radiusMeters, limit, age, pool)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCouriers(rows)
}

func scanCouriers(rows pgx.Rows) ([]*couriers.Courier, error) {
	var list []*couriers.Courier
	for rows.Next() {
		var c couriers.Courier
		if err := rows.Scan(&c.ID, &c.Name, &c.Lat, &c.Lng, &c.Available, &c.Approved,
			&c.VehicleType, &c.Rating, &c.CompletedOrders, &c.RestaurantID, &c.Busy); err != nil {
			return nil, err
		}
		list = append(list, &c)
	}
	return list, rows.Err()
}

// SetAvailable — liniya holati (online). `available` hosilasi bandlikni hisobga oladi.
func (r *PgCourierRepo) SetAvailable(ctx context.Context, id string, available bool) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE couriers SET online = $2, available = $2 AND NOT busy, updated_at = now() WHERE id = $1`, id, available)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return couriers.ErrNoCourier
	}
	return nil
}

// ClaimIfAvailable — shartli UPDATE (`WHERE available = true`). Postgres
// qatorni yangilash paytida qulflaydi, shuning uchun bir vaqtda kelgan
// ikki chaqiruvdan FAQAT bittasi 1 qator yangilaydi — ikkinchisi 0
// oladi va `false` qaytaradi.
//
// `approved = true` sharti ham SHU YERDA: taklif yuborilgandan keyin,
// lekin kuryer "Qabul qilaman" bosgunga qadar superadmin uni bloklashi
// mumkin (tor, lekin haqiqiy oyna) — busiz bloklangan kuryer buyurtmani
// baribir olib ketardi. Tekshiruvni aynan shu atomik UPDATE ichiga
// qo'yish alohida so'rovdan ko'ra ishonchli (yana race qolmaydi).
func (r *PgCourierRepo) ClaimIfAvailable(ctx context.Context, id string) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE couriers SET busy = true, available = false, updated_at = now()
		 WHERE id = $1 AND available = true AND approved = true`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// Release — yetkazma yakunlandi: band emas; liniyada bo'lsa yana taklif oladi.
func (r *PgCourierRepo) Release(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE couriers SET busy = false, available = online, updated_at = now() WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return couriers.ErrNoCourier
	}
	return nil
}

// UpdateLocation — `location` ustuni GENERATED, ya'ni `lat`/`lng`
// yozilishi bilan O'ZI yangilanadi (migration 0029). Alohida yozish
// SHART EMAS va mumkin ham emas.
//
// `location_updated_at` esa ALOHIDA yangilanadi: `updated_at` boshqa
// amallarda ham o'zgaradi va "joylashuv yangimi?" savoliga javob bera
// olmaydi (0029 dagi izoh).
func (r *PgCourierRepo) UpdateLocation(ctx context.Context, id string, lat, lng float64) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE couriers
		    SET lat = $2, lng = $3,
		        location_updated_at = now(),
		        updated_at = now()
		  WHERE id = $1`, id, lat, lng)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return couriers.ErrNoCourier
	}
	return nil
}

// SeedDemoCouriers — demo kuryerlar (faqat dev muhit uchun; bor bo'lsa tegmaydi).
// Turli transport turlarida — dispatch matching engine'ni haqiqiy sharoitda
// (turli ETA rejimlari bilan) sinash uchun.
func SeedDemoCouriers(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `
		INSERT INTO couriers (id, name, lat, lng, available, approved, vehicle_type, rating, completed_orders, online) VALUES
			('c1', 'Aziz',    41.0056, 71.2378, TRUE, TRUE, 'moped', 5.0, 0, TRUE),
			('c2', 'Bekzod',  41.0010, 71.2400, TRUE, TRUE, 'bike',  5.0, 0, TRUE),
			('c3', 'Doniyor', 40.9980, 71.2330, TRUE, TRUE, 'foot',  5.0, 0, TRUE)
		ON CONFLICT (id) DO NOTHING`)
	if err != nil {
		return err
	}
	// Demo kuryerlarning joylashuvini "yangi", tasdig'ini esa qayta
	// TRUE qilib belgilaymiz.
	//
	// JOYLASHUV — dispatch endi joylashuvi `locationMaxAge` dan eski
	// bo'lgan kuryerni nomzod qilmaydi (migration 0029). Seed bir
	// marta bajarilgani uchun demo kuryerlar bir necha kundan keyin
	// "eskirgan" bo'lib qolardi va DEV muhitda dispatch hech kimni
	// topa olmasdi — sabab esa umuman ko'rinmasdi.
	//
	// ┌─ TASDIQ NEGA SHU YERDA (bug.md 98-band) ──────────────────────┐
	// Avval demo kuryerlarni `0004_courier_approval.sql` migratsiyasi
	// tasdiqlardi — ya'ni PRODUCTION'da ham. Bu xavfsizlik qarorini
	// migratsiyaga topshirish noto'g'ri edi (tasdiqlangan kuryer
	// mijoz manzilini va telefonini ko'radi).
	//
	// Endi u o'sha migratsiyadan olib tashlandi va
	// `0041_revoke_demo_courier_approval.sql` mavjud bazalarda
	// orqaga qaytaradi. Demo yozuvlarning holati esa AYNAN shu
	// yerga — DEV-ONLY seed'ga ko'chdi (`SeedDemoCouriers` faqat
	// `APP_ENV=development` da chaqiriladi).
	//
	// `INSERT ... DO NOTHING` yetarli emas: mavjud dev bazasida
	// yozuvlar allaqachon bor va 0041 ularni `FALSE` qilib qo'yadi.
	// Shuning uchun tasdiq har seed'da QAYTA qo'yiladi.
	// └───────────────────────────────────────────────────────────────┘
	//
	// Faqat DEMO ID'lar (c1..c3) — haqiqiy kuryerlarga tegmaydi.
	_, err = pool.Exec(ctx, `
		UPDATE couriers
		   SET location_updated_at = now(),
		       approved = TRUE
		 WHERE id IN ('c1','c2','c3')`)
	return err
}
