package identityhttp

import (
	"errors"
	"net/http"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/modules/identity"
	"chustapp/internal/modules/identity/authz"
	"chustapp/internal/modules/identity/users"
)

// Merchant katalogi (A3c, AUTH-PHASE-A.md 7-bo'lim).
//
// ┌─ MARSHRUTLAR ─────────────────────────────────────────────────────────┐
//   POST   /v2/merchant/signup                         (ochiq: telefon kodi + parol)
//   GET    /v2/merchant/me
//   GET    /v2/merchant/businesses/{id}/staff           staff.view
//   POST   /v2/merchant/businesses/{id}/staff           staff.manage (taklif)
//   PATCH  /v2/merchant/businesses/{id}/staff/{mid}     staff.manage
//   POST   /v2/merchant/businesses/{id}/staff/{mid}/dismiss
//   POST   /v2/merchant/businesses/{id}/staff/{mid}/invite   (qayta taklif)
//   GET    /v2/merchant/businesses/{id}/roles           staff.view
//   POST   /v2/merchant/businesses/{id}/roles           staff.manage
// └───────────────────────────────────────────────────────────────────────┘
//
// Faqat merchant realmi EdDSA tokeni. Biznes amali faqat a'zolik ruxsat
// bergan ILOVA sessiyasidan (masalan "faqat OnDexPro" xodimi panel API'sini
// chaqira olmaydi). Begona biznes — 404.

// signupIPLimiter — ro'yxatdan o'tish: Argon2 (64 MB) + kod tekshiruvi; halol
// foydalanuvchi bir necha marta chaqiradi.
var signupIPLimiter = ratelimit.New(0.05, 10).Shared("signupIPLimiter")

func respondDirectoryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, authz.ErrNotFound):
		httpx.Error(w, http.StatusNotFound, errors.New("topilmadi"))
	case errors.Is(err, authz.ErrForbidden), errors.Is(err, authz.ErrSuspended):
		httpx.Error(w, http.StatusForbidden, err)
	case errors.Is(err, authz.ErrInvalid):
		httpx.Error(w, http.StatusBadRequest, err)
	case errors.Is(err, identity.ErrMFAInvalid):
		// Step-up kodi noto'g'ri — 401 EMAS: klientlar 401 ni "sessiya
		// tugadi" deb tushunib foydalanuvchini tizimdan chiqarib yuborardi.
		httpx.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "Authenticator kodi noto'g'ri", "step_up_invalid": true})
	case errors.Is(err, identity.ErrStepUpRequired):
		// Ilova Authenticator kodini so'rab, so'rovni `stepup_code` bilan takrorlaydi.
		httpx.WriteJSON(w, http.StatusPreconditionRequired, map[string]any{"error": err.Error(), "step_up_required": true})
	case errors.Is(err, authz.ErrConflict), errors.Is(err, identity.ErrAccountExists):
		httpx.Error(w, http.StatusConflict, err)
	default:
		respondMerchantAuthError(w, err)
	}
}

// businessApp — sessiya ilovasi shu biznesdagi a'zolikka ruxsat etilganmi.
// Rad etilsa javobni o'zi yozadi.
func (h *HTTP) businessApp(w http.ResponseWriter, r *http.Request, bizID string) bool {
	c := claimsV2From(r)
	acc, err := h.MerchantAuth.Access(r.Context(), c.Subject, bizID)
	if err != nil {
		respondDirectoryError(w, err)
		return false
	}
	if !acc.AllowsApp(authz.AppForClient(c.ClientID)) {
		httpx.Error(w, http.StatusForbidden, identity.ErrAppNotAllowed)
		return false
	}
	return true
}

func (h *HTTP) merchantV2(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.merchantAuthReady(w) {
			return
		}
		h.authV2([]users.Realm{users.RealmMerchant}, next)(w, r)
	}
}

// bizV2 — merchant tokeni + biznes/ilova tekshiruvi; handler (actor, biznes) oladi.
func (h *HTTP) bizV2(next func(w http.ResponseWriter, r *http.Request, actor, biz string)) http.HandlerFunc {
	return h.merchantV2(func(w http.ResponseWriter, r *http.Request) {
		biz := r.PathValue("id")
		if !h.businessApp(w, r, biz) {
			return
		}
		next(w, r, claimsV2From(r).Subject, biz)
	})
}

