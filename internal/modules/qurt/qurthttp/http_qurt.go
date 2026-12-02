package qurthttp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/modules/couriers"
	"chustapp/internal/modules/identity/revoke"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/media/images"
	"chustapp/internal/modules/notify"
	"chustapp/internal/modules/qurt"
	"chustapp/internal/modules/qurt/qurtorders"
	"chustapp/internal/modules/realtime/ws"
	"chustapp/internal/modules/shop"
)

// HTTP — MM-1.3: shu modul endpointlari. Bog'liqliklarni kompozitsiya
// ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth               users.AuthFunc
	ActiveStoreAccount func(ctx context.Context, c *users.Claims) (*users.User, bool)
	CourierRepo        couriers.Repository
	Hub                *ws.Hub
	ImageStore         images.Store
	Notifier           *notify.Service
	ProductLookup      func(ctx context.Context, barcode string) (string, error)
	QurtOrderSvc       *qurtorders.Service
	QurtRepo           qurt.Repository
	RecordDevice       func(r *http.Request, userID string)
	Revoked            *revoke.Store
	ShopSvc            *shop.Service
	StoreCategoryOf    func(ctx context.Context, c *users.Claims, u *users.User) users.StoreCategory
	StoreNames         func(ctx context.Context, category users.StoreCategory) (map[string]string, error)
	UploadLimiter      *ratelimit.Limiter
	UserRepo           users.Repository
	VerifyBearer       func(ctx context.Context, raw string) (*users.Claims, error)
	WithBusiness       func(ctx context.Context, r *http.Request, c *users.Claims) (*users.Claims, int, error)

	qurtLiveOnce sync.Once
}

// Qurt mahsulotlari uchun limitlar. Ochiq ro'yxat IP bo'yicha; POS (server-server)
// chaqiruvlari klient serveri bo'yicha — u bitta IP, shuning uchun yuqoriroq.
var (
	qurtListLimiter     = ratelimit.New(5, 30).Shared("qurtListLimiter")
	qurtMerchantLimiter = ratelimit.New(100, 400).Shared("qurtMerchantLimiter")
)

// qurtStores — hozir Qurt kategoriyasidagi FAOL do'konlar: ID -> nomi.
//
// Mijozga FAQAT shularning mahsuloti ko'rinadi: admin do'konni qurtdan boshqa
// kategoriyaga o'tkazsa yoki o'chirsa, mahsulotlar darhol yashirinadi
// (ularni o'chirish shart emas — qaytsa, o'z joyida).
func (h *HTTP) qurtStores(ctx context.Context) (map[string]string, error) {
	return h.StoreNames(ctx, users.StoreCategoryQurt)
}

func qurtIDs(m map[string]string) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	return ids
}

// qurtStore — qurt do'koni egasi (markaziy merchant sessiyasidan).
type qurtStore struct {
	UserID   string
	EntityID string
}

