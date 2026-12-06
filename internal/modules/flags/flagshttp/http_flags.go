// Package flagshttp — feature flag endpointlari (AS-1.2, ONDEXECOSY-607).
package flagshttp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/flags"
	"chustapp/internal/modules/identity/users"
)

// reasonHeader — admin amali sababi (httpapi.adminAction bilan bir xil
// sarlavha; u sababni majburlaydi, bu yerda esa audit uchun o'qiladi).
const reasonHeader = "X-OnDex-Reason"

// HTTP — shu modul endpointlari. Bog'liqliklarni kompozitsiya ildizi beradi.
type HTTP struct {
	Auth users.AuthFunc
	// AdminAction — sabab + step-up 2FA + admin audit (httpapi.adminAction).
	AdminAction func(action string, needReason bool, next http.HandlerFunc) http.HandlerFunc
	Flags       *flags.Service
}

// RegisterFlagRoutes — rollar ATAYLAB to'g'ridan-to'g'ri `h.Auth(...)` ichida
// yozilgan: httpapi authz matritsasi himoyalangan marshrutlarni manba koddan
// shu qolip bo'yicha topadi (o'zgaruvchi yoki o'ram marshrutni testdan yashiradi).
func (h *HTTP) RegisterFlagRoutes(mux *http.ServeMux) {
	// GET /config/flags — ilovalar uchun: faqat `public` flag'lar, so'rov
	// egasi (foydalanuvchi + tanlangan biznes) uchun hisoblangan.
	mux.HandleFunc("GET /config/flags", h.Auth(nil, func(w http.ResponseWriter, r *http.Request) {
		if h.unavailable(w) {
			return
		}
		httpx.WriteJSON(w, http.StatusOK, h.Flags.EvaluatePublic(r.Context(), subjectOf(r)))
	}))

	mux.HandleFunc("GET /admin/flags", h.Auth([]users.Role{users.RoleAdmin}, func(w http.ResponseWriter, r *http.Request) {
		if h.unavailable(w) {
			return
		}
		list, err := h.Flags.List(r.Context())
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, errors.New("flag'larni o'qib bo'lmadi"))
			return
		}
		if list == nil {
			list = []flags.Flag{}
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"flags": list})
	}))

	mux.HandleFunc("GET /admin/flags/audit", h.Auth([]users.Role{users.RoleAdmin}, func(w http.ResponseWriter, r *http.Request) {
		if h.unavailable(w) {
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		log, err := h.Flags.Audit(r.Context(), r.URL.Query().Get("key"), limit)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, errors.New("tarixni o'qib bo'lmadi"))
			return
		}
		if log == nil {
			log = []flags.AuditEntry{}
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"audit": log})
	}))

	// PUT /admin/flags/{key} — yaratish/o'zgartirish. Sabab + step-up 2FA
	// majburiy; har o'zgarish flags.audit ga (oldin/keyin) yoziladi.
	mux.HandleFunc("PUT /admin/flags/{key}", h.Auth([]users.Role{users.RoleAdmin}, h.AdminAction("flags.set", true,
		func(w http.ResponseWriter, r *http.Request) {
			if h.unavailable(w) {
				return
			}
			var in struct {
				Description     string   `json:"description"`
				Enabled         bool     `json:"enabled"`
				RolloutPercent  int      `json:"rollout_percent"`
				AllowBusinesses []string `json:"allow_businesses"`
				DenyBusinesses  []string `json:"deny_businesses"`
				AllowUsers      []string `json:"allow_users"`
				Public          bool     `json:"public"`
			}
			dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&in); err != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("so'rov tanasi noto'g'ri"))
				return
			}
			c := users.ClaimsFrom(r)
			f, err := h.Flags.Set(r.Context(), flags.Flag{
				Key: r.PathValue("key"), Description: in.Description, Enabled: in.Enabled,
				RolloutPercent: in.RolloutPercent, AllowBusinesses: in.AllowBusinesses,
				DenyBusinesses: in.DenyBusinesses, AllowUsers: in.AllowUsers, Public: in.Public,
			}, c.Subject, reasonOf(r))
			switch {
			case errors.Is(err, flags.ErrInvalid), errors.Is(err, flags.ErrNoReason):
				httpx.Error(w, http.StatusBadRequest, err)
			case err != nil:
				httpx.Error(w, http.StatusInternalServerError, errors.New("flag saqlanmadi"))
			default:
				httpx.WriteJSON(w, http.StatusOK, f)
			}
		})))
}

// unavailable — xizmat ulanmagan bo'lsa (kirish tekshiruvidan KEYIN) 503.
func (h *HTTP) unavailable(w http.ResponseWriter) bool {
	if h.Flags == nil {
		httpx.Error(w, http.StatusServiceUnavailable, errors.New("feature flag xizmati ulanmagan"))
		return true
	}
	return false
}

func subjectOf(r *http.Request) flags.Subject {
	c := users.ClaimsFrom(r)
	if c == nil {
		return flags.Subject{}
	}
	biz := c.BusinessID
	if biz == "" {
		biz = c.EntityID
	}
	return flags.Subject{UserID: c.Subject, BusinessID: biz}
}

func reasonOf(r *http.Request) string {
	v := r.Header.Get(reasonHeader)
	if d, err := url.QueryUnescape(v); err == nil {
		v = d
	}
	return strings.TrimSpace(v)
}
