package cataloghttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"chustapp/internal/kit/cache"
	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/catalog/banners"
	"chustapp/internal/modules/catalog/promotions"
	"chustapp/internal/modules/catalog/ratings"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/orders"
	"chustapp/internal/modules/payments"
	"chustapp/internal/modules/payments/mcconnect"
)

// HTTP — MM-1.3: shu modul endpointlari. Bog'liqliklarni kompozitsiya
// ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth                        users.AuthFunc
	BannerRepo                  banners.Repository
	Cache                       *cache.Cache
	CatalogRepo                 catalog.Repository
	DropMenuCache               func(ctx context.Context, restaurantID string)
	DropRestaurantsCache        func(ctx context.Context)
	InvalidateRestaurantDerived func(restaurantID string)
	MC                          *mcconnect.Registry
	MenuJSON                    func(ctx context.Context, restaurantID string) ([]byte, error)
	OptionalAuth                func(next http.HandlerFunc) http.HandlerFunc
	OrderRepo                   orders.Repository
	OrderSvc                    *orders.Service
	Payments                    *payments.Service
	PromotionsRepo              promotions.Repository
	QaFilterRestaurants         func(r *http.Request, list []*catalog.Restaurant) []*catalog.Restaurant
	QaFilterSearch              func(r *http.Request, list []*catalog.ProductSearchResult) []*catalog.ProductSearchResult
	QaHiddenFrom                func(r *http.Request, restaurantID string) bool
	RatingsRepo                 ratings.Repository
	RestaurantOrderViews        func(ctx context.Context, list []*orders.Order) []map[string]any
	RestaurantsList             func(ctx context.Context) ([]*catalog.Restaurant, error)
	SceneViewMany               func(r *http.Request, list []*catalog.Restaurant) []catalog.Restaurant
	SceneViewOne                func(r *http.Request, rest *catalog.Restaurant) catalog.Restaurant
	SendPublicRestaurantEvent   func(restaurantID string, event map[string]any)
	UserRepo                    users.Repository
	VisibleBanners              func(r *http.Request, list []*banners.Banner) []*banners.Banner
	VisibleRestaurants          func(r *http.Request, list []*catalog.Restaurant) []*catalog.Restaurant
}

// registerBannerRoutes — reklama/aksiya bannerlari (`internal/banners`,
// Yandex Eats/Go uslubi): admin panelidan boshqariladi, mijoz ilovasi
// ularni ochiq (auth shart emas) o'qiydi.
//
// `s.BannerRepo == nil` bo'lsa (Postgres ulanmagan, lekin xotira
// zaxirasi ham berilmagan — amalda bo'lmasligi kerak) marshrutlar
// RO'YXATGA OLINMAYDI: ilova 404 aniq javob beradi, "ishlamayapti"
// deb chalkashtirmaydi.
func (h *HTTP) RegisterBannerRoutes(mux *http.ServeMux) {
	if h.BannerRepo == nil {
		return
	}

	// GET /promo-banners — ochiq, faqat FAOL bannerlar, tartib bo'yicha.
	// Mijoz ilovasining restoran sahifasidagi reklama bloki shundan
	// o'qiydi (`CatalogScreen._PromoBannerSection`).
	//
	// `?for_me=1` — `GET /restaurants` bilan AYNAN bir xil shartnoma
	// (`service_area.go`, `visibleBanners`): restoranga bog'langan
	// banner faqat o'sha restoran yetkaza oladigan shahardagi mijozga
	// ko'rinadi — Toshkentdagi restoran banneri Chustlik mijozga
	// chiqmaydi.
	mux.HandleFunc("GET /promo-banners", httpx.PublicCache(5, 30, h.OptionalAuth(
		func(w http.ResponseWriter, r *http.Request) {
			// `?placement=menu|restaurant|store`. Parametr YO'Q bo'lsa — `restaurant`:
			// joylashuv paydo bo'lgunicha chiqarilgan ilovalar shu sahifada
			// bannerlarni ko'rsatardi va o'sha xatti-harakat o'zgarmaydi.
			placement := r.URL.Query().Get("placement")
			if placement == "" {
				placement = banners.PlacementRestaurant
			}
			if !banners.ValidPlacement(placement) {
				httpx.Error(w, http.StatusBadRequest,
					errors.New("placement: menu, restaurant yoki store"))
				return
			}
			list, err := h.BannerRepo.ListActive(r.Context())
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			filtered := make([]*banners.Banner, 0, len(list))
			for _, b := range list {
				bp := b.Placement
				if bp == "" { // eski/qo'lda yaratilgan yozuv: joylashuv belgilanmagan = restoran sahifasi
					bp = banners.PlacementRestaurant
				}
				if bp == placement {
					filtered = append(filtered, b)
				}
			}
			httpx.WriteJSON(w, http.StatusOK, h.VisibleBanners(r, filtered))
		})))

	// GET /admin/banners — HAMMASI (faol va nofaol) — admin panel ro'yxati.
	mux.HandleFunc("GET /admin/banners", h.Auth([]users.Role{users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			list, err := h.BannerRepo.List(r.Context())
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, list)
		}))

	// POST /admin/banners — yangi banner. Rasm OLDINDAN
	// `POST /uploads?type=cover` orqali yuklanadi (admin panel shuni
	// chaqiradi) — bu yerga faqat tayyor URL keladi, alohida yuklash
	// yo'li TAKRORLANMAYDI.
	mux.HandleFunc("POST /admin/banners", h.Auth([]users.Role{users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			var req bannerRequest
			if !decodeBannerRequest(w, r, &req) {
				return
			}
			now := time.Now()
			b := &banners.Banner{ID: httpx.NewID(), CreatedAt: now, UpdatedAt: now}
			if !applyBannerRequest(w, b, &req) {
				return
			}
			if err := h.BannerRepo.Create(r.Context(), b); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusCreated, b)
		}))

	// POST /admin/banners/{id} — tahrirlash (rasm, havola, holat, tartib).
	mux.HandleFunc("POST /admin/banners/{id}", h.Auth([]users.Role{users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			b, err := h.BannerRepo.Get(r.Context(), r.PathValue("id"))
			if err != nil {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			var req bannerRequest
			if !decodeBannerRequest(w, r, &req) {
				return
			}
			if !applyBannerRequest(w, b, &req) {
				return
			}
			b.UpdatedAt = time.Now()
			if err := h.BannerRepo.Update(r.Context(), b); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, b)
		}))

	// DELETE /admin/banners/{id}
	mux.HandleFunc("DELETE /admin/banners/{id}", h.Auth([]users.Role{users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			if err := h.BannerRepo.Delete(r.Context(), r.PathValue("id")); err != nil {
				if errors.Is(err, banners.ErrNotFound) {
					httpx.Error(w, http.StatusNotFound, err)
					return
				}
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]bool{"deleted": true})
		}))
}

