// Package kassahttp — kassa integratsiyasi endpointlari (Merchant panel
// "Integratsiyalar" bo'limi).
package kassahttp

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/flags"
	"chustapp/internal/modules/identity"
	"chustapp/internal/modules/kassa"
	"chustapp/internal/modules/kassa/poster"
)

// HTTP — shu modul endpointlari. Bog'liqliklarni kompozitsiya ildizi beradi.
type HTTP struct {
	Auth  identity.AuthFunc
	Flags *flags.Service
	Svc   *kassa.Service
	// PublicURL — API'ning tashqi manzili (PUBLIC_API_URL): OAuth havolasi uchun.
	PublicURL string
}

// StatusResponse — GET /v2/kassa/poster.
type StatusResponse struct {
	// Available — OnDex tomonida sozlanganmi (shifrlash kaliti bor).
	Available bool `json:"available"`
	Connected bool `json:"connected"`
	// Connection — token HECH QACHON yo'q, faqat oxirgi 4 belgi.
	Connection *kassa.Connection `json:"connection,omitempty"`
	// AutoSyncMinutes — menyu necha daqiqada bir avtomatik yangilanadi.
	AutoSyncMinutes int `json:"auto_sync_minutes"`
	// OrdersEnabled — OnDex buyurtmalari Poster kassasiga yuboriladimi.
	OrdersEnabled bool `json:"orders_enabled"`
	// AppAvailable — "Poster ilovasi orqali ulash" (OAuth + webhook) bormi.
	AppAvailable bool `json:"app_available"`
}

// OrdersResponse — GET /v2/kassa/poster/orders.
type OrdersResponse struct {
	Enabled bool              `json:"enabled"`
	Items   []kassa.OrderPush `json:"items"`
}

// ConnectResponse — ulash natijasi: restoran to'g'ri akkaunt va filialni
// ulaganini ko'radi va boshqa filialni tanlay oladi.
type ConnectResponse struct {
	Connection *kassa.Connection `json:"connection"`
	Spots      []poster.Spot     `json:"spots"`
}

