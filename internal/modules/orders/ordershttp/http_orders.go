package ordershttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/kit/safego"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/couriers"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/orders"
	"chustapp/internal/modules/orders/delivery"
	"chustapp/internal/modules/orders/orderaccess"
	"chustapp/internal/modules/payments"
	"chustapp/internal/modules/tables"
)

// HTTP — MM-1.3: shu modul endpointlari. Bog'liqliklarni kompozitsiya
// ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth                  users.AuthFunc
	CatalogRepo           catalog.Repository
	CatalogSvc            *catalog.Service
	CheckPickupCode       func(orderID, code string) bool
	CheckRestaurantServes func(ctx context.Context, restaurantID string, addrLat, addrLng float64) error
	CourierRepo           couriers.Repository
	DispatchOrder         func(orderID, restaurantID string, prepMinutes int)
	LaunchDispatch        func(o *orders.Order)
	OrderRepo             orders.Repository
	OrderSvc              *orders.Service
	Payments              *payments.Service
	PickupCode            func(orderID string) string
	PickupCodeKey         []byte
	PublishDispatchState  func(eventType string, o *orders.Order)
	QaOrderGuard          func(ctx context.Context, customerID, restaurantID string) error
	StopDispatch          func(orderID string)
	TableSvc              *tables.Service
	UserRepo              users.Repository
	WithCourierInfo       func(ctx context.Context, c *users.Claims, o *orders.Order, out any) any
}

// createDineInOrder — stoldagi QR kod orqali berilgan buyurtma.
//
// ┌─ YETKAZISHDAN FARQI ──────────────────────────────────────────────┐
//   - manzil so'ralmaydi va xizmat hududi tekshirilmaydi (mijoz
//     restoranning O'ZIDA o'tiribdi);
//   - kuryer dispatch'i ISHGA TUSHMAYDI;
//   - to'lov NAQD bo'lsa affitsiantga to'lanadi; karta tanlansa
//     yetkazishdagi bilan bir xil oqim (oldindan to'lov).
//
// └───────────────────────────────────────────────────────────────────┘
func (h *HTTP) createDineInOrder(
	w http.ResponseWriter, r *http.Request,
	items []catalog.ItemRequest, tableToken string, partySize int, idempotencyKey string,
	paymentMethod orders.PaymentMethod,
) {
	if h.TableSvc == nil {
		httpx.Unavailable(w, "stol buyurtmalari sozlanmagan")
		return
	}
	table, err := h.TableSvc.Resolve(r.Context(), strings.TrimSpace(tableToken))
	if err != nil {
		switch {
		case errors.Is(err, tables.ErrInactive):
			httpx.Error(w, http.StatusBadRequest,
				errors.New("bu stol vaqtincha faol emas — xodimga murojaat qiling"))
		default:
			// Noto'g'ri token va mavjud bo'lmagan token — BIR XIL javob.
			// Farqlansa, tokenlarni birma-bir sinab ko'rish (enumeration)
			// osonlashardi.
			httpx.Error(w, http.StatusBadRequest,
				errors.New("QR kod yaroqsiz — qaytadan skanerlang"))
		}
		return
	}

	if partySize < 0 || partySize > orders.MaxPartySize {
		httpx.Error(w, http.StatusBadRequest,
			fmt.Errorf("odamlar soni 1 dan %d gacha bo'lishi kerak", orders.MaxPartySize))
		return
	}

	restaurantID, priced, err := h.CatalogSvc.PriceOrder(r.Context(), items)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return
	}

	// ┌─ ★ ASOSIY XAVFSIZLIK TEKSHIRUVI ──────────────────────────────┐
	// Savat MIJOZDAN keladi, stol esa IMZOLANGAN tokendan. Ikkalasi
	// bir xil restoranga tegishli ekani tekshirilmasa, "A" restorani
	// stolida o'tirgan odam "B" restoranining taomlarini buyurtma
	// qilardi: buyurtma B'ning oshxonasiga tushardi, lekin A'ning
	// affitsianti uni "5-stol" deb ko'rardi.
	// └───────────────────────────────────────────────────────────────┘
	if restaurantID != table.RestaurantID {
		httpx.Error(w, http.StatusBadRequest,
			errors.New("savatdagi taomlar bu restoranga tegishli emas"))
		return
	}
	if err := h.QaOrderGuard(r.Context(), users.ClaimsFrom(r).Subject, restaurantID); err != nil {
		httpx.Error(w, http.StatusNotFound, err)
		return
	}
	// Restoran "To'lov usullari" sozlamasi — serverda majburiy.
	if err := h.CatalogSvc.CheckPayment(r.Context(), restaurantID, paymentMethod); err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return
	}

	o := orders.Order{
		CustomerID:     users.ClaimsFrom(r).Subject,
		RestaurantID:   restaurantID,
		Items:          priced,
		Type:           orders.TypeDineIn,
		TableID:        table.ID,
		TableLabel:     table.DisplayLabel(),
		PartySize:      partySize,
		IdempotencyKey: idempotencyKey,
		// DeliveryLat/Lng va DeliveryAddress ATAYLAB bo'sh: stol
		// buyurtmasida yetkazish manzili degan tushuncha yo'q.
	}
	orders.SetPaymentMethod(&o, paymentMethod)
	created, err := h.OrderSvc.Create(r.Context(), &o)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, created)
}