// bannerRequest — admin yaratish/tahrirlash so'rovi.
//
// Tahrirlashda ham TO'LIQ holat yuboriladi (admin panel mavjud qiymatlar bilan
// to'ldirilgan oyna ochadi), shuning uchun kelmagan maydon "o'zgarishsiz" EMAS,
// balki bo'sh deb olinadi — xuddi `image_url`/`restaurant_id` da bo'lganidek.
type bannerRequest struct {
	ImageURL     string `json:"image_url"`
	Placement    string `json:"placement"`
	Title        string `json:"title"`
	Subtitle     string `json:"subtitle"`
	ButtonText   string `json:"button_text"`
	Action       string `json:"action"`
	RestaurantID string `json:"restaurant_id"`
	Active       bool   `json:"active"`
	SortOrder    int    `json:"sort_order"`
}

func decodeBannerRequest(w http.ResponseWriter, r *http.Request, req *bannerRequest) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(req); err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return false
	}
	return true
}

// applyBannerRequest — so'rovni bannerga o'tkazadi va HAMMA qoidalarni tekshiradi
// (matn uzunligi, joylashuv, havola mosligi, xavfsiz rasm manzili). Xato bo'lsa
// javobni o'zi yozadi va `false` qaytaradi.
func applyBannerRequest(w http.ResponseWriter, b *banners.Banner, req *bannerRequest) bool {
	if strings.TrimSpace(req.ImageURL) == "" {
		httpx.Error(w, http.StatusBadRequest, errors.New("image_url majburiy"))
		return false
	}
	// Rasm manzili mijoz ilovasida `Image.network` ga beriladi: `javascript:`,
	// `data:`, `http://` rad etiladi (`isSafeMediaURL`).
	if !httpx.IsSafeMediaURL(req.ImageURL) {
		httpx.Error(w, http.StatusBadRequest, errors.New("rasm manzili noto'g'ri"))
		return false
	}
	b.ImageURL = strings.TrimSpace(req.ImageURL)
	b.Placement = req.Placement
	b.Title = req.Title
	b.Subtitle = req.Subtitle
	b.ButtonText = req.ButtonText
	b.Action = req.Action
	b.RestaurantID = req.RestaurantID
	b.Active = req.Active
	b.SortOrder = req.SortOrder
	if err := b.Normalize(); err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return false
	}
	return true
}
