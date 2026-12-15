package cataloghttp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/qasandbox"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/identity/users"
)

// annotatePaymentOptions — mijozga ko'rinadigan to'lov usullarini ro'yxat
// keshga yozilishidan OLDIN hisoblaydi.
//
// Sabab: keshdan o'qilganda `MulticardStoreID` (json:"-") bo'sh bo'ladi va
// "ulangan"lik aniqlanmay qoladi (`catalog.PaymentOptions` izohi).
func AnnotatePaymentOptions(list []*catalog.Restaurant) {
	for _, rest := range list {
		if rest != nil {
			rest.PaymentOptions = rest.WithPaymentOptions().PaymentOptions
		}
	}
}

func (h *HTTP) RegisterCatalogRoutes(mux *http.ServeMux) {
	// GET /restaurants — ochiq: mijoz ilovasining bosh sahifasi. Eng ko'p
	// so'raladigan endpoint (har mijoz ilova ochganda) — shuning uchun
	// Redis'da qisqa muddatga (30s) keshlanadi. Restoran ma'lumoti
	// o'zgarganda (yaratish/tahrirlash/ochiq-yopiq) kesh darhol tozalanadi
	// (restaurantsCacheKey konstantasiga qarang), shuning uchun 30s —
	// "eng yomon holatda shuncha eskirishi mumkin" chegarasi, oddiy TTL
	// emas.
	//
	// ┌─ SHAHAR BO'YICHA FILTR ────────────────────────────────────────┐
	// `?for_me=1` berilsa ro'yxat foydalanuvchining saqlangan manzili
	// joylashgan SHAHAR bilan cheklanadi (`visibleRestaurants`).
	// Parametrsiz — to'liq ro'yxat (admin paneli, sitemap).
	//
	// Kesh TO'LIQ ro'yxatni saqlaydi va filtr undan KEYIN qo'llanadi —
	// shunda kesh kaliti shaharlarga bo'linib ketmaydi.
	// └────────────────────────────────────────────────────────────────┘
	mux.HandleFunc("GET /restaurants", httpx.PublicCache(5, 30, h.OptionalAuth(func(w http.ResponseWriter, r *http.Request) {
		// L1 -> Redis -> baza (`catalog_l1.go`). Maket havolasi kesh ICHIGA
		// tushmaydi — sabab `sceneViewMany` izohida.
		list, err := h.RestaurantsList(r.Context())
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, h.SceneViewMany(r, h.VisibleRestaurants(r, h.QaFilterRestaurants(r, list))))
	})))

	// GET /restaurants/{id} — bitta restoran ma'lumoti (ochiq)
	mux.HandleFunc("GET /restaurants/{id}", httpx.PublicCache(5, 30, (func(w http.ResponseWriter, r *http.Request) {
		if h.QaHiddenFrom(r, r.PathValue("id")) {
			httpx.Error(w, http.StatusNotFound, qasandbox.ErrQARestaurant)
			return
		}
		rest, err := h.CatalogRepo.GetRestaurant(r.Context(), r.PathValue("id"))
		if err != nil {
			httpx.Error(w, http.StatusNotFound, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, h.SceneViewOne(r, rest))
	})))

	// GET /restaurants/{id}/orders — restoranning o'z buyurtmalari (yoki admin)
	mux.HandleFunc("GET /restaurants/{id}/orders", h.Auth([]users.Role{users.RoleRestaurant, users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID := r.PathValue("id")
			claims := users.ClaimsFrom(r)
			if claims.Role == users.RoleRestaurant && claims.EntityID != restaurantID {
				httpx.Error(w, http.StatusForbidden, errors.New("boshqa restoran buyurtmalarini ko'rib bo'lmaydi"))
				return
			}
			list, err := h.OrderRepo.ListByRestaurant(r.Context(), restaurantID, 100)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			// Har bir buyurtmaga mijoz telefon raqami VA (biriktirilgan
			// bo'lsa) kuryer ismi qo'shiladi — FAQAT shu yerda (restoran
			// o'z buyurtmalarini ko'rayotganda, egalik tekshiruvi yuqorida
			// allaqachon bajarilgan), xuddi kuryerga picked_up'dan keyin
			// ko'rsatilgan customer_phone bilan bir xil xavfsizlik
			// darajasida (GET /orders/{id}dagi customerPhoneFor'ga
			// qarang) — ochiq/umumiy endpointda bu maydonlar HECH QACHON
			// ko'rinmaydi. Kuryer ismi — restoran panelida "Faol
			// buyurtmalar" ro'yxatida qaysi kuryer ekanini ko'rsatish
			// uchun (avval faqat xom ID ko'rinardi).
			httpx.WriteJSON(w, http.StatusOK, h.RestaurantOrderViews(r.Context(), list))
		}))

	// POST /restaurants/{id}/open — restoran o'zini ochiq/yopiq qiladi (yoki admin)
	mux.HandleFunc("POST /restaurants/{id}/open", h.Auth([]users.Role{users.RoleRestaurant, users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID := r.PathValue("id")
			claims := users.ClaimsFrom(r)
			if claims.Role == users.RoleRestaurant && claims.EntityID != restaurantID {
				httpx.Error(w, http.StatusForbidden, errors.New("boshqa restoran holatini o'zgartirib bo'lmaydi"))
				return
			}
			rest, err := h.CatalogRepo.GetRestaurant(r.Context(), restaurantID)
			if err != nil {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			var req struct {
				Open bool `json:"open"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			rest.Open = req.Open
			if err := h.CatalogRepo.SaveRestaurant(r.Context(), rest); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			h.DropRestaurantsCache(r.Context())
			httpx.WriteJSON(w, http.StatusOK, rest)
		}))

	// GET /categories — ochiq. Barcha restoranlar uchun umumiy, standart
	// taom turkumlari ro'yxati (yagona manba — restoran paneli va mijoz
	// ilovasi ikkalasi ham shundan foydalanadi, ular orasida yozilishi
	// farq qilib ketmasligi uchun).
	mux.HandleFunc("GET /categories", httpx.PublicCache(3600, 86400, func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, catalog.PredefinedCategories)
	}))

	// GET /products/search?q=... — ochiq. Restoranga bog'liq bo'lmagan
	// holda, turkum yoki nom bo'yicha barcha restoranlardagi mos taomlarni
	// bitta ro'yxatda qaytaradi (mijoz ilovasining turkum filtri uchun).
	//
	// ┌─ TUZATILGAN NOSOZLIK (bug.md 12-band) ─────────────────────────┐
	// Bu endpoint OCHIQ (`s.auth` yo'q) va hech qanday chelakka
	// tushmasdi, har so'rov esa butun katalogni skanerlardi. Ya'ni bir
	// qatorlik `curl` sikli bazani band qila olardi.
	//
	// Uch qatlam qo'shildi:
	//   1. `rateLimitedSearch` — IP bo'yicha yumshoq chelak;
	//   2. Redis kesh (30s) — bir xil so'rov bazaga qayta bormaydi;
	//   3. so'rov uzunligi chegarasi — juda uzun `q` bekorga
	//      normalizatsiya qilinmasin.
	// Ombor qatlamida esa `$lookup` filtrdan keyinga ko'chirildi va
	// natijaga chegara qo'yildi (`mongo_catalog.go`).
	// └────────────────────────────────────────────────────────────────┘
	mux.HandleFunc("GET /products/search", rateLimitedSearch(httpx.PublicCache(5, 30,
		(func(w http.ResponseWriter, r *http.Request) {
			q := strings.TrimSpace(r.URL.Query().Get("q"))
			if q == "" {
				httpx.WriteJSON(w, http.StatusOK, []any{})
				return
			}
			if len(q) > MaxSearchQueryLength {
				httpx.Error(w, http.StatusBadRequest,
					errors.New("qidiruv so'rovi juda uzun"))
				return
			}
			// Kesh kaliti so'rovning NORMALLASHTIRILGAN shakli bo'yicha:
			// "Osh", "osh " va "OSH!" bir xil natija beradi, ya'ni ular
			// bitta yozuvni baham ko'rishi kerak.
			cacheKey := SearchCacheKey(catalog.NormalizeForSearch(q))
			var cached []*catalog.ProductSearchResult
			if h.Cache.GetJSON(r.Context(), cacheKey, &cached) {
				httpx.WriteJSON(w, http.StatusOK, h.QaFilterSearch(r, cached))
				return
			}
			list, err := h.CatalogRepo.SearchProducts(r.Context(), q)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			// TTL menyu keshi bilan bir xil (30s): yangi taom qidiruvda
			// eng ko'pi bilan shuncha kechikib ko'rinadi. Kesh TO'LIQ
			// natijani saqlaydi, QA sandbox filtri undan keyin.
			h.Cache.SetJSON(r.Context(), cacheKey, list, 30*time.Second)
			httpx.WriteJSON(w, http.StatusOK, h.QaFilterSearch(r, list))
		}))))

	// GET /restaurants/{id}/menu — ochiq. Har mijoz restoran menyusini
	// ochganda so'raladi — Redis'da 30s keshlanadi, mahsulot
	// qo'shilganda/tahrirlanganda/o'chirilganda kesh darhol tozalanadi.
	mux.HandleFunc("GET /restaurants/{id}/menu", httpx.PublicCache(5, 30, (func(w http.ResponseWriter, r *http.Request) {
		restaurantID := r.PathValue("id")
		if h.QaHiddenFrom(r, restaurantID) {
			httpx.Error(w, http.StatusNotFound, qasandbox.ErrQARestaurant)
			return
		}
		if _, err := h.CatalogRepo.GetRestaurant(r.Context(), restaurantID); err != nil {
			httpx.Error(w, http.StatusNotFound, err)
			return
		}
		// L1 (tayyor JSON) -> Redis -> baza (`catalog_l1.go`). Ichki
		// maydonlar (ulgurji narx) keshga yozilishdan OLDIN olib tashlanadi.
		body, err := h.MenuJSON(r.Context(), restaurantID)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		httpx.WriteRawJSON(w, http.StatusOK, body)
	})))

	// GET /restaurants/{id}/products — restoran panelining TO'LIQ ro'yxati.
	//
	// Ochiq `/menu` dan farqi: bu yerda restoranning ichki maydonlari ham
	// (ulgurji narx) qaytadi, shuning uchun endpoint avtorizatsiya va
	// EGALIK tekshiruvidan o'tadi. Kesh ishlatilmaydi — panel har doim
	// eng so'nggi holatni ko'rishi kerak.
	mux.HandleFunc("GET /restaurants/{id}/products", h.Auth([]users.Role{users.RoleRestaurant, users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID := r.PathValue("id")
			claims := users.ClaimsFrom(r)
			if claims.Role == users.RoleRestaurant && claims.EntityID != restaurantID {
				httpx.Error(w, http.StatusForbidden, errors.New("boshqa restoran menyusini ko'rib bo'lmaydi"))
				return
			}
			if _, err := h.CatalogRepo.GetRestaurant(r.Context(), restaurantID); err != nil {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			list, err := h.CatalogRepo.ListProducts(r.Context(), restaurantID)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, list)
		}))
	// POST /restaurants/{id}/products — restoran o'z menyusini boshqaradi (yoki admin)
	mux.HandleFunc("POST /restaurants/{id}/products", h.Auth([]users.Role{users.RoleRestaurant, users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID := r.PathValue("id")
			claims := users.ClaimsFrom(r)
			if claims.Role == users.RoleRestaurant && claims.EntityID != restaurantID {
				httpx.Error(w, http.StatusForbidden, errors.New("boshqa restoran menyusini o'zgartirib bo'lmaydi"))
				return
			}
			if _, err := h.CatalogRepo.GetRestaurant(r.Context(), restaurantID); err != nil {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			var p catalog.Product
			body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			if err := json.Unmarshal(body, &p); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			// Fiskal kodlar so'rovda umuman bo'lmasa (eski panel, admin)
			// mavjudlari saqlanadi - aks holda har tahrir ularni o'chirardi.
			var fiscalIn struct {
				MXIK        *string `json:"mxik"`
				PackageCode *string `json:"package_code"`
			}
			_ = json.Unmarshal(body, &fiscalIn)
			keepFiscal := fiscalIn.MXIK == nil && fiscalIn.PackageCode == nil
			if !keepFiscal {
				if p.MXIK, p.PackageCode, err = catalog.ValidateFiscalCodes(p.MXIK, p.PackageCode); err != nil {
					httpx.Error(w, http.StatusBadRequest, err)
					return
				}
			} else {
				p.MXIK, p.PackageCode = "", ""
			}
			if p.Name == "" || p.PriceTiyin <= 0 {
				httpx.Error(w, http.StatusBadRequest, errors.New("name va musbat price_tiyin majburiy"))
				return
			}
			if p.DiscountPriceTiyin < 0 {
				httpx.Error(w, http.StatusBadRequest, errors.New("discount_price_tiyin manfiy bo'lishi mumkin emas"))
				return
			}
			if p.DiscountPriceTiyin > 0 && p.DiscountPriceTiyin >= p.PriceTiyin {
				httpx.Error(w, http.StatusBadRequest, errors.New("discount_price_tiyin asosiy narxdan kichik bo'lishi kerak"))
				return
			}
			// Ulgurji narx — ixtiyoriy ichki maydon. ASOSIY NARX BILAN
			// TAQQOSLANMAYDI: u sotuv narxidan yuqori ham bo'lishi mumkin
			// (masalan aksiya davrida zarariga sotish) — bu restoranning
			// o'z biznes qarori, tizim unga aralashmaydi.
			if p.WholesalePriceTiyin < 0 {
				httpx.Error(w, http.StatusBadRequest, errors.New("wholesale_price_tiyin manfiy bo'lishi mumkin emas"))
				return
			}
			p.PrepTimeText = strings.TrimSpace(p.PrepTimeText)
			if len(p.PrepTimeText) > catalog.MaxPrepTimeTextLength {
				httpx.Error(w, http.StatusBadRequest, errors.New("prep_time_text juda uzun"))
				return
			}
			if p.Stock < 0 {
				httpx.Error(w, http.StatusBadRequest, errors.New("stock manfiy bo'lishi mumkin emas"))
				return
			}
			if p.Weight < 0 {
				httpx.Error(w, http.StatusBadRequest, errors.New("weight manfiy bo'lishi mumkin emas"))
				return
			}
			if p.Weight > 0 {
				if p.WeightUnit == "" {
					p.WeightUnit = "g"
				} else if !catalog.IsAllowedWeightUnit(p.WeightUnit) {
					httpx.Error(w, http.StatusBadRequest, errors.New("weight_unit noto'g'ri (g, kg, ml, l bo'lishi kerak)"))
					return
				}
			} else {
				p.WeightUnit = ""
			}
			p.Description = strings.TrimSpace(p.Description)
			if len(p.Description) > catalog.MaxDescriptionLength {
				httpx.Error(w, http.StatusBadRequest, errors.New("description juda uzun"))
				return
			}
			keepModifiers := p.Modifiers == nil // maydon yuborilmagan - mavjudi saqlanadi
			if !keepModifiers {
				mods, err := catalog.NormalizeModifiers(p.Modifiers)
				if err != nil {
					httpx.Error(w, http.StatusBadRequest, err)
					return
				}
				p.Modifiers = mods
			}
			p.RestaurantID = restaurantID
			if p.ID == "" {
				p.ID = httpx.NewID()
			} else {
				// ┌─ TUZATILGAN NOSOZLIK (bug.md 19 va 77-bandlar) ────────┐
				// `id` tanadan keladi (panel mavjud taomni AYNAN shu
				// maydon bilan yangilaydi), lekin avval u hech qanday
				// tekshiruvdan o'tmasdi:
				//
				//  19-band — EGALIK. Restoran o'z yo'liga (`{id}`) o'z
				//  ID sini yozib, tanada BOSHQA restoranning taom ID sini
				//  yuborsa, o'sha taom butunlay bosib yozilardi (raqibning
				//  menyusini o'chirish yoki narxini buzish mumkin edi).
				//  Aksiyalarda bu tekshiruv bor edi, taomda yo'q
				//  (31-band aynan shu ziddiyatni ko'rsatgan).
				//
				//  77-band — SERVER BOSHQARADIGAN MAYDONLAR. Bu endpoint
				//  yozuvni TO'LIQ almashtiradi, panel esa `model_3d_*`
				//  maydonlarini yubormaydi — natijada har saqlashda
				//  (hatto "Faol/Nofaol" tugmasida ham) tayyor 3D model
				//  jimgina o'chardi. Model pullik tashqi xizmatda
				//  yaratilgani uchun panel keyin uni QAYTA yaratishni
				//  taklif qilardi: tahrir → model o'chdi → taklif →
				//  yangi to'lov.
				//
				// Ikkalasining yechimi bitta: saqlashdan OLDIN mavjud
				// yozuvni o'qish.
				// └────────────────────────────────────────────────────────┘
				existing, err := h.CatalogRepo.GetProductsByIDs(r.Context(), []string{p.ID})
				if err != nil {
					httpx.Error(w, http.StatusInternalServerError, err)
					return
				}
				if len(existing) > 0 {
					cur := existing[0]
					if cur.RestaurantID != restaurantID {
						httpx.Error(w, http.StatusForbidden,
							errors.New("bu taom sizning restoraningizga tegishli emas"))
						return
					}
					// Server boshqaradigan maydonlar klientdan KELMAYDI —
					// ular mavjud yozuvdan ko'chiriladi. Klient yuborgan
					// qiymat ataylab e'tiborga olinmaydi: 3D model holati
					// `internal/model3d` ning ishi, panelniki emas.
					p.Model3DURL = cur.Model3DURL
					if keepModifiers {
						p.Modifiers = cur.Modifiers
					}
					p.Model3DStatus = cur.Model3DStatus
					p.Model3DTaskID = cur.Model3DTaskID
					if keepFiscal {
						p.MXIK, p.PackageCode = cur.MXIK, cur.PackageCode
					}
				}
			}
			if err := h.CatalogRepo.SaveProduct(r.Context(), &p); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			h.DropMenuCache(r.Context(), restaurantID)
			h.SendPublicRestaurantEvent(restaurantID, map[string]any{"type": "menu_updated"})
			httpx.WriteJSON(w, http.StatusCreated, p)
		}))

	// DELETE /restaurants/{id}/products/{productId} — taomni menyudan o'chirish.
	// Eski buyurtmalarga ta'sir qilmaydi (nom/narx buyurtma vaqtida nusxalanadi).
	mux.HandleFunc("DELETE /restaurants/{id}/products/{productId}", h.Auth([]users.Role{users.RoleRestaurant, users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID := r.PathValue("id")
			productID := r.PathValue("productId")
			claims := users.ClaimsFrom(r)
			if claims.Role == users.RoleRestaurant && claims.EntityID != restaurantID {
				httpx.Error(w, http.StatusForbidden, errors.New("boshqa restoran menyusini o'zgartirib bo'lmaydi"))
				return
			}
			products, err := h.CatalogRepo.GetProductsByIDs(r.Context(), []string{productID})
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			if len(products) == 0 {
				httpx.Error(w, http.StatusNotFound, catalog.ErrNotFound)
				return
			}
			if products[0].RestaurantID != restaurantID {
				httpx.Error(w, http.StatusForbidden, errors.New("bu taom sizning restoraningizga tegishli emas"))
				return
			}
			if err := h.CatalogRepo.DeleteProduct(r.Context(), productID); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			h.DropMenuCache(r.Context(), restaurantID)
			h.SendPublicRestaurantEvent(restaurantID, map[string]any{"type": "menu_updated"})
			httpx.WriteJSON(w, http.StatusOK, map[string]bool{"deleted": true})
		}))

	// ---------- Aksiyalar (promotions) ----------
	// checkout'ga ULANGAN (orders.Service.priceCart + promotions.ApplyBest) —
	// "foydalanish/savdo" ko'rsatkichlari endi HAQIQIY, checkout'da shu
	// aksiya haqiqatan tanlanganda oshadi (orders.Service.Create'ga qarang).

	// GET /restaurants/{id}/active-promotions — OCHIQ (mijoz ilovasi uchun):
	// faqat HOZIR FAOL (ComputeStatus==active) aksiyalarni, faqat
	// mijozga tegishli/xavfsiz maydonlar bilan qaytaradi — restoranning
	// ichki biznes ko'rsatkichlari (UsageCount/SalesTotalTiyin) BU YERDA
	// HECH QACHON chiqarilmaydi.
}

// searchCacheKey — ochiq qidiruv natijasi uchun (bug.md 12-band).
//
// `q` NORMALLASHTIRILGAN shaklda beriladi (`NormalizeForSearch`), ya'ni
// faqat harf va raqamlardan iborat — Redis kalitiga xavfsiz.
func SearchCacheKey(normalizedQuery string) string {
	return "cache:search:" + normalizedQuery
}

// maxSearchQueryLength — `GET /products/search` dagi `q` chegarasi.
// Juda uzun so'rov foydali natija bermaydi, lekin normalizatsiya va
// solishtirish ishini oshiradi.
const MaxSearchQueryLength = 100

// rateLimitedGeo — pullik geokodlash endpointlari uchun o'ram:
// akkaunt VA IP bo'yicha cheklaydi.
// rateLimitedSearch — ochiq qidiruv endpointi uchun IP chelagi
// (bug.md 12-band). Kalit — FAQAT IP: endpoint autentifikatsiyasiz,
// ya'ni foydalanuvchi identifikatori yo'q.
func rateLimitedSearch(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := searchIPLimiter.AllowWithWait(httpx.ClientIP(r)); !ok {
			httpx.TooManyRequests(w, wait)
			return
		}
		next(w, r)
	}
}

// ┌─ OCHIQ QIDIRUV (bug.md 12-band) ──────────────────────────────┐
// `GET /products/search` — autentifikatsiyasiz endpoint va u
// hech qanday chelakka tushmasdi. Har so'rov butun katalogni
// skanerlagani uchun bir qatorlik `curl` sikli bazani band qila
// olardi.
//
// Chegara YUMSHOQ ataylab: qidiruv — halol foydalanuvchining
// odatiy amali (har harf yozilganda so'rov ketishi mumkin).
// Sekundiga ~3, portlash 60 — odam bunga hech qachon yetmaydi,
// sikl esa darhol to'xtaydi.
// └───────────────────────────────────────────────────────────────┘
var searchIPLimiter = ratelimit.New(3, 60).Shared("searchIPLimiter")
