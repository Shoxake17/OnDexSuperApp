package cataloghttp

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/catalog/ratings"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/orders"
	"chustapp/internal/modules/orders/orderaccess"
)

// registerRatingRoutes — mijoz buyurtmadan keyin restoranni baholaydi
// (`internal/ratings`, marketplace ilovalaridagi "Qalay bo'ldi?" bloki).
//
// `s.RatingsRepo == nil` bo'lsa (amalda bo'lmasligi kerak) marshrutlar
// RO'YXATGA OLINMAYDI — xuddi banner/favorites naqshi kabi.
func (h *HTTP) RegisterRatingRoutes(mux *http.ServeMux) {
	if h.RatingsRepo == nil {
		return
	}

	// POST /orders/{id}/rating — FAQAT mijoz, FAQAT o'z buyurtmasi,
	// FAQAT yetkazib berilgan/stolga olib borilgandan KEYIN.
	//
	// ┌─ NEGA TERMINAL HOLAT TALAB QILINADI ────────────────────────────┐
	// Hali yetkazilmagan buyurtmani baholash ma'nosiz (tajriba hali
	// tugamagan) va yomon niyatli mijoz restoranni "oldindan" past
	// baho bilan bosim ostiga olishi mumkin edi.
	// └────────────────────────────────────────────────────────────────┘
	mux.HandleFunc("POST /orders/{id}/rating", h.Auth([]users.Role{users.RoleCustomer},
		func(w http.ResponseWriter, r *http.Request) {
			claims := users.ClaimsFrom(r)
			o, err := h.OrderSvc.Get(r.Context(), r.PathValue("id"))
			if err != nil {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			// 404 — mavjudlik oshkor bo'lmasin (`GET /orders/{id}` dagi
			// izohdagi bir xil falsafa): begona buyurtma ID'si ham,
			// yo'q ID ham bir xil javob beradi.
			if o.CustomerID != claims.Subject {
				httpx.Error(w, http.StatusNotFound, orders.ErrNotFound)
				return
			}
			if o.Status != orders.StatusDelivered && o.Status != orders.StatusServed {
				httpx.Error(w, http.StatusConflict,
					errors.New("buyurtma hali yetkazilmagan/yakunlanmagan — baho qo'yib bo'lmaydi"))
				return
			}
			var req struct {
				Stars int `json:"stars"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			if req.Stars < 1 || req.Stars > 5 {
				httpx.Error(w, http.StatusBadRequest, errors.New("stars 1 dan 5 gacha bo'lishi kerak"))
				return
			}
			rt := &ratings.Rating{
				ID:           httpx.NewID(),
				OrderID:      o.ID,
				RestaurantID: o.RestaurantID,
				CustomerID:   claims.Subject,
				Stars:        req.Stars,
				CreatedAt:    time.Now(),
			}
			if err := h.RatingsRepo.Create(r.Context(), rt); err != nil {
				if errors.Is(err, ratings.ErrAlreadyRated) {
					httpx.Error(w, http.StatusConflict, err)
					return
				}
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			// Restoran reytingi o'zgardi — ro'yxat/sahifa keshi darhol yangilansin.
			h.InvalidateRestaurantDerived(o.RestaurantID)
			httpx.WriteJSON(w, http.StatusCreated, rt)
		}))

	// GET /orders/{id}/rating — mijoz ilovasi "baholandimi" holatini shu
	// yerdan bilib, qayta so'ramaydi. Baho bo'lmasa 404.
	mux.HandleFunc("GET /orders/{id}/rating", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			claims := users.ClaimsFrom(r)
			o, err := h.OrderSvc.Get(r.Context(), r.PathValue("id"))
			if err != nil {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			if !orderaccess.CanSeeOrder(claims, o) {
				httpx.Error(w, http.StatusNotFound, orders.ErrNotFound)
				return
			}
			rt, err := h.RatingsRepo.GetByOrder(r.Context(), o.ID)
			if err != nil {
				if errors.Is(err, ratings.ErrNotFound) {
					httpx.Error(w, http.StatusNotFound, err)
					return
				}
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, rt)
		}))
}
