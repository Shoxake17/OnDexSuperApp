package identityhttp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/qasandbox"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/modules/identity"
	"chustapp/internal/modules/identity/users"
)

// Markaziy sessiya API'si (A2, docs/architecture/AUTH-PHASE-A.md).
//
// ┌─ BU YERDA NIMA BOR ───────────────────────────────────────────────────┐
//   GET    /.well-known/jwks.json   — ochiq kalitlar (servislar tokenni o'zi tekshiradi)
//   POST   /v2/auth/token/refresh   — refresh rotatsiyasi
//   POST   /v2/auth/logout          — joriy sessiyani yopish
//   GET    /v2/auth/sessions        — mening qurilmalarim
//   DELETE /v2/auth/sessions/{id}   — boshqa qurilmani yopish
// Kirish (sessiya OCHISH) — A3 da (merchant OTP/parol/TOTP oqimlari).
// └───────────────────────────────────────────────────────────────────────┘
//
// Eski `/auth/*` va HS256 tokenlar o'zgarishsiz ishlaydi; bu marshrutlar
// FAQAT yangi (EdDSA) tokenni qabul qiladi.

// refreshIPLimiter — refresh endpointi: halol klient 10 daqiqada ~1 marta
// chaqiradi; o'g'irlangan tokenlarni ko'r-ko'rona sinashga qarshi.
var refreshIPLimiter = ratelimit.New(0.5, 30).Shared("refreshIPLimiter")

const claimsV2Key ctxKey = 1

// identityReady — markaziy sessiya xizmati ulanganmi.
func (h *HTTP) identityReady(w http.ResponseWriter) bool {
	if h.Identity == nil {
		httpx.Unavailable(w, "yangi kirish tizimi hali yoqilmagan")
		return false
	}
	return true
}

// authV2 — EdDSA access tokenni tekshiradi VA sessiya markazda faolligini
// tasdiqlaydi. `realms` bo'sh bo'lmasa token shu realmlardan biriga
// tegishli bo'lishi shart.
func (h *HTTP) authV2(realms []users.Realm, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.identityReady(w) {
			return
		}
		hv := r.Header.Get("Authorization")
		if !strings.HasPrefix(hv, "Bearer ") {
			httpx.Error(w, http.StatusUnauthorized, errors.New("Authorization: Bearer <token> talab qilinadi"))
			return
		}
		c, err := h.Identity.Authenticate(r.Context(), strings.TrimPrefix(hv, "Bearer "), realms...)
		if err != nil {
			if errors.Is(err, identity.ErrTokenInvalid) {
				httpx.Error(w, http.StatusUnauthorized, errors.New("sessiya tugagan — qaytadan kiring"))
				return
			}
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		// ONDEXECOSY-510: QA admin (platform realmi) faqat o'qiydi.
		if c.Realm == users.RealmPlatform && h.QaAdminReadOnly(r, c.Subject) {
			httpx.Error(w, http.StatusForbidden, qasandbox.ErrQAAdminReadOnly)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), claimsV2Key, c)))
	}
}

func claimsV2From(r *http.Request) *identity.AccessClaims {
	c, _ := r.Context().Value(claimsV2Key).(*identity.AccessClaims)
	return c
}

type sessionView struct {
	ID         string    `json:"id"`
	ClientID   string    `json:"client_id"`
	DeviceName string    `json:"device_name,omitempty"`
	UserAgent  string    `json:"user_agent,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	Current    bool      `json:"current"`
}

func (h *HTTP) RegisterAuthV2Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		if !h.identityReady(w) {
			return
		}
		body, err := h.Identity.Issuer().Keys().JWKS()
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		// Ochiq ma'lumot, lekin kalit rotatsiyasi tez yetib borishi uchun qisqa kesh.
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.Header().Set("Content-Type", "application/jwk-set+json")
		_, _ = w.Write(body)
	})

	mux.HandleFunc("POST /v2/auth/token/refresh", func(w http.ResponseWriter, r *http.Request) {
		if !h.identityReady(w) {
			return
		}
		if httpx.RateLimited(w, refreshIPLimiter, httpx.ClientIP(r)) {
			return
		}
		var req struct {
			RefreshToken string `json:"refresh_token"`
			// Ixtiyoriy: javob yo'qolsa xuddi shu kalit bilan takrorlanadi
			// (ONDEXECOSY-550). Eski klientlar yubormaydi — avvalgi qoida.
			RetryKey string `json:"retry_key"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		httpx.NoStore(w)
		tok, err := h.Identity.RefreshPublic(r.Context(), req.RefreshToken,
			identity.Meta{IP: httpx.ClientIP(r), UserAgent: r.UserAgent(), RetryKey: req.RetryKey})
		switch {
		case err == nil:
			httpx.WriteJSON(w, http.StatusOK, tok)
		case errors.Is(err, identity.ErrRefreshInvalid), errors.Is(err, identity.ErrRefreshReuse):
			httpx.Error(w, http.StatusUnauthorized, err)
		default:
			httpx.Error(w, http.StatusInternalServerError, err)
		}
	})

	mux.HandleFunc("POST /v2/auth/logout", h.authV2(nil, func(w http.ResponseWriter, r *http.Request) {
		if err := h.Identity.Logout(r.Context(), claimsV2From(r)); err != nil && !errors.Is(err, identity.ErrNotFound) {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("GET /v2/auth/sessions", h.authV2(nil, func(w http.ResponseWriter, r *http.Request) {
		c := claimsV2From(r)
		list, err := h.Identity.ListSessions(r.Context(), c.Subject)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		out := make([]sessionView, 0, len(list))
		for _, x := range list {
			out = append(out, sessionView{ID: x.ID, ClientID: x.ClientID, DeviceName: x.DeviceName,
				UserAgent: x.UserAgent, CreatedAt: x.CreatedAt, LastUsedAt: x.LastUsedAt, Current: x.ID == c.SessionID})
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"sessions": out})
	}))

	mux.HandleFunc("DELETE /v2/auth/sessions/{id}", h.authV2(nil, func(w http.ResponseWriter, r *http.Request) {
		c := claimsV2From(r)
		err := h.Identity.RevokeOwn(r.Context(), c.Subject, r.PathValue("id"))
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, identity.ErrNotFound):
			// Begona yoki mavjud bo'lmagan sessiya — bir xil javob.
			httpx.Error(w, http.StatusNotFound, errors.New("sessiya topilmadi"))
		default:
			httpx.Error(w, http.StatusInternalServerError, err)
		}
	}))
}

type ctxKey int
