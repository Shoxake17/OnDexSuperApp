package featureshttp

import (
	"net/http"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/assistant"
	"chustapp/internal/modules/assistant/voice"
	"chustapp/internal/modules/flow"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/media/model3d"
	"chustapp/internal/modules/partner/agentapi"
	"chustapp/internal/modules/payments"
	"chustapp/internal/modules/reservation"
	"chustapp/internal/modules/shop"
	"chustapp/internal/modules/support"
	"chustapp/internal/modules/tablebill"
	"chustapp/internal/modules/tables"
	"chustapp/internal/modules/wallet"
)

// HTTP — MM-1.3: shu modul endpointlari. Bog'liqliklarni kompozitsiya
// ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth           users.AuthFunc
	AgentSvc       *agentapi.Service
	Assistant      *assistant.Service
	FlowSvc        *flow.Service
	Model3D        *model3d.Service
	Payments       *payments.Service
	ReservationSvc *reservation.Service
	ShopSvc        *shop.Service
	SupportSvc     *support.Service
	TableBillSvc   *tablebill.Service
	TableSvc       *tables.Service
	Voice          *voice.Service
	WalletSvc      *wallet.Service
}

// ┌─ FUNKSIYALAR HOLATI (ONDEXECOSY-545) ──────────────────────────────────┐
// GET /config/features — serverda qaysi modul YOQILGAN (sozlangan).
//
// Nega: modul sozlanmagan bo'lsa server 503 qaytaradi, lekin ilovalar
// tugmani baribir ko'rsatardi. 2026-12-01: prod'da TRIPO_API_KEY yo'q, Merchant
// panel esa "3D model yaratish" tugmasini ko'rsatardi — restoran bosib, faqat
// xato olardi. Endi klient o'chiq modul tugmasini YASHIRADI.
//
// Faqat true/false — sir, kalit nomi yoki manzil qaytmaydi. Restoranga xos
// sozlamalar (masalan onlayn karta) bu yerda EMAS: ular restoran sozlamasida.
// └────────────────────────────────────────────────────────────────────────┘
func (h *HTTP) RegisterFeatureRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /config/features", h.Auth(nil, func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, h.features())
	}))
}

func (h *HTTP) features() map[string]bool {
	return map[string]bool{
		"model3d":      h.Model3D != nil,
		"voice":        h.Voice != nil,
		"assistant":    h.Assistant != nil,
		"reservations": h.ReservationSvc != nil,
		"table_bill":   h.TableBillSvc != nil,
		"tables":       h.TableSvc != nil,
		"wallet":       h.WalletSvc != nil,
		"shop":         h.ShopSvc != nil,
		"support":      h.SupportSvc != nil,
		"payments":     h.Payments != nil,
		"agent":        h.AgentSvc != nil,
		"flow":         h.FlowSvc != nil,
	}
}