func (h *HTTP) RegisterOrderRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /orders", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Items          []catalog.ItemRequest `json:"items"`
				IdempotencyKey string                `json:"idempotency_key"`
				// TableToken — stoldagi QR kod ichidagi sir. Bo'lsa,
				// bu STOL buyurtmasi (dine_in). Mijoz uni o'zi
				// yozmaydi — u Telegram tomonidan IMZOLANGAN
				// `initData` ichidagi `start_param` dan keladi
				// (routes_auth.go, TMA oqimi).
				TableToken string `json:"table_token"`
				// PartySize — nechta kishi. Faqat restoran uchun
				// ma'lumot (idish-tovoq, non, joy), narxga ta'sir
				// qilmaydi.
				PartySize int `json:"party_size"`
				// PaymentMethod — "cash" (standart) yoki "card".
				// Kartada buyurtma TO'LOV KUTIB turadi va restoranga
				// ko'rinmaydi; mijoz `POST /orders/{id}/pay` orqali
				// to'lov havolasini oladi.
				PaymentMethod string `json:"payment_method"`
				// ExpectedTotalTiyin — mijozga EKRANDA ko'rsatilgan
				// jami. Berilsa (>0) va hozirgi hisob undan farq
				// qilsa, buyurtma YARATILMAYDI va 409 qaytadi.
				//
				// Ixtiyoriy — eski klientlar buni yubormaydi va ular
				// uchun hech narsa o'zgarmaydi.
				ExpectedTotalTiyin int64 `json:"expected_total_tiyin"`
				// Fulfillment — "pickup" = olib ketish (Borish, Plane 473).
				// Bo'sh/"delivery" — yetkazish (eski klientlar).
				Fulfillment string `json:"fulfillment"`
				// PickupAt — olib ketish vaqti (bo'sh = tayyor bo'lishi bilan).
				PickupAt *time.Time `json:"pickup_at"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			// Karta tanlangan bo'lsa-yu to'lov tizimi sozlanmagan
			// bo'lsa — buyurtma YARATILMAYDI. Aks holda u hech qachon
			// to'lanmaydigan holatda osilib qolardi.
			// Noma'lum to'lov usuli RAD ETILADI (bug.md 81-band):
			// avval u jimgina naqdga aylanardi va klientdagi xato
			// hech qayerda ko'rinmasdi.
			paymentMethod, err := orders.PaymentMethodFromRequest(req.PaymentMethod)
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			if paymentMethod.RequiresPrepayment() && h.Payments == nil {
				httpx.Unavailable(w, "karta orqali to'lov hozircha mavjud emas")
				return
			}
			if len(req.IdempotencyKey) > 128 {
				httpx.Error(w, http.StatusBadRequest, errors.New("idempotency_key juda uzun"))
				return
			}

			if strings.TrimSpace(req.TableToken) != "" {
				h.createDineInOrder(w, r, req.Items, req.TableToken,
					req.PartySize, req.IdempotencyKey, paymentMethod)
				return
			}
			switch req.Fulfillment {
			case "", string(orders.TypeDelivery):
			case string(orders.TypePickup):
				h.createPickupOrder(w, r, req.Items, req.IdempotencyKey, paymentMethod,
					req.PickupAt, req.ExpectedTotalTiyin)
				return
			default:
				httpx.Error(w, http.StatusBadRequest, errors.New("fulfillment: delivery yoki pickup"))
				return
			}

			// MANZIL MIJOZDAN OLINMAYDI — serverdagi saqlangan manzildan
			// o'qiladi. Sabab: avval `delivery_lat/lng` so'rov tanasidan
			// kelardi, ya'ni mijoz istalgan koordinatani (hatto xizmat
			// hududidan tashqarisini) yuborishi mumkin edi va kiritilgan
			// podyezd/kvartira/izoh buyurtmaga UMUMAN qo'shilmasdi —
			// kuryer ularni ko'rmasdi. Endi manba bitta: /me/address.
			u, err := h.UserRepo.GetByID(r.Context(), users.ClaimsFrom(r).Subject)
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("foydalanuvchi topilmadi"))
				return
			}
			addr := u.Address
			if addr.Lat == 0 && addr.Lng == 0 {
				httpx.Error(w, http.StatusBadRequest,
					errors.New("avval yetkazib berish manzilini tanlang"))
				return
			}
			// XIZMAT HUDUDI — ishonchli tekshiruv AYNAN shu yerda.
			// Frontenddagi tekshiruv faqat qulaylik uchun; API to'g'ridan
			// -to'g'ri chaqirilsa ham hudud tashqarisiga buyurtma
			// yaratilmaydi.
			if !delivery.Covered(addr.Lat, addr.Lng) {
				httpx.Error(w, http.StatusBadRequest, orderaccess.ErrOutsideServiceArea)
				return
			}

			restaurantID, items, err := h.CatalogSvc.PriceOrder(r.Context(), req.Items)
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			// Restoran va manzil BITTA shaharda bo'lishi shart: kuryer
			// restorandan 7 km ichida qidiriladi, ya'ni boshqa shahardagi
			// manzilga buyurtma hech qachon yetkazilmasdi.
			if err := h.CheckRestaurantServes(r.Context(), restaurantID, addr.Lat, addr.Lng); err != nil {
				orderaccess.WriteServesError(w, err)
				return
			}
			if err := h.QaOrderGuard(r.Context(), users.ClaimsFrom(r).Subject, restaurantID); err != nil {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			// Restoran "To'lov usullari" sozlamasi — serverda majburiy.
			if err := h.CatalogSvc.CheckPayment(r.Context(), restaurantID, paymentMethod); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			o := orders.Order{
				CustomerID:   users.ClaimsFrom(r).Subject,
				RestaurantID: restaurantID,
				Items:        items,
				DeliveryLat:  addr.Lat,
				DeliveryLng:  addr.Lng,
				// Buyurtma vaqtidagi NUSXA — mijoz keyin profil manzilini
				// o'zgartirsa ham kuryer aynan shu ma'lumotni ko'radi.
				DeliveryAddress: orders.Address{
					Text:      addr.Text,
					Entrance:  addr.Entrance,
					Floor:     addr.Floor,
					Apartment: addr.Apartment,
					Intercom:  addr.Intercom,
					Comment:   addr.Comment,
				},
				IdempotencyKey: req.IdempotencyKey,
			}
			o.Type = orders.TypeDelivery
			orders.SetPaymentMethod(&o, paymentMethod)
			created, err := h.OrderSvc.CreateExpecting(r.Context(), &o,
				req.ExpectedTotalTiyin)
			if err != nil {
				// Narx ekranda ko'rsatilgandan keyin o'zgargan —
				// buyurtma yaratilmadi. 409 (Conflict) va YANGI summa
				// qaytadi: ilova uni ko'rsatib qayta so'raydi.
				var changed *orders.TotalChangedError
				if errors.As(err, &changed) {
					httpx.WriteJSON(w, http.StatusConflict, map[string]any{
						"error":       "narx o'zgardi — yangi summani tasdiqlang",
						"code":        "total_changed",
						"total_tiyin": changed.ActualTiyin,
					})
					return
				}
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			httpx.WriteJSON(w, http.StatusCreated, created)
		}))

	// POST /restaurants/{id}/quote — mijoz ilovasi checkout'dan OLDIN
	// (savat o'zgarganda) chaqiradigan HAQIQIY narxlash — real buyurtma
	// yaratmaydi, faqat oldindan ko'rsatadi. orders.Service.Quote AYNAN
	// Create() bilan bir xil priceCart() funksiyasini chaqiradi, shuning
	// uchun bu yerda ko'rsatilgan raqam buyurtma yaratilganda haqiqatan
	// yozilgan raqam bilan HAR DOIM bir xil.
	mux.HandleFunc("POST /restaurants/{id}/quote", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID := r.PathValue("id")
			var req struct {
				Items []catalog.ItemRequest `json:"items"`
				// DineIn — stol buyurtmasi. Berilmasa YETKAZISH deb
				// qaraladi: eski klientlar bu maydonni yubormaydi va
				// ularning oqimi aynan yetkazish.
				//
				// ⚠️ Stol oqimi buni YUBORISHI SHART, aks holda mijoz
				// stolda o'tirib yetkazish haqini to'lardi.
				DineIn bool `json:"dine_in"`
				// Pickup — olib ketish (Borish): yetkazish haqi yo'q, restoran
				// chegirmasi qo'llanadi.
				Pickup bool `json:"pickup"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			pricedRestaurantID, items, err := h.CatalogSvc.PriceOrder(r.Context(), req.Items)
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			if pricedRestaurantID != restaurantID {
				httpx.Error(w, http.StatusBadRequest, errors.New("mahsulotlar boshqa restoranga tegishli"))
				return
			}
			opt := orders.QuoteOptions{NoCourier: req.DineIn || req.Pickup}
			if req.Pickup {
				rest, rerr := h.CatalogRepo.GetRestaurant(r.Context(), restaurantID)
				if rerr != nil || !rest.PickupEnabled() {
					httpx.Error(w, http.StatusBadRequest, errPickupDisabled)
					return
				}
				opt.PickupDiscountPercent = rest.PickupDiscount()
			}
			quote, err := h.OrderSvc.QuoteFor(r.Context(), restaurantID, items, users.ClaimsFrom(r).Subject, opt)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, quote)
		}))

	// GET /me/orders — login qilgan foydalanuvchining o'z buyurtmalari
	// tarixi ("Buyurtmalarim" bo'limi). Har biriga restoran nomi/logotipi
	// qo'shib beriladi (ProductSearchResult'dagi kabi enrichment naqshi) —
	// aks holda mijoz ilovasi har bir buyurtma uchun alohida restoran
	// so'rovi yuborishga majbur bo'lardi.
	mux.HandleFunc("GET /me/orders", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			list, err := h.OrderRepo.ListByCustomer(r.Context(), users.ClaimsFrom(r).Subject, 50)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			restaurantCache := map[string]*catalog.Restaurant{}
			// Kuryer ismi — "Buyurtmalarim" ro'yxatida ham ID emas, ism
			// (faqat ismi, `courierPublicName`).
			courierNames := map[string]string{}
			out := make([]map[string]any, 0, len(list))
			for _, o := range list {
				rest, ok := restaurantCache[o.RestaurantID]
				if !ok {
					rest, _ = h.CatalogRepo.GetRestaurant(r.Context(), o.RestaurantID)
					restaurantCache[o.RestaurantID] = rest
				}
				entry := map[string]any{
					"id": o.ID,
					// Buyurtma raqami — "Buyurtmalarim" kartochkasining
					// tepasida ko'rsatiladi. Bu maydon YETISHMAS EDI va
					// mijoz ilovasi raqam o'rniga "—" chizardi.
					"order_number":   o.OrderNumber,
					"restaurant_id":  o.RestaurantID,
					"items":          o.Items,
					"subtotal_tiyin": o.SubtotalTiyin,
					"discount_tiyin": o.DiscountTiyin,
					"promotion_name": o.PromotionName,
					"total_tiyin":    o.TotalTiyin,
					"status":         o.Status,
					"courier_id":     o.CourierID,
					"created_at":     o.CreatedAt,
					// ┌─ BUYURTMA TURI ─────────────────────────────┐
					// Bu maydonlar YETISHMAS EDI va "Buyurtmalarim"
					// ro'yxati stol buyurtmasini yetkazish buyurtmasi
					// deb ko'rsatardi: `ready` holati uchun "Tayyor —
					// kuryer kutilmoqda", bosqichlar esa "Yo'lda" va
					// "Yetkazildi" (kuryer bu buyurtmaga umuman
					// chaqirilmagan bo'lsa ham).
					//
					// Tafsilot ekrani to'g'ri ishlardi, chunki u
					// `GET /orders/{id}` dan TO'LIQ obyektni oladi —
					// xato faqat shu qisqartirilgan ro'yxatda edi.
					//
					// `Type` bo'sh bo'lsa `delivery` demak
					// (`Type.Normalized()`), ya'ni eski buyurtmalar va
					// eski klientlar buzilmaydi.
					// └─────────────────────────────────────────────┘
					"type":        o.Type,
					"table_label": o.TableLabel,
					"party_size":  o.PartySize,
				}
				if rest != nil {
					entry["restaurant_name"] = rest.Name
					entry["restaurant_logo_url"] = rest.LogoURL
				}
				if o.CourierID != "" && o.NeedsCourier() && h.CourierRepo != nil {
					name, ok := courierNames[o.CourierID]
					if !ok {
						if c, err := h.CourierRepo.GetByID(r.Context(), o.CourierID); err == nil {
							name = orderaccess.CourierPublicName(c.Name)
						}
						courierNames[o.CourierID] = name
					}
					entry["courier_name"] = name
				}
				out = append(out, entry)
			}
			httpx.WriteJSON(w, http.StatusOK, out)
		}))

	// GET /orders/{id} — faqat aloqador tomonlar ko'ra oladi
	mux.HandleFunc("GET /orders/{id}", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			claims := users.ClaimsFrom(r)
			o, err := h.OrderSvc.Get(r.Context(), r.PathValue("id"))
			if err != nil {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			if !orderaccess.CanSeeOrder(claims, o) {
				// ATAYLAB 404 (403 emas): aks holda javob kodi
				// buyurtma MAVJUDLIGINI oshkor qilardi — begona ID
				// uchun 403, yo'q ID uchun 404. Bu hujumchiga
				// mavjud buyurtma ID'larini ajratib olish imkonini
				// beruvchi "oracle" edi. Endi ikkala holat ham bir
				// xil ko'rinadi.
				httpx.Error(w, http.StatusNotFound, orders.ErrNotFound)
				return
			}
			out := h.WithCourierInfo(r.Context(), claims, o, orderaccess.RedactForCourierBeforePickup(claims, o))
			// restaurant_phone/customer_phone — kuryer ilovasida "Qo'ng'iroq
			// qilish" tugmalari uchun. FAQAT kuryer/admin'ga qo'shiladi
			// (restoran o'zi, mijoz esa hozircha bu funksiyani so'ramagan) va
			// FAQAT shu buyurtma orqali (`canSeeOrder` allaqachon egalikni
			// tekshirgan) — hech qaysi raqam biror ochiq endpointda UMUMAN
			// yo'q, faqat shu kontekstda ko'rinadi.
			if claims.Role == users.RoleCourier || claims.Role == users.RoleAdmin {
				if phone := orderaccess.RestaurantPhoneFor(r.Context(), h.UserRepo, o.RestaurantID); phone != "" {
					out = orderaccess.WithExtraField(out, "restaurant_phone", phone)
				}
				// customer_phone FAQAT picked_up bosqichidan keyin (kuryer
				// uchun) — xuddi taomlar/mijoz manzili kabi, kuryer
				// restoranga bormasdan mijoz bilan bog'lanmasin degan
				// bir xil xavfsizlik falsafasi. Admin uchun bosqichdan
				// qat'i nazar (u redaksiyaga umuman uchramaydi).
				redactedForCourier := claims.Role == users.RoleCourier &&
					(o.Status == orders.StatusAccepted || o.Status == orders.StatusPreparing || o.Status == orders.StatusReady)
				if !redactedForCourier {
					if phone := orderaccess.CustomerPhoneFor(r.Context(), h.UserRepo, o.CustomerID); phone != "" {
						out = orderaccess.WithExtraField(out, "customer_phone", phone)
					}
				}
			}
			httpx.WriteJSON(w, http.StatusOK, out)
		}))

	// Eslatma: alohida "pickup-code"/"verify-pickup" endpointlari endi
	// YO'Q — kuryer "ready" -> "picked_up" o'tishini oddiy
	// `/orders/{id}/transition {"to":"picked_up"}` orqali TO'G'RIDAN-TO'G'RI
	// o'zi qiladi (pastga, statemachine.go'dagi StatusReady qoidasiga
	// qarang). Buyurtmani olib ketishda kuryer restoran xodimiga buyurtma
	// raqamining OXIRGI 4 xonasini og'zaki aytadi — dastur darajasida
	// tekshirilmaydi.

	// POST /orders/{id}/transition  {"to":"accepted","preparation_minutes":20}
	// aktor tokendagi roldan aniqlanadi. "accepted"ga o'tishda
	// preparation_minutes MAJBURIY — dispatch shu payt AVTOMATIK ishga
	// tushadi (qo'lda "Kuryer chaqirish" tugmasisiz).
	mux.HandleFunc("POST /orders/{id}/transition", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				To                 orders.Status `json:"to"`
				PreparationMinutes int           `json:"preparation_minutes"`
				// PickupCode — olib ketish buyurtmasini BERISHda mijoz aytgan kod.
				PickupCode string `json:"pickup_code"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			if req.To == orders.StatusAccepted && req.PreparationMinutes <= 0 {
				httpx.Error(w, http.StatusBadRequest,
					errors.New("preparation_minutes (tayyorlash vaqti, daqiqada) majburiy va musbat bo'lishi kerak"))
				return
			}
			claims := users.ClaimsFrom(r)
			o, err := h.OrderSvc.Get(r.Context(), r.PathValue("id"))
			if err != nil {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			if !orderaccess.OwnsOrderAction(claims, o) {
				// 404 — qarang: GET /orders/{id}dagi izoh (mavjudlik
				// oshkor bo'lmasligi uchun).
				httpx.Error(w, http.StatusNotFound, orders.ErrNotFound)
				return
			}
			// RS-2: stol buyurtmasini boshqa ofitsiant olgan bo'lsa — u
			// "olib bordim" deya olmaydi (restoran esa har doim mumkin).
			if claims.Role == users.RoleWaiter && req.To == orders.StatusServed &&
				o.WaiterID != "" && o.WaiterID != claims.Subject {
				httpx.Error(w, http.StatusConflict, orders.ErrWaiterTaken)
				return
			}
			// Olib ketish: restoran faqat mijoz aytgan TO'G'RI kod bilan beradi.
			if o.IsPickup() && req.To == orders.StatusDelivered && claims.Role == users.RoleRestaurant {
				if httpx.RateLimited(w, pickupCodeLimiter, o.ID) {
					return
				}
				if !h.CheckPickupCode(o.ID, req.PickupCode) {
					httpx.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{
						"error": "olish kodi noto'g'ri", "code": "pickup_code_invalid"})
					return
				}
			}
			o, err = h.OrderSvc.ChangeStatus(r.Context(), o.ID, req.To, orderaccess.RoleToActor(claims.Role))
			if err != nil {
				var terr *orders.TransitionError
				switch {
				case errors.As(err, &terr), errors.Is(err, orders.ErrConflict):
					// ErrConflict — optimistik parallel boshqaruv: shu
					// buyurtmani AYNAN shu payt boshqa so'rov ham
					// o'zgartirmoqchi bo'lgan va bir necha qayta urinishdan
					// keyin ham ziddiyat davom etgan (juda kamdan-kam).
					// 409 — mijoz/restoran/kuryer ilovasi holatni qayta
					// yuklab, qayta urinishi kerak.
					httpx.Error(w, http.StatusConflict, err)
				default:
					httpx.Error(w, http.StatusBadRequest, err)
				}
				return
			}
			if req.To == orders.StatusAccepted {
				// Tayyorlash vaqti IKKALA turda ham saqlanadi — mijoz
				// "taxminan 15 daqiqa" degan ma'lumotni stolda ham
				// ko'radi.
				if updated, perr := h.OrderSvc.SetPreparationTime(r.Context(), o.ID, req.PreparationMinutes); perr != nil {
					// Tayyorlash vaqtini saqlab bo'lmadi (masalan
					// optimistik qulf bir necha marta to'qnashdi).
					// MUHIM: dispatch baribir ISHGA TUSHIRILADI.
					//
					// Avval bu holatda `else` shoxi bajarilmasdi va
					// buyurtma "accepted" holatida, kuryersiz
					// ABADIY osilib qolardi — hech qanday qayta
					// urinish mexanizmi uni olib ketmasdi (restoran
					// panelida "qayta urinish" tugmasi yo'q).
					// `PreparationMinutes` faqat ETA moslashtirish
					// uchun kerak, dispatch uchun SHART emas —
					// shuning uchun so'rovdagi qiymat bilan davom
					// etamiz.
					slog.Error("tayyorlash vaqtini saqlashda xato — dispatch baribir boshlanadi",
						"order", o.ID, "err", perr)
				} else {
					o = updated
				}
				// ┌─ DISPATCH FAQAT YETKAZISHDA ──────────────────────┐
				// Stol buyurtmasida kuryer umuman kerak emas. Bu
				// shart bo'lmasa, restoran "qabul qildim" bosishi
				// bilan dispatch ishga tushardi va u kuryer
				// topilmaguncha QAYTA-QAYTA urinaverardi
				// (couriers/dispatch.go) — mavjud bo'lmagan yetkazish
				// uchun kuryerlarni bezovta qilib, ularni "band"
				// holatiga o'tkazib qo'yardi.
				// └───────────────────────────────────────────────────┘
				if o.NeedsCourier() {
					oID, rID, prep := o.ID, o.RestaurantID, req.PreparationMinutes
					safego.Go("dispatch:"+oID, func() { h.DispatchOrder(oID, rID, prep) })
				}
			}
			// Buyurtma yakunlandi — ochiq qidiruv va kuryerlardagi
			// takliflar DARHOL yopiladi (keyingi tsiklni kutmasdan).
			if o.IsTerminal() {
				h.StopDispatch(o.ID)
			}
			// Buyurtma yakunlandi — kuryer yana bo'sh
			if o.IsTerminal() && o.CourierID != "" {
				if err := h.CourierRepo.SetAvailable(r.Context(), o.CourierID, true); err != nil {
					slog.Error("kuryerni bo'shatishda xato", "courier", o.CourierID, "err", err)
				}
				// Muvaffaqiyatli yetkazilgan bo'lsa — tajriba hisoblagichi +1
				// (haqiqiy, obyektiv mezon; ScoreCandidates shundan foydalanadi).
				if o.Status == orders.StatusDelivered {
					if err := h.CourierRepo.IncrementCompletedOrders(r.Context(), o.CourierID); err != nil {
						slog.Error("tajriba hisoblagichini oshirishda xato", "courier", o.CourierID, "err", err)
					}
				}
			}
			httpx.WriteJSON(w, http.StatusOK, o)
		}))

	// POST /orders/{id}/dispatch/retry — "Kuryer topilmadi" holatida
	// restoran kuryer qidiruvini QAYTA boshlaydi (yangi muddat bilan).
	//
	// Bekor qilish uchun alohida endpoint YO'Q: oddiy
	// `transition {"to":"cancelled"}` — holat mashinasi tayyor yetkazish
	// buyurtmasini restoranga FAQAT shu holatda bekor qildiradi
	// (`orders.ValidateOrderTransition`). Ikki yo'l bo'lsa, qoidalar
	// ajralib ketardi.
	mux.HandleFunc("POST /orders/{id}/dispatch/retry", h.Auth([]users.Role{users.RoleRestaurant, users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			o, err := h.OrderSvc.Get(r.Context(), r.PathValue("id"))
			if err != nil {
				if errors.Is(err, orders.ErrNotFound) {
					httpx.Error(w, http.StatusNotFound, orders.ErrNotFound)
					return
				}
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			if !orderaccess.OwnsOrderAction(users.ClaimsFrom(r), o) {
				// 404 — begona buyurtmaning mavjudligi oshkor bo'lmasin
				// (GET /orders/{id} dagi izoh).
				httpx.Error(w, http.StatusNotFound, orders.ErrNotFound)
				return
			}
			o, err = h.OrderSvc.RestartCourierSearch(r.Context(), o.ID)
			switch {
			case errors.Is(err, orders.ErrDispatchNotRestartable), errors.Is(err, orders.ErrConflict):
				// Holat shu oraliqda o'zgargan (kuryer topildi, bekor
				// qilindi, boshqa xodim allaqachon bosdi) — panel
				// ro'yxatni yangilaydi.
				httpx.Error(w, http.StatusConflict, err)
				return
			case err != nil:
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			h.LaunchDispatch(o)
			h.PublishDispatchState("dispatch_state", o)
			httpx.WriteJSON(w, http.StatusOK, o)
		}))
}

var pickupCodeLimiter = ratelimit.New(1.0/60, 5).Shared("pickupCodeLimiter")
