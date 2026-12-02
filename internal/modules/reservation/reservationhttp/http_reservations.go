package reservationhttp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/orders"
	"chustapp/internal/modules/payments"
	"chustapp/internal/modules/reservation"
	"chustapp/internal/modules/wallet"
)

// HTTP — MM-1.3: shu modul endpointlari. Bog'liqliklarni kompozitsiya
// ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth                        users.AuthFunc
	BookableTablesCtx           func(ctx context.Context, restaurantID string) int
	CatalogRepo                 catalog.Repository
	CatalogSvc                  *catalog.Service
	InvalidateRestaurantDerived func(restaurantID string)
	Payments                    *payments.Service
	ReservationSvc              *reservation.Service
	UserRepo                    users.Repository
	WalletSvc                   *wallet.Service
}

// cardAccepted — restoran "Onlayn karta" to'lovini qabul qiladimi (panel
// sozlamasi). Buyurtmada bu tekshiruv bor edi, bron zakladi va hisob ulushida
// YO'Q edi: 2026-11-30 da onlayn karta o'chiq Book Cafe'da 7 ta Octo to'lovi
// ochilib, hammasi "failed" bo'ldi (ONDEXECOSY-543).
func (h *HTTP) cardAccepted(ctx context.Context, restaurantID string) error {
	return CardAccepted(ctx, h.CatalogSvc, restaurantID)
}

// CardAccepted — o'sha qoida, stol hisobi ulushi (tablebill) ham ishlatadi.
func CardAccepted(ctx context.Context, svc *catalog.Service, restaurantID string) error {
	if svc == nil {
		return nil
	}
	return svc.CheckPayment(ctx, restaurantID, orders.PaymentCard)
}

// ┌─ STOL BRONI (RS-3/RS-4) ──────────────────────────────────────────────┐
// Mijoz:
//   GET  /restaurants/{id}/reservations/availability?date=YYYY-MM-DD&party=N
//   POST /restaurants/{id}/reservations   {starts_at, party_size, zone, method, channel, comment}
//   GET  /me/reservations
//   POST /me/reservations/{id}/cancel
//   POST /me/reservations/{id}/pay        (to'lanmagan karta zakladi havolasi)
// Restoran paneli:
//   GET  /restaurants/{id}/reservations?from=RFC3339&to=RFC3339
//   GET  /restaurants/{id}/reservation-settings
//   PUT  /restaurants/{id}/reservation-settings
//   POST /reservations/{id}/seat | /complete | /no-show | /cancel {reason}
// Qoidalar `internal/modules/reservation` da; bu yerda faqat HTTP va egalik.
// └──────────────────────────────────────────────────────────────────────┘

func reservationStatus(err error) int {
	switch {
	case errors.Is(err, reservation.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, reservation.ErrInvalid), errors.Is(err, reservation.ErrClosed):
		return http.StatusBadRequest
	case errors.Is(err, reservation.ErrDisabled), errors.Is(err, reservation.ErrPaymentDisabled),
		errors.Is(err, payments.ErrDepositsDisabled), errors.Is(err, payments.ErrNotConfigured),
		errors.Is(err, catalog.ErrPaymentNotAccepted):
		return http.StatusUnprocessableEntity
	case errors.Is(err, reservation.ErrNoTable), errors.Is(err, reservation.ErrSlotTaken),
		errors.Is(err, reservation.ErrConflict), errors.Is(err, payments.ErrAlreadyPaid):
		return http.StatusConflict
	case errors.Is(err, reservation.ErrTooMany):
		return http.StatusTooManyRequests
	case errors.Is(err, reservation.ErrWalletFunds):
		return http.StatusPaymentRequired
	}
	return http.StatusInternalServerError
}

