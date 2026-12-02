package alerts

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/identity/users"
)

// HTTP — modulning HTTP qismi (MM-1.3, ADR-003). Bog'liqliklarni
// kompozitsiya ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth        users.AuthFunc
	AlertsSvc   *Service
	CatalogRepo catalog.Repository
}

// ┌─ "BILDIRISHNOMALAR" MARKAZI ───────────────────────────────────────────┐
// Restoran FAQAT o'z bildirishnomalarini ko'radi va o'qilgan qiladi
// (`EntityID` tokendan). Affitsiant, kuryer, mijoz kira olmaydi — jonli
// kanal ham faqat restoran akkauntiga ochiladi (`managerTopicIfRestaurant`).
// Platforma yangilanishini faqat admin yuboradi.
// └────────────────────────────────────────────────────────────────────────┘

const alertsBodyLimit = 16 << 10

var alertIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func alertsHTTPError(w http.ResponseWriter, err error) {
	if IsValidation(err) {
		httpx.Error(w, http.StatusBadRequest, err)
		return
	}
	httpx.Error(w, http.StatusInternalServerError, err)
}

func (h *HTTP) RegisterAlerts(mux *http.ServeMux) {
	roles := []users.Role{users.RoleRestaurant, users.RoleAdmin}

	// own — egalik (HAMMA narsadan oldin), xizmat, restoran mavjudligi.
	own := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		restaurantID, ok := users.EntityIDFor(users.ClaimsFrom(r), r.PathValue("id"))
		if !ok {
			httpx.Error(w, http.StatusNotFound, errors.New("restoran topilmadi"))
			return "", false
		}
		if h.AlertsSvc == nil {
			httpx.Unavailable(w, "bildirishnomalar xizmati sozlanmagan")
			return "", false
		}
		if _, err := h.CatalogRepo.GetRestaurant(r.Context(), restaurantID); err != nil {
			httpx.Error(w, http.StatusNotFound, errors.New("restoran topilmadi"))
			return "", false
		}
		return restaurantID, true
	}

	// GET /restaurants/{id}/notifications
	//   ?category=new&period=today&q=to'lov&before=120&limit=30
	//   ?after=118 — jonli kanal uzilganda o'tkazib yuborilganlar (o'sish tartibida).
	mux.HandleFunc("GET /restaurants/{id}/notifications", h.Auth(roles,
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID, ok := own(w, r)
			if !ok {
				return
			}
			qs := r.URL.Query()
			category, err := ParseCategory(qs.Get("category"))
			if err != nil {
				alertsHTTPError(w, err)
				return
			}
			since, err := PeriodSince(qs.Get("period"), time.Now())
			if err != nil {
				alertsHTTPError(w, err)
				return
			}
			before, err := httpx.ParseSeqParam(qs.Get("before"), "before")
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			after, err := httpx.ParseSeqParam(qs.Get("after"), "after")
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			limit := 30
			if v := qs.Get("limit"); v != "" {
				limit, err = strconv.Atoi(v)
				if err != nil || limit < 1 || limit > MaxLimit {
					httpx.Error(w, http.StatusBadRequest, errors.New("limit 1 dan 100 gacha bo'lishi kerak"))
					return
				}
			}
			items, err := h.AlertsSvc.List(r.Context(), restaurantID, Query{
				Category: category, Since: since, Search: qs.Get("q"),
				BeforeSeq: before, AfterSeq: after, UnreadOnly: qs.Get("unread") == "1", Limit: limit,
			})
			if err != nil {
				alertsHTTPError(w, err)
				return
			}
			counts, err := h.AlertsSvc.Counts(r.Context(), restaurantID, since)
			if err != nil {
				alertsHTTPError(w, err)
				return
			}
			unread, latest, err := h.AlertsSvc.Summary(r.Context(), restaurantID)
			if err != nil {
				alertsHTTPError(w, err)
				return
			}
			views := make([]View, 0, len(items))
			for _, n := range items {
				views = append(views, ToView(n))
			}
			var next int64
			if after == 0 && len(items) == limit {
				next = items[len(items)-1].Seq
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]any{
				"items":       views,
				"next_before": next,
				"counts":      counts,
				"unread":      unread,
				"latest_seq":  latest,
				"categories":  Categories(),
			})
		}))

	// GET /restaurants/{id}/notifications/summary — qo'ng'iroq belgisi.
	mux.HandleFunc("GET /restaurants/{id}/notifications/summary", h.Auth(roles,
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID, ok := own(w, r)
			if !ok {
				return
			}
			unread, latest, err := h.AlertsSvc.Summary(r.Context(), restaurantID)
			if err != nil {
				alertsHTTPError(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"unread": unread, "latest_seq": latest})
		}))

	// POST /restaurants/{id}/notifications/{nid}/read
	mux.HandleFunc("POST /restaurants/{id}/notifications/{nid}/read", h.Auth(roles,
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID, ok := own(w, r)
			if !ok {
				return
			}
			id := r.PathValue("nid")
			if !alertIDRe.MatchString(id) {
				httpx.Error(w, http.StatusNotFound, errors.New("bildirishnoma topilmadi"))
				return
			}
			unread, err := h.AlertsSvc.MarkRead(r.Context(), restaurantID, id)
			if err != nil {
				alertsHTTPError(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"unread": unread})
		}))

	// POST /restaurants/{id}/notifications/read-all  {"up_to_seq": 120}
	mux.HandleFunc("POST /restaurants/{id}/notifications/read-all", h.Auth(roles,
		func(w http.ResponseWriter, r *http.Request) {
			restaurantID, ok := own(w, r)
			if !ok {
				return
			}
			var req struct {
				UpToSeq int64 `json:"up_to_seq"`
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, alertsBodyLimit))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("so'rov noto'g'ri shaklda"))
				return
			}
			updated, unread, err := h.AlertsSvc.MarkAllRead(r.Context(), restaurantID, req.UpToSeq)
			if err != nil {
				alertsHTTPError(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"updated": updated, "unread": unread})
		}))

	// POST /admin/restaurant-notifications  {"restaurant_id":"", "title":"...", "body":"..."}
	// Platforma yangilanishi: `restaurant_id` bo'sh — barcha restoranlarga.
	mux.HandleFunc("POST /admin/restaurant-notifications", h.Auth([]users.Role{users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			if h.AlertsSvc == nil {
				httpx.Unavailable(w, "bildirishnomalar xizmati sozlanmagan")
				return
			}
			var req struct {
				RestaurantID string `json:"restaurant_id"`
				Title        string `json:"title"`
				Body         string `json:"body"`
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, alertsBodyLimit))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("so'rov noto'g'ri shaklda"))
				return
			}
			title, err := ValidateText(req.Title, MaxTitleLen, true, "Sarlavha")
			if err != nil {
				alertsHTTPError(w, err)
				return
			}
			body, err := ValidateText(req.Body, MaxBodyLen, false, "Matn")
			if err != nil {
				alertsHTTPError(w, err)
				return
			}
			var targets []string
			if id := strings.TrimSpace(req.RestaurantID); id != "" {
				if _, err := h.CatalogRepo.GetRestaurant(r.Context(), id); err != nil {
					httpx.Error(w, http.StatusNotFound, errors.New("restoran topilmadi"))
					return
				}
				targets = []string{id}
			} else {
				list, err := h.CatalogRepo.ListRestaurants(r.Context())
				if err != nil {
					httpx.Error(w, http.StatusInternalServerError, err)
					return
				}
				for _, rest := range list {
					targets = append(targets, rest.ID)
				}
			}
			broadcastID := httpx.NewID()
			sent := 0
			for _, rid := range targets {
				n, err := h.AlertsSvc.Publish(r.Context(), rid, Input{
					Kind: KindPlatformUpdate, Category: CategoryUpdate,
					Title: title, Body: body, DedupeKey: "platform_update:" + broadcastID,
				})
				if err != nil {
					slog.Error("platforma yangilanishi yuborilmadi", "restaurant", rid, "err", err)
					continue
				}
				if n != nil {
					sent++
				}
			}
			slog.Info("platforma yangilanishi yuborildi", "broadcast", broadcastID, "sent", sent,
				"by", users.ClaimsFrom(r).Subject)
			httpx.WriteJSON(w, http.StatusCreated, map[string]any{"sent": sent})
		}))
}
