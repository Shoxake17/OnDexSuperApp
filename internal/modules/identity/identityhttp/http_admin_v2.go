package identityhttp

import (
	"errors"
	"net/http"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/identity"
	"chustapp/internal/modules/identity/users"
)

// Admin (platform realmi) markaziy API — A6 / CC-0.1.
//
//	GET  /v2/admin/organizations?status=pending   KYC navbati
//	POST /v2/admin/organizations/{id}/verify      {decision, reason, stepup_code}
//
// Faqat platform kaliti bilan imzolangan, TOTP bilan ochilgan sessiya.
// Har bir qaror — Authenticator kodi (step-up) + audit.

// adminV2 — platform realmi tokeni + sessiya ikkinchi omil bilan ochilgan.
func (h *HTTP) adminV2(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.merchantAuthReady(w) {
			return
		}
		if !h.AdminIPAllowed(r) {
			httpx.Error(w, http.StatusForbidden, ErrAdminIPDenied)
			return
		}
		h.authV2([]users.Realm{users.RealmPlatform}, func(w http.ResponseWriter, r *http.Request) {
			c := claimsV2From(r)
			if !identity.StrongAMR(c.AMR) {
				httpx.Error(w, http.StatusUnauthorized, errors.New("admin sessiyasi ikki bosqichli tasdiqsiz — qaytadan kiring"))
				return
			}
			httpx.NoStore(w)
			next(w, r)
		})(w, r)
	}
}

func (h *HTTP) RegisterAdminV2Routes(mux *http.ServeMux) {
	// whoami — ekotizimning boshqa servislari (OnDexMap admin serveri, 138)
	// admin tokenini SHU YERDA tekshiradi: imzo, platform kaliti, sessiya
	// faolligi (chiqish/bloklash darhol kuchga kiradi), TOTP. Ular kalit
	// saqlamaydi va o'z akkaunt bazasini yuritmaydi — bitta panel, bitta kirish.
	mux.HandleFunc("GET /v2/admin/whoami", h.adminV2(func(w http.ResponseWriter, r *http.Request) {
		c := claimsV2From(r)
		u, err := h.UserRepo.GetByID(r.Context(), c.Subject)
		if err != nil || u.Role != users.RoleAdmin || u.IsDeleted() {
			httpx.Error(w, http.StatusUnauthorized, errors.New("admin emas"))
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"user_id": u.ID, "name": u.Name, "phone": u.Phone,
			"session_id": c.SessionID, "amr": c.AMR, "expires_at": c.ExpiresAt})
	}))

	mux.HandleFunc("GET /v2/admin/organizations", h.adminV2(func(w http.ResponseWriter, r *http.Request) {
		list, err := h.MerchantAuth.Organizations(r.Context(), claimsV2From(r).Subject, r.URL.Query().Get("status"))
		if err != nil {
			respondDirectoryError(w, err)
			return
		}
		out := make([]map[string]any, 0, len(list))
		for _, o := range list {
			out = append(out, map[string]any{"id": o.ID, "name": o.Name, "legal_form": o.LegalForm, "tin": o.TIN,
				"status": o.Status, "status_reason": o.StatusReason, "owner_user_id": o.OwnerUserID,
				"created_at": o.CreatedAt, "verified_at": o.VerifiedAt})
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"organizations": out})
	}))

	mux.HandleFunc("POST /v2/admin/organizations/{id}/verify", h.adminV2(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Decision string `json:"decision"`
			Reason   string `json:"reason"`
			StepUp   string `json:"stepup_code"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		if len(req.StepUp) > 32 || len(req.Reason) > 2000 {
			httpx.Error(w, http.StatusBadRequest, errors.New("maydon juda uzun"))
			return
		}
		o, err := h.MerchantAuth.DecideOrganization(r.Context(), claimsV2From(r).Subject, r.PathValue("id"),
			req.Decision, req.Reason, req.StepUp, merchantMeta(r, ""))
		if err != nil {
			respondDirectoryError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": o.ID, "status": o.Status, "status_reason": o.StatusReason,
			"verified_at": o.VerifiedAt})
	}))
}

var ErrAdminIPDenied = errors.New("admin paneli bu tarmoqdan ochilmaydi")