// reservationView — panel uchun: mijoz ismi va telefoni qo'shiladi
// (restoran mijozga qo'ng'iroq qila olishi kerak).
func (h *HTTP) reservationView(r *http.Request, x *reservation.Reservation, withCustomer bool) map[string]any {
	v := map[string]any{
		"id": x.ID, "restaurant_id": x.RestaurantID, "table_id": x.TableID, "table_label": x.TableLabel,
		"party_size": x.PartySize, "starts_at": x.StartsAt, "ends_at": x.EndsAt, "status": x.Status,
		"deposit_tiyin": x.DepositTiyin, "deposit_method": x.DepositMethod, "deposit_state": x.DepositState,
		"comment": x.Comment, "hold_expires_at": x.HoldExpiresAt, "cancel_reason": x.CancelReason,
		"cancelled_by": x.CancelledBy, "created_at": x.CreatedAt,
		// Mijoz uchun: bepul bekor qilish shu paytgacha.
		"free_cancel_until": x.StartsAt.Add(-reservation.FreeCancelBefore),
	}
	if withCustomer && h.UserRepo != nil {
		if u, err := h.UserRepo.GetByID(r.Context(), x.CustomerID); err == nil {
			v["customer_name"], v["customer_phone"] = u.Name, u.Phone
		}
	}
	return v
}

// payLinkView — to'lov havolasi + ilova WebView'i kutadigan qaytish manzili.
func (h *HTTP) payLinkView(l *reservation.PayLink) map[string]any {
	v := map[string]any{"payment_id": l.PaymentID, "pay_url": l.PayURL, "expires_at": l.ExpiresAt}
	if h.Payments != nil {
		v["return_url"] = h.Payments.ReturnURL()
	}
	return v
}

// bookableTables — bronga yaroqli (faol, sig'imi kiritilgan) stollar soni.
// 0 bo'lsa bron yoqilgan bo'lsa ham bo'sh vaqt chiqmaydi — panel ogohlantiradi.
func (h *HTTP) bookableTables(r *http.Request, restaurantID string) int {
	return h.BookableTablesCtx(r.Context(), restaurantID)
}

