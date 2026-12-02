package httpapi

import (
	"context"
	"sync"
	"time"

	"chustapp/internal/kit/safego"
	"chustapp/internal/kit/ttlcache"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/orders"
)

// ┌─ RESTORANNING HISOBLANADIGAN KO'RSATKICHLARI KESHI (2026-11-12) ────────┐
// `GET /restaurants` va `GET /restaurants/{id}` har bir restoran uchun HAR
// SO'ROVDA reytingni (`restaurant_ratings` AVG/COUNT) va yetkazish vaqti
// oralig'ini (oxirgi `orders.ETASampleSize` ta buyurtmani o'qib) qayta
// hisoblardi. Prod yuklama testida (scripts/loadtest-prod) aynan shu yo'l
// eng sekini edi: ~1000 rps da GET /restaurants p95 4.3 s, buyurtmalar
// ko'paygani sari og'irlashadi.
//
// ZIDDIYATSIZLIK QOIDALARI:
//   - Bu faqat KO'RSATISH uchun ma'lumot. Pul (narx, yetkazish haqi) va
//     ochiq/yopiq holat bu yerdan OLINMAYDI — checkout ularni o'zi qayta
//     hisoblaydi; `open_now` har javobda alohida hisoblanadi.
//   - TTL 60 s: yetkazish vaqti statistik oraliq (oxirgi N buyurtma) — bir
//     daqiqalik eskirish mijoz uchun sezilmaydi.
//   - Yangi baho qo'yilganda shu restoran kaliti DARHOL bekor qilinadi
//     (`routes_ratings.go`) — mijoz o'z bahosini darhol ko'radi.
//   - Bir vaqtda kelgan so'rovlar uchun bazaga BITTA so'rov (singleflight,
//     `ttlcache`); xato keshlanmaydi; bekor qilish epoch bilan poygasiz.
//   - Bir nechta API nusxasida: har nusxaning o'z keshi, eng ko'p 60 s farq
//     (Redis pub/sub bekor qilish — IN-2.2 bilan).
// └─────────────────────────────────────────────────────────────────────────┘

const restaurantDerivedTTL = 60 * time.Second

type restaurantDerived struct {
	rating      float64
	ratingCount int
	etaMin      int
	etaMax      int
	reservable  bool // bron yoqilgan + sig'imli stol bor
	// Yetkazish haqi (kuryer maoshi rejimi, staff.DeliveryFee) — FAQAT
	// ro'yxatda ko'rsatish uchun; checkout uni o'zi qayta hisoblaydi.
	// ONDEXECOSY-551: avval har so'rovda har restoran uchun keshsiz
	// staff so'rovi edi (N restoran = N so'rov). Xodim o'zgarsa kalit
	// darhol bekor qilinadi (routes_staff.go audit).
	fee   int64
	feeOK bool
}

func newRestaurantDerivedCache() *ttlcache.Cache[restaurantDerived] {
	return ttlcache.New[restaurantDerived](restaurantDerivedTTL, 8192)
}

// derivedFor — keshdan yoki (bo'lmasa) bazadan. Manba ulanmagan yoki xato
// bo'lsa nol qiymatlar ("ma'lumot yo'q") qaytadi va KESHLANMAYDI.
func (s *Server) derivedFor(reqCtx context.Context, restaurantID string) restaurantDerived {
	load := func() (restaurantDerived, error) {
		// Yuklash so'rov kontekstidan AJRATILGAN: uni kutayotgan boshqa
		// so'rovlar ham bor (singleflight) — birinchi mijoz sahifani yopsa,
		// qolganlari xato olmasin. Cheksiz kutish ham yo'q (5 s).
		ctx, cancel := context.WithTimeout(context.WithoutCancel(reqCtx), 5*time.Second)
		defer cancel()
		var d restaurantDerived
		if s.RatingsRepo != nil {
			avg, n, err := s.RatingsRepo.Summary(ctx, restaurantID)
			if err != nil {
				return restaurantDerived{}, err
			}
			d.rating, d.ratingCount = avg, n
		}
		if s.OrderRepo != nil {
			list, err := s.OrderRepo.ListByRestaurant(ctx, restaurantID, orders.ETASampleSize)
			if err != nil {
				return restaurantDerived{}, err
			}
			d.etaMin, d.etaMax = orders.ComputeETARange(list)
		}
		// Bron belgisi — xato bo'lsa shunchaki "yo'q" (faqat ko'rsatish).
		if s.ReservationSvc != nil {
			if st, err := s.ReservationSvc.Settings(ctx, restaurantID); err == nil && st.Enabled {
				d.reservable = s.bookableTablesCtx(ctx, restaurantID) > 0
			}
		}
		if s.StaffSvc != nil {
			if fee, err := s.StaffSvc.DeliveryFee(ctx, restaurantID); err == nil {
				d.fee, d.feeOK = fee, true
			}
		}
		return d, nil
	}
	if s.restDerived == nil {
		d, _ := load()
		return d
	}
	d, err := s.restDerived.Get(restaurantID, load)
	if err != nil {
		return restaurantDerived{}
	}
	return d
}

// prefetchDerived — ro'yxatdagi restoranlar keshini PARALLEL to'ldiradi
// (eng ko'pi 8 tadan). Kesh muddati tugaganda `sceneViewMany` har restoran
// uchun 4-5 ta so'rovni KETMA-KET kutardi — GET /restaurants dumidagi
// 0.7-1.1 s (ONDEXECOSY-551). Keshda bori darhol qaytadi.
func (s *Server) prefetchDerived(ctx context.Context, list []*catalog.Restaurant) {
	if s.restDerived == nil || len(list) < 2 {
		return
	}
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, rest := range list {
		if rest == nil {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		id := rest.ID
		safego.Go("restaurants.derived", func() {
			defer func() { <-sem; wg.Done() }()
			s.derivedFor(ctx, id)
		})
	}
	wg.Wait()
}

// invalidateRestaurantDerived — restoran ko'rsatkichlari o'zgardi (yangi baho).
func (s *Server) invalidateRestaurantDerived(restaurantID string) {
	if s.restDerived != nil {
		s.restDerived.Invalidate(restaurantID)
	}
}

func (s *Server) bookableTablesCtx(ctx context.Context, restaurantID string) int {
	if s.TableSvc == nil {
		return 0
	}
	list, err := s.TableSvc.List(ctx, restaurantID)
	if err != nil {
		return 0
	}
	n := 0
	for _, t := range list {
		if t.Active && t.Capacity != nil && *t.Capacity > 0 {
			n++
		}
	}
	return n
}
