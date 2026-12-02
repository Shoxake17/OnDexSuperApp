package ordershttp

import (
	"errors"
	"net/http"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/orders"
)

// Olib ketish (Borish, Plane 473/474/477).
//
//	POST /orders  {"fulfillment":"pickup", "pickup_at":?, "payment_method":"card|wallet", ...}
//	GET  /orders/{id}/pickup-code   — faqat buyurtma EGASI (mijoz)
//
// Egasi qarori 2026-11-18: to'lov FAQAT oldindan; chegirma restoran
// sozlamasidan; manzil, kuryer va yetkazish haqi YO'Q.

var (
	errPickupDisabled  = errors.New("bu restoranda olib ketish yoqilmagan")
	errPickupPrepay    = errors.New("olib ketish faqat oldindan to'lov bilan (karta yoki OnDex Wallet)")
	errPickupTimeRange = errors.New("olib ketish vaqti hozirdan 12 soat ichida bo'lishi kerak")
)

const pickupMaxAhead = 12 * time.Hour

func (h *HTTP) createPickupOrder(w http.ResponseWriter, r *http.Request, reqItems []catalog.ItemRequest,
	idempotencyKey string, pm orders.PaymentMethod, pickupAt *time.Time, expectedTotal int64) {

	if !pm.RequiresPrepayment() {
		httpx.Error(w, http.StatusBadRequest, errPickupPrepay)
		return
	}
	if pickupAt != nil {
		now := time.Now()
		if pickupAt.Before(now.Add(-5*time.Minute)) || pickupAt.After(now.Add(pickupMaxAhead)) {
			httpx.Error(w, http.StatusBadRequest, errPickupTimeRange)
			return
		}
		t := pickupAt.UTC()
		pickupAt = &t
	}
	restaurantID, items, err := h.CatalogSvc.PriceOrder(r.Context(), reqItems)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return
	}
	rest, err := h.CatalogRepo.GetRestaurant(r.Context(), restaurantID)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, errors.New("restoran topilmadi"))
		return
	}
	if err := h.QaOrderGuard(r.Context(), users.ClaimsFrom(r).Subject, restaurantID); err != nil {
		httpx.Error(w, http.StatusNotFound, err)
		return
	}
	if !rest.PickupEnabled() {
		httpx.Error(w, http.StatusBadRequest, errPickupDisabled)
		return
	}
	if err := h.CatalogSvc.CheckPayment(r.Context(), restaurantID, pm); err != nil {
		httpx.Error(w, http.StatusBadRequest, err)
		return
	}
	o := orders.Order{
		CustomerID:            users.ClaimsFrom(r).Subject,
		RestaurantID:          restaurantID,
		Items:                 items,
		Type:                  orders.TypePickup,
		PickupAt:              pickupAt,
		PickupDiscountPercent: rest.PickupDiscount(),
		IdempotencyKey:        idempotencyKey,
	}
	orders.SetPaymentMethod(&o, pm)
	created, err := h.OrderSvc.CreateExpecting(r.Context(), &o, expectedTotal)
	if err != nil {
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
}

func (h *HTTP) RegisterPickupRoutes(mux *http.ServeMux) {
	// Kodni FAQAT buyurtma egasi ko'radi. Restoran uni mijozdan og'zaki
	// oladi — aks holda "kod bilan berish" ma'nosiz bo'lardi.
	mux.HandleFunc("GET /orders/{id}/pickup-code", h.Auth([]users.Role{users.RoleCustomer},
		func(w http.ResponseWriter, r *http.Request) {
			o, err := h.OrderSvc.Get(r.Context(), r.PathValue("id"))
			if err != nil || o.CustomerID != users.ClaimsFrom(r).Subject || !o.IsPickup() {
				httpx.Error(w, http.StatusNotFound, orders.ErrNotFound)
				return
			}
			if o.IsTerminal() || len(h.PickupCodeKey) == 0 {
				httpx.Error(w, http.StatusConflict, errors.New("buyurtma yakunlangan"))
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"code": h.PickupCode(o.ID)})
		}))
}
