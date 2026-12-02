package wallet

import (
	"net/http"
	"strconv"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/identity/users"
)

// HTTP — modulning HTTP qismi (MM-1.3, ADR-003). Bog'liqliklarni
// kompozitsiya ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth      users.AuthFunc
	WalletSvc *Service
}

// OnDex Wallet — mijozning platforma ichidagi hisobi. Reja va qoidalar:
// F:\ChustApp\ondexwallet.md.
func (h *HTTP) RegisterWallet(mux *http.ServeMux) {
	// GET /wallet — balans va so'nggi harakatlar tarixi.
	mux.HandleFunc("GET /wallet", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			if h.WalletSvc == nil {
				httpx.Unavailable(w, "OnDex Wallet sozlanmagan")
				return
			}
			userID := users.ClaimsFrom(r).Subject
			balance, err := h.WalletSvc.Balance(r.Context(), userID)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			limit := 50
			if v := r.URL.Query().Get("limit"); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
					limit = n
				}
			}
			list, err := h.WalletSvc.ListTransactions(r.Context(), userID, limit)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			out := make([]map[string]any, 0, len(list))
			for _, t := range list {
				out = append(out, map[string]any{
					"id":           t.ID,
					"order_id":     t.OrderID,
					"amount_tiyin": t.AmountTiyin,
					"type":         t.Type,
					"created_at":   t.CreatedAt,
				})
			}
			// can_spend_min_tiyin — checkout klienti wallet'ni to'lov
			// usuli sifatida QACHON ko'rsatishni shundan biladi: balans
			// shu chegaradan HAM, buyurtma summasidan HAM katta-teng
			// bo'lishi kerak (`Service.CanSpend`).
			httpx.WriteJSON(w, http.StatusOK, map[string]any{
				"balance_tiyin":       balance,
				"can_spend_min_tiyin": SpendMinBalanceTiyin,
				"transactions":        out,
			})
		}))
}
