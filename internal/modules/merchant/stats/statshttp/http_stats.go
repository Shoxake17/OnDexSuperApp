package statshttp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"chustapp/internal/kit/cache"
	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/merchant/stats"
	"chustapp/internal/modules/orders"
)

// HTTP — MM-1.3: shu modul endpointlari. Bog'liqliklarni kompozitsiya
// ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth                 users.AuthFunc
	Cache                *cache.Cache
	CatalogRepo          catalog.Repository
	HistoryLimiter       *ratelimit.Limiter
	HistorySource        stats.HistorySource
	RestaurantOrderViews func(ctx context.Context, list []*orders.Order) []map[string]any
	StatsLimiter         *ratelimit.Limiter
	StatsSource          stats.Source
	// POSSource — kassa (Poster) sotuvlari; nil - kassa moduli o'chiq.
	POSSource stats.POSSource
}

// statsCacheTTL — bir xil so'rov (restoran + davr + o'lcham) shuncha vaqt
// bazaga qayta bormaydi. Yangi buyurtma statistikada eng ko'pi bilan
// shuncha kechikib ko'rinadi.
const statsCacheTTL = 60 * time.Second

// statsQueryTimeout — bir so'rov uchun bazaga ajratilgan vaqt.
const statsQueryTimeout = 20 * time.Second

func statsCacheKey(restaurantID string, q stats.Query) string {
	return "cache:stats:" + restaurantID + ":" + q.From.Format("2006-01-02") + ":" +
		q.To.Format("2006-01-02") + ":" + string(q.Granularity)
}

// orderHistoryResponse — `GET /restaurants/{id}/orders/history` javobi.
type orderHistoryResponse struct {
	Orders []map[string]any `json:"orders"`
	// NextCursor — bo'sh bo'lsa ro'yxat tugagan.
	NextCursor string `json:"next_cursor"`
	// Summary — faqat birinchi sahifada (kursorsiz so'rovda).
	Summary *stats.Lifetime `json:"summary,omitempty"`
}