func (h *HTTP) RegisterMerchantRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v2/merchant/signup", func(w http.ResponseWriter, r *http.Request) {
		if !h.merchantAuthReady(w) {
			return
		}
		var req struct {
			Phone           string `json:"phone"`
			Code            string `json:"code"`
			Password        string `json:"password"`
			PasswordConfirm string `json:"password_confirm"`
			FirstName       string `json:"first_name"`
			LastName        string `json:"last_name"`
			Org             struct {
				Name      string `json:"name"`
				LegalForm string `json:"legal_form"`
				TIN       string `json:"tin"`
			} `json:"org"`
			Business struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"business"`
			ClientID   string `json:"client_id"`
			DeviceName string `json:"device_name"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		if len(req.Password) > users.MaxPasswordLength || len(req.PasswordConfirm) > users.MaxPasswordLength {
			httpx.Error(w, http.StatusBadRequest, users.ErrInvalidCredentials)
			return
		}
		// Argon2 va kod tekshiruvi oldidan (forma xatosi `Signup` ichida bepul).
		if httpx.RateLimited(w, signupIPLimiter, httpx.ClientIP(r)) {
			return
		}
		out, err := h.MerchantAuth.Signup(r.Context(), identity.SignupInput{Phone: req.Phone, Code: req.Code,
			Password: req.Password, PasswordConfirm: req.PasswordConfirm, FirstName: req.FirstName, LastName: req.LastName,
			OrgName: req.Org.Name, LegalForm: req.Org.LegalForm, TIN: req.Org.TIN,
			BusinessType: authz.BusinessType(req.Business.Type), BusinessName: req.Business.Name,
			ClientID: req.ClientID}, merchantMeta(r, req.DeviceName))
		if err != nil {
			respondDirectoryError(w, err)
			return
		}
		writeOutcome(w, out)
	})

	mux.HandleFunc("GET /v2/merchant/me", h.merchantV2(func(w http.ResponseWriter, r *http.Request) {
		me, err := h.MerchantAuth.Me(r.Context(), claimsV2From(r).Subject)
		if err != nil {
			respondDirectoryError(w, err)
			return
		}
		httpx.NoStore(w)
		httpx.WriteJSON(w, http.StatusOK, me)
	}))

	mux.HandleFunc("GET /v2/merchant/businesses/{id}/staff", h.bizV2(func(w http.ResponseWriter, r *http.Request, actor, biz string) {
		list, err := h.MerchantAuth.ListStaff(r.Context(), actor, biz)
		if err != nil {
			respondDirectoryError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"staff": list})
	}))

	mux.HandleFunc("POST /v2/merchant/businesses/{id}/staff", h.bizV2(func(w http.ResponseWriter, r *http.Request, actor, biz string) {
		var req struct {
			Phone     string   `json:"phone"`
			FirstName string   `json:"first_name"`
			LastName  string   `json:"last_name"`
			RoleID    string   `json:"role_id"`
			Apps      []string `json:"apps"`
			StepUp    string   `json:"stepup_code"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		v, err := h.MerchantAuth.AddStaff(r.Context(), actor, biz, identity.AddStaffInput{Phone: req.Phone,
			FirstName: req.FirstName, LastName: req.LastName, RoleID: req.RoleID, Apps: req.Apps, StepUpCode: req.StepUp}, merchantMeta(r, ""))
		if err != nil {
			respondDirectoryError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusCreated, v)
	}))

	mux.HandleFunc("PATCH /v2/merchant/businesses/{id}/staff/{mid}", h.bizV2(func(w http.ResponseWriter, r *http.Request, actor, biz string) {
		var req struct {
			RoleID string   `json:"role_id"`
			Apps   []string `json:"apps"`
			StepUp string   `json:"stepup_code"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		v, err := h.MerchantAuth.UpdateStaff(r.Context(), actor, biz, r.PathValue("mid"),
			identity.UpdateStaffInput{RoleID: req.RoleID, Apps: req.Apps, StepUpCode: req.StepUp}, merchantMeta(r, ""))
		if err != nil {
			respondDirectoryError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, v)
	}))

	mux.HandleFunc("POST /v2/merchant/businesses/{id}/staff/{mid}/dismiss", h.bizV2(func(w http.ResponseWriter, r *http.Request, actor, biz string) {
		if err := h.MerchantAuth.DismissStaff(r.Context(), actor, biz, r.PathValue("mid"), merchantMeta(r, "")); err != nil {
			respondDirectoryError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /v2/merchant/businesses/{id}/staff/{mid}/invite", h.bizV2(func(w http.ResponseWriter, r *http.Request, actor, biz string) {
		v, err := h.MerchantAuth.ReinviteStaff(r.Context(), actor, biz, r.PathValue("mid"), merchantMeta(r, ""))
		if err != nil {
			respondDirectoryError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, v)
	}))

	mux.HandleFunc("GET /v2/merchant/businesses/{id}/roles", h.bizV2(func(w http.ResponseWriter, r *http.Request, actor, biz string) {
		v, err := h.MerchantAuth.Roles(r.Context(), actor, biz)
		if err != nil {
			respondDirectoryError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, v)
	}))

	mux.HandleFunc("POST /v2/merchant/businesses/{id}/roles", h.bizV2(func(w http.ResponseWriter, r *http.Request, actor, biz string) {
		var req struct {
			Key         string             `json:"key"`
			Name        string             `json:"name"`
			Permissions []authz.Permission `json:"permissions"`
			StepUp      string             `json:"stepup_code"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		role, err := h.MerchantAuth.CreateRole(r.Context(), actor, biz,
			identity.CreateRoleInput{Key: req.Key, Name: req.Name, Permissions: req.Permissions, StepUpCode: req.StepUp}, merchantMeta(r, ""))
		if err != nil {
			respondDirectoryError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusCreated, role)
	}))
}
