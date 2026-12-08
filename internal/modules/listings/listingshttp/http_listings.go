// Package listingshttp — e'lonlar (IshJoy) endpointlari.
//
// Qoidalar (yangi endpoint qo'shganda ham):
//   - Marshrutlar DOIM ro'yxatdan o'tadi, rollar to'g'ridan-to'g'ri
//     `h.Auth(...)` ichida yoziladi (httpapi authz matritsasi shu qolipni
//     manba koddan topib, tokensiz so'rov 401 olishini tekshiradi).
//   - Har handler avval `h.gate` ni chaqiradi: xizmat yo'q 503, flag o'chiq 404.
//   - Foydalanuvchi ID faqat tokendan (`users.ClaimsFrom`), tanadan EMAS.
//   - Tana: `decode` (16 KB chegara, noma'lum maydon = 400).
//   - Xatolar: `writeErr` (ichki xato matni foydalanuvchiga chiqmaydi).
package listingshttp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/flags"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/listings"
)

// HTTP — shu modul endpointlari. Bog'liqliklarni kompozitsiya ildizi beradi.
type HTTP struct {
	Auth users.AuthFunc
	// AdminAction — sabab + step-up 2FA + admin audit (httpapi.adminAction).
	// Moderatsiya endpointlari (IJ-5) shu bilan o'raladi.
	AdminAction func(action string, needReason bool, next http.HandlerFunc) http.HandlerFunc
	Flags       *flags.Service
	Svc         *listings.Service
}

// customer — e'lon joylay oladigan va ko'ra oladigan rollar.
var customer = []users.Role{users.RoleCustomer}

// Register — marshrutlar. Keyingi vazifalar shu yerga qo'shadi.
func (h *HTTP) Register(mux *http.ServeMux) {
	// Mening e'lonlarim (har holatda).
	mux.HandleFunc("GET /v2/listings/mine", h.Auth(customer, func(w http.ResponseWriter, r *http.Request) {
		uid, ok := h.gate(w, r)
		if !ok {
			return
		}
		list, err := h.Svc.Mine(r.Context(), uid)
		if err != nil {
			writeErr(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"listings": list})
	}))

	// Kategoriyalar (ilova formasi uchun).
	mux.HandleFunc("GET /v2/listings/categories", h.Auth(customer, func(w http.ResponseWriter, r *http.Request) {
		if _, ok := h.gate(w, r); !ok {
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"categories": listings.Categories})
	}))
}

// gate — xizmat yo'q: 503; flag o'chiq: modul "yo'q" (404). O'tsa —
// so'rov egasining foydalanuvchi ID'si.
func (h *HTTP) gate(w http.ResponseWriter, r *http.Request) (string, bool) {
	if h.Svc == nil || h.Flags == nil {
		httpx.Error(w, http.StatusServiceUnavailable, errors.New("e'lonlar xizmati ulanmagan"))
		return "", false
	}
	c := users.ClaimsFrom(r)
	if c == nil || c.Subject == "" {
		httpx.Error(w, http.StatusUnauthorized, errors.New("kirish kerak"))
		return "", false
	}
	if !h.Flags.Enabled(r.Context(), listings.FlagKey, flags.Subject{UserID: c.Subject}) {
		http.NotFound(w, r)
		return "", false
	}
	return c.Subject, true
}

// decode — JSON tana: 16 KB chegara, noma'lum maydon rad etiladi.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return listings.ErrInvalid
	}
	return nil
}

// writeErr — domen xatosi -> HTTP holati; noma'lum xato matni yashiriladi.
func writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, listings.ErrInvalid):
		httpx.Error(w, http.StatusBadRequest, listings.ErrInvalid)
	case errors.Is(err, listings.ErrNotFound):
		httpx.Error(w, http.StatusNotFound, listings.ErrNotFound)
	case errors.Is(err, listings.ErrForbidden):
		httpx.Error(w, http.StatusForbidden, listings.ErrForbidden)
	case errors.Is(err, listings.ErrTransition), errors.Is(err, listings.ErrConflict):
		httpx.Error(w, http.StatusConflict, err)
	case errors.Is(err, listings.ErrLimit):
		httpx.Error(w, http.StatusTooManyRequests, listings.ErrLimit)
	default:
		httpx.Error(w, http.StatusInternalServerError, errors.New("ichki xato"))
	}
}

var _ = decode // IJ-3 dan boshlab ishlatiladi
