package identityhttp

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/modules/identity"
	"chustapp/internal/modules/identity/users"
)

// OnDex ID akkaunt sahifasi — passport.ondex.uz (Plane 270).
//
// ┌─ XAVFSIZLIK ──────────────────────────────────────────────────────────┐
// Sahifa SSO cookie (`__Host-ondex_sso`, HttpOnly, SameSite=Lax) bilan
// ishlaydi — token brauzerga umuman chiqmaydi. Cookie bilan ishlaydigan
// HAR BIR o'zgartiruvchi so'rov uchun ikki qatlam CSRF himoyasi:
//   - `X-OnDex-Account: 1` sarlavhasi — begona sayt uni preflight'siz
//     yubora olmaydi (CORS bu yo'llarga ruxsat bermaydi);
//   - `Origin` (yoki `Sec-Fetch-Site`) aynan shu sayt bo'lishi SHART.
// Parolni almashtirish — joriy parol + Authenticator kodi (step-up), so'ng
// BARCHA sessiyalar yopiladi.
// └───────────────────────────────────────────────────────────────────────┘

var accountLimiter = ratelimit.New(1, 40).Shared("accountLimiter") // akkaunt API: IP bo'yicha

// clientDisplayName — sessiya ro'yxatida ilova nomi.
var clientDisplayName = map[string]string{
	identity.SSOClientID: "OnDex ID (brauzer)",
	"merchant-desktop":   "OnDex Merchant (Windows)",
	"ondex-pro":          "OnDexPro",
	"ondex-go":           "OnDexGO",
}

func (h *HTTP) clientName(id string) string {
	if n, ok := clientDisplayName[id]; ok {
		return n
	}
	if h.OIDC != nil {
		if c, ok := h.OIDC.Client(id); ok && c.Name != "" {
			return c.Name
		}
	}
	return id
}

// accountSession — SSO cookie'dagi sessiya. Yo'q/yaroqsiz — nil.
func (h *HTTP) accountSession(r *http.Request) *identity.Session {
	c, err := r.Cookie(ssoCookieName)
	if err != nil {
		return nil
	}
	sso, err := h.OIDC.SSOSession(r.Context(), c.Value)
	if err != nil {
		return nil
	}
	return sso
}