func (h *HTTP) RegisterReservationRoutes(mux *http.ServeMux) {
	staff := []users.Role{users.RoleRestaurant, users.RoleAdmin}
	customer := []users.Role{users.RoleCustomer}

	ready := func(w http.ResponseWriter) bool {
		if h.ReservationSvc == nil {
			httpx.Unavailable(w, "stol broni sozlanmagan")
			return false
		}
		return true
	}
	fail := func(w http.ResponseWriter, err error) { httpx.Error(w, reservationStatus(err), err) }

	// ── Mijoz ──

	// OCHIQ (menyu kabi): bo'sh vaqtlar va zaklad qoidalari — istalgan foydalanuvchi
	// (mehmon, admin akkauntidagi egasi ham) ko'radi; bron qilishning o'zi mijoz
	// akkauntini talab qiladi. Avval faqat mijoz roli edi va admin/kirmagan
	// foydalanuvchida ilova bron tugmasini umuman ko'rsatmasdi (2026-11-17).
	mux.HandleFunc("GET /restaurants/{id}/reservations/availability", httpx.PublicCache(0, 0,
		func(w http.ResponseWriter, r *http.Request) {
			if !ready(w) {
				return
			}
			rid := r.PathValue("id")
			if _, err := h.CatalogRepo.GetRestaurant(r.Context(), rid); err != nil {
				fail(w, reservation.ErrNotFound)
				return
			}
			day, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("date"), reservation.Tashkent)
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("date: YYYY-MM-DD"))
				return
			}
			party, _ := strconv.Atoi(r.URL.Query().Get("party"))
			st, err := h.ReservationSvc.Settings(r.Context(), rid)
			if err != nil {
				fail(w, err)
				return
			}
			slots, err := h.ReservationSvc.Availability(r.Context(), rid, day, party)
			if err != nil {
				fail(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]any{
				"enabled": st.Enabled, "deposit_per_person_tiyin": st.DepositPerPersonTiyin,
				"zone_deposits": st.ZoneDeposits, "slot_minutes": st.SlotMinutes,
				"free_cancel_hours": int(reservation.FreeCancelBefore.Hours()),
				"wallet":            h.WalletSvc != nil, "card": h.Payments != nil,
				"slots": slots, "bookable_tables": h.bookableTables(r, rid),
			})
		}))

	mux.HandleFunc("POST /restaurants/{id}/reservations", h.Auth(customer,
		func(w http.ResponseWriter, r *http.Request) {
			if !ready(w) {
				return
			}
			var req struct {
				StartsAt  time.Time `json:"starts_at"`
				PartySize int       `json:"party_size"`
				Zone      string    `json:"zone"`
				Method    string    `json:"method"`
				Channel   string    `json:"channel"`
				Comment   string    `json:"comment"`
			}
			if !httpx.DecodeJSON(w, r, &req) {
				return
			}
			if reservation.Method(req.Method) == reservation.MethodCard {
				if err := h.cardAccepted(r.Context(), r.PathValue("id")); err != nil {
					fail(w, err)
					return
				}
			}
			res, err := h.ReservationSvc.Create(r.Context(), reservation.CreateInput{
				RestaurantID: r.PathValue("id"), CustomerID: users.ClaimsFrom(r).Subject,
				StartsAt: req.StartsAt, PartySize: req.PartySize, Zone: req.Zone,
				Method: reservation.Method(req.Method), Channel: req.Channel, Comment: req.Comment,
			})
			if err != nil {
				fail(w, err)
				return
			}
			out := map[string]any{"reservation": h.reservationView(r, res.Reservation, false)}
			if res.Pay != nil {
				out["pay"] = h.payLinkView(res.Pay)
			}
			httpx.WriteJSON(w, http.StatusCreated, out)
		}))

	mux.HandleFunc("GET /me/reservations", h.Auth(customer,
		func(w http.ResponseWriter, r *http.Request) {
			if !ready(w) {
				return
			}
			list, err := h.ReservationSvc.ForCustomer(r.Context(), users.ClaimsFrom(r).Subject)
			if err != nil {
				fail(w, err)
				return
			}
			out := make([]map[string]any, 0, len(list))
			for _, x := range list {
				v := h.reservationView(r, x, false)
				if h.CatalogRepo != nil {
					if rest, err := h.CatalogRepo.GetRestaurant(r.Context(), x.RestaurantID); err == nil {
						v["restaurant_name"] = rest.Name
					}
				}
				out = append(out, v)
			}
			httpx.WriteJSON(w, http.StatusOK, out)
		}))

	mux.HandleFunc("POST /me/reservations/{id}/cancel", h.Auth(customer,
		func(w http.ResponseWriter, r *http.Request) {
			if !ready(w) {
				return
			}
			x, err := h.ReservationSvc.CancelByCustomer(r.Context(), users.ClaimsFrom(r).Subject, r.PathValue("id"))
			if err != nil {
				fail(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, h.reservationView(r, x, false))
		}))

	mux.HandleFunc("POST /me/reservations/{id}/pay", h.Auth(customer,
		func(w http.ResponseWriter, r *http.Request) {
			if !ready(w) {
				return
			}
			if h.Payments == nil {
				fail(w, reservation.ErrPaymentDisabled)
				return
			}
			x, err := h.ReservationSvc.Get(r.Context(), r.PathValue("id"))
			if err != nil || x.CustomerID != users.ClaimsFrom(r).Subject {
				fail(w, reservation.ErrNotFound)
				return
			}
			if x.Status != reservation.StatusHeld || x.DepositMethod != reservation.MethodCard {
				fail(w, reservation.ErrConflict)
				return
			}
			if err := h.cardAccepted(r.Context(), x.RestaurantID); err != nil {
				fail(w, err)
				return
			}
			p, err := h.Payments.StartForReservation(r.Context(), x.ID, x.CustomerID, x.RestaurantID,
				"Stol broni zakladi", r.URL.Query().Get("channel"))
			if err != nil {
				fail(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, h.payLinkView(&reservation.PayLink{PaymentID: p.ID, PayURL: p.PayURL, ExpiresAt: p.ExpiresAt}))
		}))

	// ── Restoran paneli ──

	mux.HandleFunc("GET /restaurants/{id}/reservations", h.Auth(staff,
		func(w http.ResponseWriter, r *http.Request) {
			if !ready(w) {
				return
			}
			rid, ok := users.EntityIDFor(users.ClaimsFrom(r), r.PathValue("id"))
			if !ok {
				fail(w, reservation.ErrNotFound)
				return
			}
			from, err1 := time.Parse(time.RFC3339, r.URL.Query().Get("from"))
			to, err2 := time.Parse(time.RFC3339, r.URL.Query().Get("to"))
			if err1 != nil || err2 != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("from/to: RFC3339"))
				return
			}
			list, err := h.ReservationSvc.ForRestaurant(r.Context(), rid, from, to)
			if err != nil {
				fail(w, err)
				return
			}
			out := make([]map[string]any, 0, len(list))
			for _, x := range list {
				out = append(out, h.reservationView(r, x, true))
			}
			httpx.WriteJSON(w, http.StatusOK, out)
		}))

	mux.HandleFunc("GET /restaurants/{id}/reservation-settings", h.Auth(staff,
		func(w http.ResponseWriter, r *http.Request) {
			if !ready(w) {
				return
			}
			rid, ok := users.EntityIDFor(users.ClaimsFrom(r), r.PathValue("id"))
			if !ok {
				fail(w, reservation.ErrNotFound)
				return
			}
			st, err := h.ReservationSvc.Settings(r.Context(), rid)
			if err != nil {
				fail(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, st)
		}))

	mux.HandleFunc("PUT /restaurants/{id}/reservation-settings", h.Auth(staff,
		func(w http.ResponseWriter, r *http.Request) {
			if !ready(w) {
				return
			}
			rid, ok := users.EntityIDFor(users.ClaimsFrom(r), r.PathValue("id"))
			if !ok {
				fail(w, reservation.ErrNotFound)
				return
			}
			var in reservation.Settings
			if !httpx.DecodeJSON(w, r, &in) {
				return
			}
			in.RestaurantID = rid
			st, err := h.ReservationSvc.SaveSettings(r.Context(), in)
			if err != nil {
				fail(w, err)
				return
			}
			// Ro'yxatdagi "reservable" belgisi darhol yangilansin.
			h.InvalidateRestaurantDerived(rid)
			httpx.WriteJSON(w, http.StatusOK, st)
		}))

	// Holat amallari: restoran ID'si TOKENDAN (admin — bronning o'zidan).
	act := func(do func(r *http.Request, rid, id string) (*reservation.Reservation, error)) http.HandlerFunc {
		return h.Auth(staff, func(w http.ResponseWriter, r *http.Request) {
			if !ready(w) {
				return
			}
			id := r.PathValue("id")
			c := users.ClaimsFrom(r)
			rid := c.EntityID
			if c.Role == users.RoleAdmin {
				x, err := h.ReservationSvc.Get(r.Context(), id)
				if err != nil {
					fail(w, err)
					return
				}
				rid = x.RestaurantID
			}
			x, err := do(r, rid, id)
			if err != nil {
				fail(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, h.reservationView(r, x, true))
		})
	}
	mux.HandleFunc("POST /reservations/{id}/seat", act(func(r *http.Request, rid, id string) (*reservation.Reservation, error) {
		return h.ReservationSvc.Seat(r.Context(), rid, id)
	}))
	mux.HandleFunc("POST /reservations/{id}/complete", act(func(r *http.Request, rid, id string) (*reservation.Reservation, error) {
		return h.ReservationSvc.Complete(r.Context(), rid, id)
	}))
	mux.HandleFunc("POST /reservations/{id}/no-show", act(func(r *http.Request, rid, id string) (*reservation.Reservation, error) {
		return h.ReservationSvc.MarkNoShow(r.Context(), rid, id)
	}))
	mux.HandleFunc("POST /reservations/{id}/cancel", act(func(r *http.Request, rid, id string) (*reservation.Reservation, error) {
		var req struct {
			Reason string `json:"reason"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
			return nil, reservation.ErrInvalid
		}
		return h.ReservationSvc.CancelByRestaurant(r.Context(), rid, id, req.Reason)
	}))
}