// Register — rollar ATAYLAB to'g'ridan-to'g'ri `h.Auth(...)` ichida: httpapi
// authz matritsasi himoyalangan marshrutlarni manba koddan shu qolip
// bo'yicha topadi. Merchant akkaunti tanlangan biznes orqali restoran roliga
// o'tadi (business_context.go), shuning uchun faqat RoleRestaurant.
//
// Affitsiant va admin ATAYLAB yo'q: kassa tokeni - restoran egasining siri.
func (h *HTTP) Register(mux *http.ServeMux) {
	h.registerApp(mux)
	mux.HandleFunc("GET /v2/kassa/poster", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, biz, ok := h.gate(w, r)
		if !ok {
			return
		}
		c, err := h.Svc.Status(r.Context(), rid, biz)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, errors.New("o'qib bo'lmadi"))
			return
		}
		httpx.WriteJSON(w, http.StatusOK, StatusResponse{Available: h.Svc.Available(), Connected: c != nil, Connection: c,
			AutoSyncMinutes: int(kassa.AutoSyncInterval / time.Minute), OrdersEnabled: h.Svc.OrdersEnabled(r.Context(), biz),
			AppAvailable: h.Svc.AppConfigured()})
	}))

	mux.HandleFunc("POST /v2/kassa/poster/connect", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, biz, ok := h.gate(w, r)
		if !ok {
			return
		}
		var in struct {
			Token  string `json:"token"`
			SpotID string `json:"spot_id"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			httpx.Error(w, http.StatusBadRequest, errors.New("so'rov tanasi noto'g'ri"))
			return
		}
		c, spots, err := h.Svc.Connect(r.Context(), rid, biz, in.Token, in.SpotID)
		if err != nil {
			writeErr(w, err)
			return
		}
		claims := identity.ClaimsFrom(r)
		// AUDIT: token YOZILMAYDI, faqat akkaunt va kim uladi.
		slog.Warn("kassa: Poster ulandi", "restaurant", rid, "account", c.Account, "spot", c.SpotID,
			"by", claims.Subject)
		httpx.WriteJSON(w, http.StatusOK, ConnectResponse{Connection: c, Spots: spots})
	}))

	mux.HandleFunc("DELETE /v2/kassa/poster/connect", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, _, ok := h.gate(w, r)
		if !ok {
			return
		}
		if err := h.Svc.Disconnect(r.Context(), rid); err != nil {
			httpx.Error(w, http.StatusInternalServerError, errors.New("uzib bo'lmadi"))
			return
		}
		slog.Warn("kassa: Poster uzildi", "restaurant", rid, "by", identity.ClaimsFrom(r).Subject)
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /v2/kassa/poster/sync", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, _, ok := h.gate(w, r)
		if !ok {
			return
		}
		res, err := h.Svc.SyncMenu(r.Context(), rid)
		if err != nil {
			writeErr(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, res)
	}))

	// ONDEXECOSY-675: menyu qayerda boshqariladi ("poster" / "ondex").
	mux.HandleFunc("PUT /v2/kassa/poster/menu-master", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, _, ok := h.gate(w, r)
		if !ok {
			return
		}
		var in struct {
			MenuMaster string `json:"menu_master"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			httpx.Error(w, http.StatusBadRequest, errors.New("so'rov tanasi noto'g'ri"))
			return
		}
		err := h.Svc.SetMenuMaster(r.Context(), rid, in.MenuMaster)
		switch {
		case errors.Is(err, kassa.ErrInvalid):
			httpx.Error(w, http.StatusBadRequest, errors.New(`menu_master faqat "poster" yoki "ondex"`))
		case err != nil:
			writeErr(w, err)
		default:
			slog.Warn("kassa: menyu manbai o'zgardi", "restaurant", rid, "menu_master", in.MenuMaster,
				"by", identity.ClaimsFrom(r).Subject)
			w.WriteHeader(http.StatusNoContent)
		}
	}))

	// ONDEXECOSY-688: Poster aksiyalari (faqat o'qish - panelda ko'rsatiladi).
	mux.HandleFunc("GET /v2/kassa/poster/promotions", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, _, ok := h.gate(w, r)
		if !ok {
			return
		}
		list, err := h.Svc.Promotions(r.Context(), rid)
		if err != nil {
			writeErr(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": list})
	}))

	// ONDEXECOSY-687: tovar ombor qoldig'i tugasa taom "mavjud emas".
	mux.HandleFunc("PUT /v2/kassa/poster/stock-sync", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, _, ok := h.gate(w, r)
		if !ok {
			return
		}
		var in struct {
			Enabled *bool `json:"enabled"`
			// TechCards — tex.karta ingredientlari ham (ONDEXECOSY-693), ixtiyoriy.
			TechCards bool `json:"tech_cards"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil || in.Enabled == nil {
			httpx.Error(w, http.StatusBadRequest, errors.New(`{"enabled": true|false} kerak`))
			return
		}
		if err := h.Svc.SetStockSync(r.Context(), rid, *in.Enabled, in.TechCards); err != nil {
			writeErr(w, err)
			return
		}
		slog.Warn("kassa: ombor qoldig'i bo'yicha mavjudlik", "restaurant", rid, "enabled", *in.Enabled, "tech_cards", in.TechCards,
			"by", identity.ClaimsFrom(r).Subject)
		w.WriteHeader(http.StatusNoContent)
	}))

	// ONDEXECOSY-704: naqd buyurtma chekini kassir yopadi (fiskal chek kassada).
	mux.HandleFunc("PUT /v2/kassa/poster/cash-by-cashier", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, _, ok := h.gate(w, r)
		if !ok {
			return
		}
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil || in.Enabled == nil {
			httpx.Error(w, http.StatusBadRequest, errors.New(`{"enabled": true|false} kerak`))
			return
		}
		if err := h.Svc.SetCashByCashier(r.Context(), rid, *in.Enabled); err != nil {
			writeErr(w, err)
			return
		}
		slog.Warn("kassa: naqd chekni kassir yopadi", "restaurant", rid, "enabled", *in.Enabled,
			"by", identity.ClaimsFrom(r).Subject)
		w.WriteHeader(http.StatusNoContent)
	}))

	// ONDEXECOSY-673: buyurtma qayerda qabul qilinadi ("poster" / "ondex").
	mux.HandleFunc("PUT /v2/kassa/poster/accept-in", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, _, ok := h.gate(w, r)
		if !ok {
			return
		}
		var in struct {
			AcceptIn string `json:"accept_in"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			httpx.Error(w, http.StatusBadRequest, errors.New("so'rov tanasi noto'g'ri"))
			return
		}
		err := h.Svc.SetAcceptIn(r.Context(), rid, in.AcceptIn)
		switch {
		case errors.Is(err, kassa.ErrInvalid):
			httpx.Error(w, http.StatusBadRequest, errors.New(`accept_in faqat "poster" yoki "ondex"`))
		case err != nil:
			writeErr(w, err)
		default:
			slog.Warn("kassa: qabul qilish joyi o'zgardi", "restaurant", rid, "accept_in", in.AcceptIn,
				"by", identity.ClaimsFrom(r).Subject)
			w.WriteHeader(http.StatusNoContent)
		}
	}))

	h.registerOrders(mux)
}