// sameOriginWrite — CSRF: maxsus sarlavha + shu saytning Origin'i.
func (h *HTTP) sameOriginWrite(r *http.Request) bool {
	if r.Header.Get("X-OnDex-Account") != "1" {
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	iss, err := url.Parse(h.OIDC.IssuerURL())
	if err != nil {
		return false
	}
	return origin == iss.Scheme+"://"+iss.Host
}

type accountSessionView struct {
	ID         string    `json:"id"`
	App        string    `json:"app"`
	Device     string    `json:"device"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	Current    bool      `json:"current"`
}

func (h *HTTP) RegisterAccountRoutes(mux *http.ServeMux) {
	page := mustEmbed("assets/oidc_account.html")
	js := mustEmbed("assets/oidc_account.js")

	mux.HandleFunc("GET /v2/oauth/account", func(w http.ResponseWriter, r *http.Request) {
		if !h.oidcReady(w) {
			return
		}
		httpx.NoStore(w)
		if h.accountSession(r) == nil {
			http.Redirect(w, r, "/v2/oauth/login?account=1", http.StatusFound)
			return
		}
		w.Header().Set("Content-Security-Policy", oidcPageCSP)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("GET /v2/oauth/assets/account.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(js)
	})

	// guard — har bir akkaunt API'si: OIDC yoqilgan, limit, sessiya, (yozuvda) CSRF.
	guard := func(write bool, next func(w http.ResponseWriter, r *http.Request, sso *identity.Session)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !h.oidcReady(w) || h.MerchantAuth == nil {
				httpx.Unavailable(w, "akkaunt xizmati yoqilmagan")
				return
			}
			if httpx.RateLimited(w, accountLimiter, httpx.ClientIP(r)) {
				return
			}
			httpx.NoStore(w)
			if write && !h.sameOriginWrite(r) {
				httpx.Error(w, http.StatusForbidden, errors.New("so'rov manbasi tasdiqlanmadi"))
				return
			}
			sso := h.accountSession(r)
			if sso == nil {
				clearSSOCookie(w)
				httpx.Error(w, http.StatusUnauthorized, errors.New("sessiya tugagan — qaytadan kiring"))
				return
			}
			next(w, r, sso)
		}
	}

	mux.HandleFunc("GET /v2/oauth/account/api/me", guard(false, func(w http.ResponseWriter, r *http.Request, sso *identity.Session) {
		me, err := h.MerchantAuth.Me(r.Context(), sso.UserID)
		if err != nil {
			httpx.Error(w, http.StatusUnauthorized, ErrSessionGone)
			return
		}
		u, err := h.UserRepo.GetByID(r.Context(), sso.UserID)
		if err != nil {
			httpx.Error(w, http.StatusUnauthorized, ErrSessionGone)
			return
		}
		totp, err := h.MerchantAuth.HasTOTP(r.Context(), sso.UserID)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		list, err := h.Identity.ListSessions(r.Context(), sso.UserID)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		sessions := []accountSessionView{}
		apps := map[string]bool{}
		for _, x := range list {
			if x.RevokedAt != nil {
				continue
			}
			sessions = append(sessions, accountSessionView{ID: x.ID, App: h.clientName(x.ClientID), Device: x.DeviceName,
				CreatedAt: x.CreatedAt, LastUsedAt: x.LastUsedAt, Current: x.ID == sso.ID || x.ParentID == sso.ID})
			if x.ClientID != identity.SSOClientID {
				apps[h.clientName(x.ClientID)] = true
			}
		}
		sort.Slice(sessions, func(i, j int) bool { return sessions[i].LastUsedAt.After(sessions[j].LastUsedAt) })
		connected := make([]string, 0, len(apps))
		for a := range apps {
			connected = append(connected, a)
		}
		sort.Strings(connected)
		pwdLogin, err := h.MerchantAuth.PasswordLoginEnabled(r.Context(), sso.UserID)
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		out := map[string]any{
			"user": me.User, "businesses": me.Businesses, "totp_enabled": totp,
			"password_set": u.PasswordHash != "", "password_login": pwdLogin && u.PasswordHash != "",
			"sessions": sessions, "connected_apps": connected,
			"passkeys_enabled": h.MerchantAuth.PasskeysEnabled(),
		}
		if h.Avatars != nil {
			if pic, err := h.Avatars.Get(r.Context(), u.ID); err == nil && pic != "" {
				out["picture"] = pic
			}
		}
		httpx.WriteJSON(w, http.StatusOK, out)
	}))

	mux.HandleFunc("POST /v2/oauth/account/api/sessions/revoke", guard(true, func(w http.ResponseWriter, r *http.Request, sso *identity.Session) {
		var body struct {
			ID string `json:"id"`
		}
		if !httpx.DecodeJSON(w, r, &body) {
			return
		}
		if body.ID == "" || len(body.ID) > 128 {
			httpx.Error(w, http.StatusBadRequest, errors.New("sessiya ko'rsatilmagan"))
			return
		}
		if err := h.Identity.RevokeOwn(r.Context(), sso.UserID, body.ID); err != nil {
			if errors.Is(err, identity.ErrNotFound) {
				httpx.Error(w, http.StatusNotFound, err)
				return
			}
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		ended := body.ID == sso.ID
		if ended {
			clearSSOCookie(w)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]bool{"signed_out": ended})
	}))

	mux.HandleFunc("POST /v2/oauth/account/api/logout", guard(true, func(w http.ResponseWriter, r *http.Request, sso *identity.Session) {
		_ = h.OIDC.EndSSO(r.Context(), sso, "logout")
		clearSSOCookie(w)
		httpx.WriteJSON(w, http.StatusOK, map[string]bool{"signed_out": true})
	}))

	mux.HandleFunc("POST /v2/oauth/account/api/logout-all", guard(true, func(w http.ResponseWriter, r *http.Request, sso *identity.Session) {
		n, err := h.Identity.RevokeAllForUser(r.Context(), sso.UserID, "logout_all")
		if err != nil {
			httpx.Error(w, http.StatusInternalServerError, err)
			return
		}
		clearSSOCookie(w)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"signed_out": true, "sessions": n})
	}))

	// Passkey (AUD-4): ro'yxat; ulash (Authenticator kodi bilan, 2 qadam);
	// o'chirish (kod bilan). Step-up xatolari 400 (401 sahifani chiqarib yuboradi).
	respondAccountPasskey := func(w http.ResponseWriter, err error) {
		switch {
		case errors.Is(err, identity.ErrStepUpRequired):
			httpx.Error(w, http.StatusBadRequest, err)
		case errors.Is(err, identity.ErrMFAInvalid):
			httpx.Error(w, http.StatusBadRequest, errors.New("Authenticator kodi noto'g'ri"))
		default:
			respondPasskeyError(w, err)
		}
	}
	mux.HandleFunc("GET /v2/oauth/account/api/passkeys", guard(false, func(w http.ResponseWriter, r *http.Request, sso *identity.Session) {
		list, err := h.MerchantAuth.ListPasskeys(r.Context(), sso.UserID)
		if err != nil {
			respondAccountPasskey(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"passkeys": list})
	}))
	mux.HandleFunc("POST /v2/oauth/account/api/passkeys/options", guard(true, func(w http.ResponseWriter, r *http.Request, sso *identity.Session) {
		var body struct {
			Code string `json:"code"`
		}
		if !httpx.DecodeJSON(w, r, &body) {
			return
		}
		if len(body.Code) > 32 {
			httpx.Error(w, http.StatusBadRequest, errors.New("maydon juda uzun"))
			return
		}
		opts, state, err := h.MerchantAuth.PasskeyRegisterOptions(r.Context(), sso.UserID, body.Code, merchantMeta(r, ""))
		if err != nil {
			respondAccountPasskey(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"public_key": opts.Response, "state": state})
	}))
	mux.HandleFunc("POST /v2/oauth/account/api/passkeys", guard(true, func(w http.ResponseWriter, r *http.Request, sso *identity.Session) {
		var body struct {
			State      string          `json:"state"`
			Credential json.RawMessage `json:"credential"`
			Name       string          `json:"name"`
		}
		if !httpx.DecodeJSON(w, r, &body) {
			return
		}
		if len(body.State) > 16<<10 || len(body.Name) > 256 || len(body.Credential) == 0 {
			httpx.Error(w, http.StatusBadRequest, identity.ErrPasskeyState)
			return
		}
		v, err := h.MerchantAuth.PasskeyRegister(r.Context(), sso.UserID, body.State, body.Credential, body.Name, merchantMeta(r, ""))
		if err != nil {
			respondAccountPasskey(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusCreated, v)
	}))
	mux.HandleFunc("POST /v2/oauth/account/api/passkeys/delete", guard(true, func(w http.ResponseWriter, r *http.Request, sso *identity.Session) {
		var body struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		}
		if !httpx.DecodeJSON(w, r, &body) {
			return
		}
		if body.ID == "" || len(body.ID) > 1400 || len(body.Code) > 32 {
			httpx.Error(w, http.StatusBadRequest, errors.New("passkey ko'rsatilmagan"))
			return
		}
		if err := h.MerchantAuth.DeletePasskey(r.Context(), sso.UserID, body.ID, body.Code, merchantMeta(r, "")); err != nil {
			respondAccountPasskey(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]bool{"deleted": true})
	}))

	// Parol bilan kirish — IXTIYORIY (Plane 317): yoqish/o'chirish Authenticator
	// kodi bilan; parol hali yo'q bo'lsa yoqishda yangi parol o'rnatiladi.
	mux.HandleFunc("POST /v2/oauth/account/api/password-login", guard(true, func(w http.ResponseWriter, r *http.Request, sso *identity.Session) {
		var body struct {
			Enabled  bool   `json:"enabled"`
			Code     string `json:"code"`
			Password string `json:"password"`
			Confirm  string `json:"password_confirm"`
		}
		if !httpx.DecodeJSON(w, r, &body) {
			return
		}
		if len(body.Code) > 32 || len(body.Password) > users.MaxPasswordLength || len(body.Confirm) > users.MaxPasswordLength {
			httpx.Error(w, http.StatusBadRequest, errors.New("maydon juda uzun"))
			return
		}
		err := h.MerchantAuth.SetPasswordLogin(r.Context(), sso.UserID, body.Enabled, body.Code, body.Password, body.Confirm,
			merchantMeta(r, ""))
		switch {
		case err == nil:
			httpx.WriteJSON(w, http.StatusOK, map[string]bool{"password_login": body.Enabled})
		case errors.Is(err, identity.ErrStepUpRequired), errors.Is(err, identity.ErrPasswordNeeded),
			errors.Is(err, identity.ErrPasskeyNeedsTOTP):
			httpx.Error(w, http.StatusBadRequest, err)
		case errors.Is(err, identity.ErrMFAInvalid):
			// 401 EMAS: sahifa 401 ni "sessiya tugadi" deb kirishga qaytaradi.
			httpx.Error(w, http.StatusBadRequest, errors.New("Authenticator kodi noto'g'ri"))
		case users.IsUserFacing(err):
			httpx.Error(w, http.StatusBadRequest, err) // zaif parol, mos kelmaydi
		default:
			respondMerchantAuthError(w, err)
		}
	}))

	mux.HandleFunc("POST /v2/oauth/account/api/password", guard(true, func(w http.ResponseWriter, r *http.Request, sso *identity.Session) {
		var body struct {
			Current  string `json:"current_password"`
			Password string `json:"password"`
			Confirm  string `json:"password_confirm"`
			Code     string `json:"code"`
		}
		if !httpx.DecodeJSON(w, r, &body) {
			return
		}
		if len(body.Current) > users.MaxPasswordLength || len(body.Password) > users.MaxPasswordLength ||
			len(body.Confirm) > users.MaxPasswordLength || len(body.Code) > 32 {
			httpx.Error(w, http.StatusBadRequest, errors.New("maydon juda uzun"))
			return
		}
		err := h.MerchantAuth.ChangePassword(r.Context(), sso.UserID, body.Current, body.Password, body.Confirm,
			body.Code, merchantMeta(r, ""))
		switch {
		case err == nil:
			clearSSOCookie(w) // barcha sessiyalar yopildi
			httpx.WriteJSON(w, http.StatusOK, map[string]bool{"signed_out": true})
		case errors.Is(err, identity.ErrStepUpRequired):
			httpx.Error(w, http.StatusBadRequest, err)
		case errors.Is(err, identity.ErrMFAInvalid):
			// 401 EMAS: sahifa 401 ni "sessiya tugadi" deb kirishga qaytaradi.
			httpx.Error(w, http.StatusBadRequest, errors.New("Authenticator kodi noto'g'ri"))
		case errors.Is(err, users.ErrCurrentPasswordWrong), errors.Is(err, users.ErrInvalidCredentials):
			httpx.Error(w, http.StatusBadRequest, errors.New("joriy parol noto'g'ri"))
		case users.IsUserFacing(err):
			httpx.Error(w, http.StatusBadRequest, err) // zaif parol, mos kelmaydi
		default:
			respondMerchantAuthError(w, err)
		}
	}))
}

var ErrSessionGone = errors.New("sessiya tugagan — qaytadan kiring")