// merchantQurtStore — so'rov qurt do'koni EGASINING markaziy sessiyasi bilan
// kelganini tekshiradi.
//
// ┌─ ESKI YO'L OLIB TASHLANDI (Plane ONDEXECOSY-482, 2026-11-21) ───────┐
// Avval POS SERVERI umumiy klient siri (`X-Client-Id/Secret`) va
// `X-Store-User` sarlavhasi bilan chaqirardi — ya'ni bitta sir egasi
// istalgan do'kon nomidan ish ko'ra olardi va bu markaziy auth'dan
// tashqarida edi. Endi FAQAT do'kon egasining OnDex ID sessiyasi
// (Bearer, `verifyBearer`: imzo + bekor qilinganlik). Do'kon QURT ekani va
// akkaunt o'chirilmagani har so'rovda bazadan qayta tekshiriladi:
// kategoriya o'zgarsa ruxsat darhol yo'qoladi.
// └───────────────────────────────────────────────────────────────────┘
func (h *HTTP) merchantQurtStore(w http.ResponseWriter, r *http.Request) (*qurtStore, bool) {
	if h.QurtRepo == nil || h.UserRepo == nil {
		httpx.Unavailable(w, "qurt xizmati sozlanmagan")
		return nil, false
	}
	if httpx.RateLimited(w, qurtMerchantLimiter, httpx.ClientIP(r)) {
		return nil, false
	}
	hv := r.Header.Get("Authorization")
	if !strings.HasPrefix(hv, "Bearer ") {
		httpx.Error(w, http.StatusUnauthorized, errors.New("Authorization: Bearer <token> talab qilinadi"))
		return nil, false
	}
	claims, err := h.VerifyBearer(r.Context(), strings.TrimPrefix(hv, "Bearer "))
	if err != nil {
		httpx.Error(w, http.StatusUnauthorized, err)
		return nil, false
	}
	claims, code, err := h.WithBusiness(r.Context(), r, claims)
	if err != nil {
		httpx.Error(w, code, err)
		return nil, false
	}
	u, ok := h.ActiveStoreAccount(r.Context(), claims)
	if !ok || h.StoreCategoryOf(r.Context(), claims, u) != users.StoreCategoryQurt {
		httpx.Error(w, http.StatusForbidden, errors.New("bu akkaunt qurt do'koni emas"))
		return nil, false
	}
	h.RecordDevice(r, claims.Subject)
	return &qurtStore{UserID: u.ID, EntityID: claims.EntityID}, true
}
func (h *HTTP) RegisterQurtRoutes(mux *http.ServeMux) {
	const maxUploadSize = 5 << 20 // 5MB
	allowedImageExt := map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

	// ── Mijoz ilovasi (ochiq) ──────────────────────────────────────────

	// GET /qurt/products?category=&q=&limit=&offset= — sotuvdagi qurt mahsulotlari.
	// Ulgurji narx va POS kaliti javobda YO'Q.
	mux.HandleFunc("GET /qurt/products", func(w http.ResponseWriter, r *http.Request) {
		if h.QurtRepo == nil {
			httpx.Unavailable(w, "qurt xizmati sozlanmagan")
			return
		}
		if httpx.RateLimited(w, qurtListLimiter, httpx.ClientIP(r)) {
			return
		}
		stores, err := h.qurtStores(r.Context())
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		q := r.URL.Query()

		// ?ids=a,b,c — savatni YANGILASH uchun: shu mahsulotlarning hozirgi holati
		// (narx, qoldiq). Sotuvda yo'q yoki qurt bo'lmagan do'kon mahsuloti javobda
		// yo'q — mijoz ularni savatdan olib tashlaydi. Qoldiq tez o'zgargani uchun keshlanmaydi.
		if raw := strings.TrimSpace(q.Get("ids")); raw != "" {
			ids := strings.Split(raw, ",")
			if len(ids) > 50 {
				httpx.Error(w, http.StatusBadRequest, errors.New("ko'pi bilan 50 ta mahsulot"))
				return
			}
			for _, id := range ids {
				if !qurt.ValidExternalID(id) {
					httpx.Error(w, http.StatusBadRequest, errors.New("mahsulot ID'si noto'g'ri"))
					return
				}
			}
			found, err := h.QurtRepo.GetMany(r.Context(), ids)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			items := []*qurt.Product{}
			for _, p := range found {
				if name, ok := stores[p.StoreID]; ok && p.Available {
					p.StoreName = name
					items = append(items, p)
				}
			}
			w.Header().Set("Cache-Control", "no-store")
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
			return
		}

		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 || limit > 100 {
			limit = 50
		}
		offset, _ := strconv.Atoi(q.Get("offset"))
		if offset < 0 || offset > 10_000 {
			offset = 0
		}
		query := strings.TrimSpace(q.Get("q"))
		if len([]rune(query)) > 64 {
			query = string([]rune(query)[:64])
		}
		items, err := h.QurtRepo.List(r.Context(), qurt.Filter{
			StoreIDs: qurtIDs(stores),
			Category: strings.TrimSpace(q.Get("category")),
			Query:    query, Limit: limit, Offset: offset,
		})
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		if items == nil {
			items = []*qurt.Product{}
		}
		for _, p := range items {
			p.StoreName = stores[p.StoreID]
		}
		w.Header().Set("Cache-Control", "public, max-age=15")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
	})

	// GET /qurt/categories — sotuvdagi mahsulotlar kategoriyalari.
	mux.HandleFunc("GET /qurt/categories", func(w http.ResponseWriter, r *http.Request) {
		if h.QurtRepo == nil {
			httpx.Unavailable(w, "qurt xizmati sozlanmagan")
			return
		}
		if httpx.RateLimited(w, qurtListLimiter, httpx.ClientIP(r)) {
			return
		}
		stores, err := h.qurtStores(r.Context())
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		cats, err := h.QurtRepo.Categories(r.Context(), qurtIDs(stores))
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		if cats == nil {
			cats = []string{}
		}
		w.Header().Set("Cache-Control", "public, max-age=15")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"categories": cats})
	})

	// ── POS serveri (server-server, klient siri bilan) ─────────────────

	// PUT /merchant/qurt/products/{external_id} — mahsulotni yaratish/yangilash.
	mux.HandleFunc("PUT /merchant/qurt/products/{external_id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.merchantQurtStore(w, r)
		if !ok {
			return
		}
		var req struct {
			Name           string `json:"name"`
			Description    string `json:"description"`
			Composition    string `json:"composition"`
			Category       string `json:"category"`
			PriceTiyin     int64  `json:"price_tiyin"`
			WholesaleTiyin int64  `json:"wholesale_tiyin"`
			WeightGrams    int    `json:"weight_grams"`
			ImageURL       string `json:"image_url"`
			Available      bool   `json:"available"`
			// Stock — POS qoldig'i (dona). Eski POS yubormaydi: u holda mavjud qoldiq saqlanadi.
			Stock *int `json:"stock"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		p := &qurt.Product{
			StoreID: id.EntityID, ExternalID: r.PathValue("external_id"),
			Name: req.Name, Description: req.Description, Composition: req.Composition,
			Category: req.Category, PriceTiyin: req.PriceTiyin, WholesaleTiyin: req.WholesaleTiyin,
			WeightGrams: req.WeightGrams, ImageURL: req.ImageURL, Available: req.Available,
		}
		if req.Stock != nil {
			p.Stock, p.StockSet = *req.Stock, true
		}
		if err := p.Normalize(); err != nil {
			httpx.Error(w, http.StatusBadRequest, err)
			return
		}
		if !httpx.IsSafeMediaURL(p.ImageURL) {
			httpx.Error(w, http.StatusBadRequest, errors.New("rasm manzili noto'g'ri"))
			return
		}
		saved, err := h.QurtRepo.Upsert(r.Context(), p)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"id": saved.ID})
	})

	// DELETE /merchant/qurt/products/{external_id}
	mux.HandleFunc("DELETE /merchant/qurt/products/{external_id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.merchantQurtStore(w, r)
		if !ok {
			return
		}
		ext := r.PathValue("external_id")
		if !qurt.ValidExternalID(ext) {
			httpx.Error(w, http.StatusBadRequest, errors.New("mahsulot kaliti noto'g'ri"))
			return
		}
		if err := h.QurtRepo.Delete(r.Context(), id.EntityID, ext); err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]bool{"deleted": true})
	})

	// POST /merchant/qurt/uploads — mahsulot rasmi (multipart `file`). Rasm
	// OnDex omboriga (R2/disk) tushadi: mijoz ilovasi shu manzildan oladi.
	mux.HandleFunc("POST /merchant/qurt/uploads", func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.merchantQurtStore(w, r)
		if !ok {
			return
		}
		if h.ImageStore == nil {
			httpx.Unavailable(w, "rasm ombori sozlanmagan")
			return
		}
		if h.UploadLimiter != nil && !h.UploadLimiter.Allow("upload:qurt:"+id.EntityID) {
			httpx.Error(w, http.StatusTooManyRequests,
				errors.New("juda ko'p yuklash — biroz kuting va qayta urining"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)
		if err := r.ParseMultipartForm(maxUploadSize); err != nil { //nolint:gosec // G120: tana oldingi qatorda http.MaxBytesReader bilan cheklangan
			httpx.Error(w, http.StatusBadRequest, errors.New("fayl juda katta (maks 5MB) yoki formati noto'g'ri"))
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, errors.New("fayl topilmadi (multipart 'file' maydoni kerak)"))
			return
		}
		defer file.Close()
		if !allowedImageExt[strings.ToLower(filepath.Ext(header.Filename))] {
			httpx.Error(w, http.StatusBadRequest, errors.New("faqat jpg, png, webp rasm formatlari qabul qilinadi"))
			return
		}
		webpBytes, err := images.ProcessQurtProductImage(file)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, errors.New("fayl haqiqiy rasm emas yoki buzilgan"))
			return
		}
		key := "qurt/" + httpx.NewID() + ".webp"
		url, err := images.UploadImmutable(r.Context(), h.ImageStore, key, webpBytes, "image/webp")
		if err != nil {
			slog.Error("qurt rasmini yuklashda xato", "err", err)
			httpx.Error(w, http.StatusInternalServerError, errors.New("rasm saqlashda xato"))
			return
		}
		httpx.WriteJSON(w, http.StatusCreated, map[string]string{"url": url})
	})
}