// registerOrders — Poster'ga yuborilgan buyurtmalar (panel ro'yxati va qayta yuborish).
func (h *HTTP) registerOrders(mux *http.ServeMux) {
	mux.HandleFunc("GET /v2/kassa/poster/orders", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, biz, ok := h.gate(w, r)
		if !ok {
			return
		}
		items, err := h.Svc.OrderPushes(r.Context(), rid)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, errors.New("o'qib bo'lmadi"))
			return
		}
		if items == nil {
			items = []kassa.OrderPush{}
		}
		httpx.WriteJSON(w, http.StatusOK, OrdersResponse{Enabled: h.Svc.OrdersEnabled(r.Context(), biz), Items: items})
	}))

	mux.HandleFunc("POST /v2/kassa/poster/orders/{id}/retry", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, _, ok := h.gate(w, r)
		if !ok {
			return
		}
		err := h.Svc.RetryOrder(r.Context(), rid, r.PathValue("id"))
		switch {
		case errors.Is(err, kassa.ErrNotFound):
			http.NotFound(w, r)
		case errors.Is(err, kassa.ErrPushNotRetryable):
			httpx.Error(w, http.StatusConflict, err)
		case err != nil:
			writeErr(w, err)
		default:
			slog.Info("kassa: buyurtma qayta navbatga qo'yildi", "restaurant", rid, "order", r.PathValue("id"),
				"by", identity.ClaimsFrom(r).Subject)
			w.WriteHeader(http.StatusAccepted)
		}
	}))
}

func writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, kassa.ErrInvalid):
		httpx.Error(w, http.StatusBadRequest, errors.New("Poster tokeni formati noto'g'ri: Poster > Access > Integrations dagi tokenni to'liq nusxalang"))
	case errors.Is(err, kassa.ErrBadToken), errors.Is(err, kassa.ErrSpot):
		httpx.Error(w, http.StatusUnprocessableEntity, err)
	case errors.Is(err, kassa.ErrNotConnected):
		httpx.Error(w, http.StatusConflict, err)
	case errors.Is(err, kassa.ErrUnavailable):
		httpx.Unavailable(w, err.Error())
	case errors.Is(err, kassa.ErrUpstream):
		httpx.Error(w, http.StatusBadGateway, err)
	default:
		slog.Error("kassa: kutilmagan xato", "err", err)
		httpx.Error(w, http.StatusInternalServerError, errors.New("xato yuz berdi"))
	}
}

// gate — xizmat yo'q: 503; restoran tanlanmagan: 403; flag o'chiq: modul
// "yo'q" (404). O'tsa — so'rov egasining restorani (katalog ID).
//
// biz — flag tekshiruvi qilingan biznes ID; avtomatik sinxron ham aynan shu
// qiymat bilan tekshiradi (ulanishga yoziladi).
func (h *HTTP) gate(w http.ResponseWriter, r *http.Request) (rid, biz string, ok bool) {
	if h.Svc == nil || h.Flags == nil {
		httpx.Error(w, http.StatusServiceUnavailable, errors.New("kassa xizmati ulanmagan"))
		return "", "", false
	}
	c := identity.ClaimsFrom(r)
	rid = c.EntityID
	if c.Role != identity.RoleRestaurant || rid == "" {
		httpx.Error(w, http.StatusForbidden, errors.New("restoran tanlanmagan"))
		return "", "", false
	}
	biz = c.BusinessID
	if biz == "" {
		biz = rid
	}
	if !h.Flags.Enabled(r.Context(), kassa.FlagKey, flags.Subject{UserID: c.Subject, BusinessID: biz}) {
		http.NotFound(w, r)
		return "", "", false
	}
	return rid, biz, true
}
