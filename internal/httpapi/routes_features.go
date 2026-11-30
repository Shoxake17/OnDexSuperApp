package httpapi

import "net/http"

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
func (s *Server) registerFeatureRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /config/features", s.auth(nil, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.features())
	}))
}

func (s *Server) features() map[string]bool {
	return map[string]bool{
		"model3d":      s.Model3D != nil,
		"voice":        s.Voice != nil,
		"assistant":    s.Assistant != nil,
		"reservations": s.ReservationSvc != nil,
		"table_bill":   s.TableBillSvc != nil,
		"tables":       s.TableSvc != nil,
		"wallet":       s.WalletSvc != nil,
		"shop":         s.ShopSvc != nil,
		"support":      s.SupportSvc != nil,
		"payments":     s.Payments != nil,
		"agent":        s.AgentSvc != nil,
		"flow":         s.FlowSvc != nil,
	}
}