func (h *HTTP) RegisterStatsRoutes(mux *http.ServeMux) {
	// GET /restaurants/{id}/stats?from=YYYY-MM-DD&to=YYYY-MM-DD&granularity=day|week|month
	//
	// ┌─ XAVFSIZLIK ───────────────────────────────────────────────────┐
	//  * Faqat restoran xodimi (O'Z restorani) va admin. Affitsiant
	//    ATAYLAB yo'q: tushum — moliyaviy ma'lumot.
	//  * Egalik tekshiruvi HAMMA narsadan oldin — hatto "xizmat
	//    ulanmagan" javobidan ham. Aks holda begona restoran ID'si
	//    bilan kelgan so'rov 503 olib, bu ID mavjudligi haqida signal
	//    berardi (`TestTenancyMatrix` shuni tekshiradi).
	//  * Javobda shaxsiy ma'lumot YO'Q: mijoz ID'lari faqat sanash
	//    uchun ishlatiladi, hech biri qaytarilmaydi.
	//  * Kesh o'tkazib yuborilganda (haqiqiy baza ishi) xodim bo'yicha
	//    tezlik chegarasi bor — bir so'rov bir yillik davrni o'qishi
	//    mumkin.
	// └────────────────────────────────────────────────────────────────┘
	mux.HandleFunc("GET /restaurants/{id}/stats", h.Auth([]users.Role{users.RoleRestaurant, users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID := r.PathValue("id")
			claims := users.ClaimsFrom(r)
			if claims.Role == users.RoleRestaurant && claims.EntityID != restaurantID {
				httpx.Error(w, http.StatusForbidden, errors.New("boshqa restoran statistikasini ko'rib bo'lmaydi"))
				return
			}
			if h.StatsSource == nil {
				httpx.Unavailable(w, "statistika xizmati ulanmagan")
				return
			}

			qv := r.URL.Query()
			q, err := stats.ParseQuery(qv.Get("from"), qv.Get("to"), qv.Get("granularity"), time.Now())
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}

			// Admin mavjud bo'lmagan ID bilan kelsa, "hammasi nol" degan
			// ishonarli, lekin yolg'on javob o'rniga aniq 404.
			if !h.restaurantExists(w, r, restaurantID) {
				return
			}

			key := statsCacheKey(restaurantID, q)
			var cached stats.Result
			if h.Cache.GetJSON(r.Context(), key, &cached) {
				httpx.WriteJSON(w, http.StatusOK, cached)
				return
			}

			if ok, wait := h.StatsLimiter.AllowWithWait(claims.Subject); !ok {
				httpx.TooManyRequests(w, wait)
				return
			}

			ctx, cancel := context.WithTimeout(r.Context(), statsQueryTimeout)
			defer cancel()

			rows, err := h.StatsSource.StatRows(ctx, restaurantID, q.PrevFrom(), q.End(), q.From, stats.MaxRows)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			if len(rows) > stats.MaxRows {
				httpx.Error(w, http.StatusUnprocessableEntity, stats.ErrTooManyRows)
				return
			}
			first, err := h.StatsSource.FirstOrderAt(ctx, restaurantID, stats.CustomerIDs(rows))
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}

			res := stats.Compute(q, rows, first)
			if h.POSSource != nil {
				pos, err := h.POSSource.POSStats(ctx, restaurantID, q.From, q.End())
				if err != nil {
					httpx.Error(w, http.StatusInternalServerError, err)
					return
				}
				res.POS = pos
			}
			h.Cache.SetJSON(r.Context(), key, res, statsCacheTTL)
			httpx.WriteJSON(w, http.StatusOK, res)
		}))

	// GET /restaurants/{id}/orders/history?status=all|in_progress|completed|cancelled&limit=30&cursor=...&from=YYYY-MM-DD&to=YYYY-MM-DD
	//
	// "Barcha buyurtmalar" sahifasi: eng yangisidan, kursor bilan
	// sahifalab. `from`/`to` berilmasa — restoran ochilgandan beri.
	// Birinchi sahifada shu davr xulosasi (`summary`) ham qaytadi.
	//
	// ┌─ XAVFSIZLIK ───────────────────────────────────────────────────┐
	//  * Rollar va egalik — `GET /restaurants/{id}/orders` bilan AYNAN
	//    bir xil, mijoz telefoni ham o'sha darajada qo'shiladi
	//    (`restaurantOrderViews`). Affitsiant yo'q: unga faqat o'z
	//    stollari ko'rinadi (`routes_waiter.go`).
	//  * Egalik tekshiruvi 503/400 dan OLDIN (`TestTenancyMatrix`).
	//  * Kursor ichida sir yo'q va u faqat "shu vaqtdan eski" shartini
	//    beradi — restoran sharti har doim tokendan tekshirilgan
	//    yo'ldan olinadi, ya'ni soxta kursor begona buyurtma ochmaydi.
	//  * Xulosa KESHLANMAYDI: chiplardagi sonlar ro'yxat bilan bir
	//    paytdagi holatni ko'rsatsin. Buning o'rniga tezlik chegarasi.
	// └────────────────────────────────────────────────────────────────┘
	mux.HandleFunc("GET /restaurants/{id}/orders/history", h.Auth([]users.Role{users.RoleRestaurant, users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID := r.PathValue("id")
			claims := users.ClaimsFrom(r)
			if claims.Role == users.RoleRestaurant && claims.EntityID != restaurantID {
				httpx.Error(w, http.StatusForbidden, errors.New("boshqa restoran buyurtmalarini ko'rib bo'lmaydi"))
				return
			}
			if h.HistorySource == nil {
				httpx.Unavailable(w, "buyurtmalar tarixi xizmati ulanmagan")
				return
			}

			qv := r.URL.Query()
			status, err := stats.ParseHistoryStatus(qv.Get("status"))
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			limit, err := stats.ParseHistoryLimit(qv.Get("limit"))
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			after, err := stats.ParseCursor(qv.Get("cursor"))
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			period, err := stats.ParseHistoryPeriod(qv.Get("from"), qv.Get("to"), time.Now())
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			query := stats.HistoryQuery{Status: status, After: after, Period: period}

			if !h.restaurantExists(w, r, restaurantID) {
				return
			}
			if ok, wait := h.HistoryLimiter.AllowWithWait(claims.Subject); !ok {
				httpx.TooManyRequests(w, wait)
				return
			}

			ctx, cancel := context.WithTimeout(r.Context(), statsQueryTimeout)
			defer cancel()

			// limit+1: keyingi sahifa bor-yo'qligini qo'shimcha COUNT'siz bilish.
			list, err := h.HistorySource.OrderHistory(ctx, restaurantID, query, limit+1)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			var resp orderHistoryResponse
			if len(list) > limit {
				list = list[:limit]
				resp.NextCursor = stats.CursorOf(list[len(list)-1]).Encode()
			}
			resp.Orders = h.RestaurantOrderViews(ctx, list)

			if after == nil {
				l, err := h.HistorySource.Lifetime(ctx, restaurantID, query.Period)
				if err != nil {
					httpx.Error(w, http.StatusInternalServerError, err)
					return
				}
				resp.Summary = &l
			}
			httpx.WriteJSON(w, http.StatusOK, resp)
		}))
}

// restaurantExists — yo'q bo'lsa 404 (yoki 500) yozib `false` qaytaradi.
func (h *HTTP) restaurantExists(w http.ResponseWriter, r *http.Request, restaurantID string) bool {
	if _, err := h.CatalogRepo.GetRestaurant(r.Context(), restaurantID); err != nil {
		if errors.Is(err, catalog.ErrNotFound) {
			httpx.Error(w, http.StatusNotFound, errors.New("restoran topilmadi"))
			return false
		}
		httpx.Error(w, http.StatusInternalServerError, err)
		return false
	}
	return true
}
