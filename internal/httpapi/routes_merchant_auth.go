package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/modules/identity"
	"chustapp/internal/modules/identity/passkey"
	"chustapp/internal/modules/identity/users"
)

// Merchant realmiga kirish (A3b, docs/architecture/AUTH-PHASE-A.md 5, 7-bo'limlar).
//
// ┌─ OQIM ────────────────────────────────────────────────────────────────┐
//   Kod yetkazish: POST /auth/telegram/start yoki /auth/request-code (mavjud)
//
//   POST /v2/auth/merchant/password   {phone, password, client_id, device_name}
//   POST /v2/auth/merchant/otp/verify {phone, code, client_id, device_name}
//        -> {access_token, refresh_token, ...}        (xodim)
//        -> {mfa_required, mfa_token, method, ...}    (egasi)
//
//   method = "otp" | "password" -> POST /v2/auth/mfa/factor        {mfa_token, code | password}
//   method = "totp_enroll"      -> POST /v2/auth/mfa/totp/enroll   {mfa_token} -> {secret, otpauth_uri}
//                                  POST /v2/auth/mfa/totp/confirm  {mfa_token, code}
//                                       -> sessiya + recovery_codes (BIR MARTA ko'rsatiladi)
//   method = "totp"             -> POST /v2/auth/mfa/verify        {mfa_token, code}
//                                  (code — TOTP yoki tiklash kodi)
// └───────────────────────────────────────────────────────────────────────┘
//
// Javoblar keshlanmaydi (`no-store`). Akkaunt mavjudligi hech qaysi
// javobdan bilinmaydi: mijoz, xodim parol bilan, yo'q akkaunt — bir xil 401.

// merchantAuthReady — merchant kirishi ulanganmi (identity + authz + mfa + shifr kaliti).
func (s *Server) merchantAuthReady(w http.ResponseWriter) bool {
	if s.MerchantAuth == nil {
		httpx.Unavailable(w, "biznes kabinetiga yangi kirish hali yoqilmagan")
		return false
	}
	return true
}

// respondMerchantAuthError — identity xatolari avval (ular users.IsUserFacing
// ro'yxatida yo'q va aks holda 500 bo'lib ketardi), qolgani `respondAuthError`.
func respondMerchantAuthError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, identity.ErrMFAInvalid), errors.Is(err, identity.ErrMFATokenInvalid):
		httpx.Error(w, http.StatusUnauthorized, err)
	case errors.Is(err, identity.ErrMFATooMany):
		httpx.TooManyRequests(w, mfaRetryAfter)
	case errors.Is(err, identity.ErrAppNotAllowed), errors.Is(err, identity.ErrRealmMismatch),
		errors.Is(err, identity.ErrPasswordLoginDisabled):
		httpx.Error(w, http.StatusForbidden, err)
	case errors.Is(err, identity.ErrUnknownClient):
		httpx.Error(w, http.StatusBadRequest, err)
	default:
		respondAuthError(w, err, http.StatusUnauthorized)
	}
}

func writeOutcome(w http.ResponseWriter, out *identity.Outcome) {
	httpx.NoStore(w)
	if out.Tokens != nil {
		httpx.WriteJSON(w, http.StatusOK, out.Tokens)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"mfa_required": true, "mfa_token": out.MFA.Token, "method": out.MFA.Method, "expires_at": out.MFA.ExpiresAt,
		"passkey": out.MFA.Passkey,
	})
}

// respondPasskeyError — passkey xatolari (qolgani respondMerchantAuthError).
func respondPasskeyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, identity.ErrPasskeyDisabled):
		httpx.Error(w, http.StatusServiceUnavailable, err)
	case errors.Is(err, identity.ErrPasskeyState), errors.Is(err, identity.ErrPasskeyNone),
		errors.Is(err, identity.ErrStepUpRequired), errors.Is(err, identity.ErrPhoneStepUpRequired),
		errors.Is(err, identity.ErrPasskeyNeedsTOTP), errors.Is(err, passkey.ErrTooMany), errors.Is(err, passkey.ErrExists):
		httpx.Error(w, http.StatusBadRequest, err)
	case errors.Is(err, passkey.ErrNotFound):
		httpx.Error(w, http.StatusNotFound, err)
	default:
		respondMerchantAuthError(w, err)
	}
}

// respondMePasskey — ilova ichidagi passkey boshqaruvi: noto'g'ri kod 400
// (401 EMAS — ilova 401 ni "sessiya tugadi" deb foydalanuvchini chiqaradi).
func respondMePasskey(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, identity.ErrMFAInvalid):
		httpx.Error(w, http.StatusBadRequest, errors.New("kod noto'g'ri"))
	case errors.Is(err, identity.ErrPasskeyNeedsTOTP):
		httpx.Error(w, http.StatusBadRequest, err)
	case errors.Is(err, users.ErrInvalidCredentials):
		httpx.Error(w, http.StatusForbidden, errors.New("bu akkauntda passkey qo'shib bo'lmaydi"))
	default:
		respondPasskeyError(w, err)
	}
}

// mfaIPAllowed — admin (admin-web) kirishining KEYINGI bosqichlari ham
// ADMIN_ALLOWED_CIDRS bilan cheklanadi (birinchi bosqich kabi): ruxsatsiz
// tarmoqdan admin paroli/TOTP'ini terib bo'lmaydi.
func (s *Server) mfaIPAllowed(w http.ResponseWriter, r *http.Request, mfaToken string) bool {
	if identity.IsAdminClient(s.MerchantAuth.MFATokenClient(mfaToken)) && !s.adminIPAllowed(r) {
		httpx.Error(w, http.StatusForbidden, errAdminIPDenied)
		return false
	}
	return true
}

func merchantMeta(r *http.Request, device string) identity.Meta {
	return identity.Meta{IP: httpx.ClientIP(r), UserAgent: r.UserAgent(), DeviceName: device}
}

// mfaIPLimiter — ikkinchi bosqich endpointlari (akkaunt bo'yicha blok
// `identity.MerchantAuth` ichida). Kod kiritish limiteridan alohida.
var mfaIPLimiter = ratelimit.New(0.2, 30).Shared("mfaIPLimiter")

// passkeyIPLimiter — passkey endpointlari (alohida oila: TOTP kiritish
// limitini sarflamaydi). Akkaunt bo'yicha xato hisobi — TOTP bilan umumiy.
var passkeyIPLimiter = ratelimit.New(0.2, 30).Shared("passkeyIPLimiter")

// maxSecretLen — mfa_token uchun yuqori chegara.
const maxSecretLen = 1024

// mfaRetryAfter — akkaunt bo'yicha MFA bloki (`identity.MerchantAuth`: 15
// daqiqada 5 ta xato -> 15 daqiqa).
const mfaRetryAfter = 15 * time.Minute

func (s *Server) registerMerchantAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v2/auth/merchant/password", func(w http.ResponseWriter, r *http.Request) {
		if !s.merchantAuthReady(w) || httpx.RateLimited(w, loginIPLimiter, httpx.ClientIP(r)) {
			return
		}
		var req struct {
			Phone      string `json:"phone"`
			Password   string `json:"password"`
			ClientID   string `json:"client_id"`
			DeviceName string `json:"device_name"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		if len(req.Phone) > users.MaxEmailLength || len(req.Password) > users.MaxPasswordLength {
			httpx.Error(w, http.StatusUnauthorized, users.ErrInvalidCredentials)
			return
		}
		if httpx.RateLimited(w, loginAccountLimiter, loginKey(req.Phone)) {
			return
		}
		out, err := s.MerchantAuth.LoginPassword(r.Context(), req.Phone, req.Password, req.ClientID,
			merchantMeta(r, req.DeviceName))
		if err != nil {
			respondMerchantAuthError(w, err)
			return
		}
		writeOutcome(w, out)
	})

	mux.HandleFunc("POST /v2/auth/merchant/otp/verify", func(w http.ResponseWriter, r *http.Request) {
		if !s.merchantAuthReady(w) || httpx.RateLimited(w, verifyIPLimiter, httpx.ClientIP(r)) {
			return
		}
		var req struct {
			Phone      string `json:"phone"`
			Code       string `json:"code"`
			ClientID   string `json:"client_id"`
			DeviceName string `json:"device_name"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		out, err := s.MerchantAuth.LoginCode(r.Context(), req.Phone, req.Code, req.ClientID, merchantMeta(r, req.DeviceName))
		if err != nil {
			respondMerchantAuthError(w, err)
			return
		}
		writeOutcome(w, out)
	})

	// Admin (platform realmi, A6): kod -> parol -> TOTP (har kirishda).
	// Keyingi bosqichlar umumiy /v2/auth/mfa/* orqali (mfa_token ichida
	// klient = admin-web, realm akkauntdan).
	mux.HandleFunc("POST /v2/auth/admin/otp/verify", func(w http.ResponseWriter, r *http.Request) {
		if !s.merchantAuthReady(w) || httpx.RateLimited(w, verifyIPLimiter, httpx.ClientIP(r)) {
			return
		}
		if !s.adminIPAllowed(r) {
			httpx.Error(w, http.StatusForbidden, errAdminIPDenied)
			return
		}
		var req struct {
			Phone      string `json:"phone"`
			Code       string `json:"code"`
			DeviceName string `json:"device_name"`
			// ClientID — admin-web (Windows) yoki admin-panel-web (web BFF majburlaydi).
			ClientID string `json:"client_id"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		out, err := s.MerchantAuth.AdminLoginCode(r.Context(), req.Phone, req.Code, req.ClientID, merchantMeta(r, req.DeviceName))
		if err != nil {
			respondMerchantAuthError(w, err)
			return
		}
		writeOutcome(w, out)
	})

	// Ikkinchi bosqich endpointlari: IP bo'yicha cheklov + akkaunt bo'yicha
	// cheklov (`MerchantAuth` ichida, mfa_token egasi bo'yicha).
	type mfaReq struct {
		MFAToken   string `json:"mfa_token"`
		Code       string `json:"code"`
		Password   string `json:"password"`
		DeviceName string `json:"device_name"`
	}
	decodeMFA := func(w http.ResponseWriter, r *http.Request) (*mfaReq, bool) {
		if !s.merchantAuthReady(w) || httpx.RateLimited(w, mfaIPLimiter, httpx.ClientIP(r)) {
			return nil, false
		}
		var req mfaReq
		if !httpx.DecodeJSON(w, r, &req) {
			return nil, false
		}
		if len(req.MFAToken) > maxSecretLen || len(req.Code) > 64 || len(req.Password) > users.MaxPasswordLength {
			httpx.Error(w, http.StatusUnauthorized, identity.ErrMFATokenInvalid)
			return nil, false
		}
		if !s.mfaIPAllowed(w, r, req.MFAToken) {
			return nil, false
		}
		return &req, true
	}

	mux.HandleFunc("POST /v2/auth/mfa/factor", func(w http.ResponseWriter, r *http.Request) {
		req, ok := decodeMFA(w, r)
		if !ok {
			return
		}
		secret := req.Code
		if req.Password != "" {
			secret = req.Password
		}
		out, err := s.MerchantAuth.AddFactor(r.Context(), req.MFAToken, secret, merchantMeta(r, req.DeviceName))
		if err != nil {
			respondMerchantAuthError(w, err)
			return
		}
		writeOutcome(w, out)
	})

	// password_set — parolsiz egasi kod bilan kirgach parolni O'RNATADI
	// (keyin TOTP ulash). Faqat amr=otp va parol hali yo'q akkauntda.
	mux.HandleFunc("POST /v2/auth/mfa/password", func(w http.ResponseWriter, r *http.Request) {
		if !s.merchantAuthReady(w) || httpx.RateLimited(w, mfaIPLimiter, httpx.ClientIP(r)) {
			return
		}
		var req struct {
			MFAToken        string `json:"mfa_token"`
			Password        string `json:"password"`
			PasswordConfirm string `json:"password_confirm"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		if len(req.MFAToken) > maxSecretLen || len(req.Password) > users.MaxPasswordLength ||
			len(req.PasswordConfirm) > users.MaxPasswordLength {
			httpx.Error(w, http.StatusUnauthorized, identity.ErrMFATokenInvalid)
			return
		}
		if !s.mfaIPAllowed(w, r, req.MFAToken) {
			return
		}
		out, err := s.MerchantAuth.SetInitialPassword(r.Context(), req.MFAToken, req.Password, req.PasswordConfirm,
			merchantMeta(r, ""))
		if err != nil {
			if users.IsUserFacing(err) {
				httpx.Error(w, http.StatusBadRequest, err) // zaif parol, mos kelmaydi
				return
			}
			respondMerchantAuthError(w, err)
			return
		}
		writeOutcome(w, out)
	})

	mux.HandleFunc("POST /v2/auth/mfa/verify", func(w http.ResponseWriter, r *http.Request) {
		req, ok := decodeMFA(w, r)
		if !ok {
			return
		}
		tok, err := s.MerchantAuth.VerifyMFA(r.Context(), req.MFAToken, req.Code, merchantMeta(r, req.DeviceName))
		if err != nil {
			respondMerchantAuthError(w, err)
			return
		}
		httpx.NoStore(w)
		httpx.WriteJSON(w, http.StatusOK, tok)
	})

	// Passkey (AUD-4) — method=totp bosqichida muqobil: avval so'rov
	// parametrlari (navigator.credentials.get), keyin imzolangan javob.
	// Faqat kirish sahifasi manzilida (origin) ishlaydi — fishing domenida
	// yaratilgan imzo rad etiladi.
	mux.HandleFunc("POST /v2/auth/mfa/passkey/options", func(w http.ResponseWriter, r *http.Request) {
		if !s.merchantAuthReady(w) || httpx.RateLimited(w, passkeyIPLimiter, httpx.ClientIP(r)) {
			return
		}
		var req struct {
			MFAToken string `json:"mfa_token"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		if len(req.MFAToken) > maxSecretLen {
			httpx.Error(w, http.StatusUnauthorized, identity.ErrMFATokenInvalid)
			return
		}
		if !s.mfaIPAllowed(w, r, req.MFAToken) {
			return
		}
		opts, state, err := s.MerchantAuth.PasskeyLoginOptions(r.Context(), req.MFAToken)
		if err != nil {
			respondPasskeyError(w, err)
			return
		}
		httpx.NoStore(w)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"public_key": opts.Response, "state": state})
	})

	mux.HandleFunc("POST /v2/auth/mfa/passkey", func(w http.ResponseWriter, r *http.Request) {
		if !s.merchantAuthReady(w) || httpx.RateLimited(w, passkeyIPLimiter, httpx.ClientIP(r)) {
			return
		}
		var req struct {
			MFAToken   string          `json:"mfa_token"`
			State      string          `json:"state"`
			Credential json.RawMessage `json:"credential"`
			DeviceName string          `json:"device_name"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		if len(req.MFAToken) > maxSecretLen || len(req.State) > 16<<10 || len(req.Credential) == 0 {
			httpx.Error(w, http.StatusUnauthorized, identity.ErrMFATokenInvalid)
			return
		}
		if !s.mfaIPAllowed(w, r, req.MFAToken) {
			return
		}
		tok, err := s.MerchantAuth.VerifyPasskey(r.Context(), req.MFAToken, req.State, req.Credential,
			merchantMeta(r, req.DeviceName))
		if err != nil {
			respondPasskeyError(w, err)
			return
		}
		httpx.NoStore(w)
		httpx.WriteJSON(w, http.StatusOK, tok)
	})

	// PK-1/PK-2: ilova ICHIDAN passkey boshqarish (Windows, Android, iOS) —
	// markaziy sessiya tokeni (Bearer) bilan, barcha realmlar. Qo'shish va
	// o'chirish egalikni HOZIR isbotlash bilan (TOTP yoki Telegram kodi).
	// Admin: IP ro'yxati + kuchli ikkinchi omil bilan ochilgan sessiya.
	me := func(next func(w http.ResponseWriter, r *http.Request, c *identity.AccessClaims)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !s.merchantAuthReady(w) || httpx.RateLimited(w, passkeyIPLimiter, httpx.ClientIP(r)) {
				return
			}
			s.authV2([]users.Realm{users.RealmMerchant, users.RealmCustomer, users.RealmPlatform},
				func(w http.ResponseWriter, r *http.Request) {
					c := claimsV2From(r)
					if c.Realm == users.RealmPlatform && (!s.adminIPAllowed(r) || !identity.StrongAMR(c.AMR)) {
						httpx.Error(w, http.StatusForbidden, errAdminIPDenied)
						return
					}
					httpx.NoStore(w)
					next(w, r, c)
				})(w, r)
		}
	}
	mux.HandleFunc("GET /v2/me/passkeys", me(func(w http.ResponseWriter, r *http.Request, c *identity.AccessClaims) {
		list, err := s.MerchantAuth.ListPasskeys(r.Context(), c.Subject)
		if err != nil {
			respondPasskeyError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"passkeys": list, "rp_id": s.MerchantAuth.PasskeyRPID()})
	}))
	mux.HandleFunc("POST /v2/me/passkeys/options", me(func(w http.ResponseWriter, r *http.Request, c *identity.AccessClaims) {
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
		opts, state, err := s.MerchantAuth.PasskeyRegisterOptions(r.Context(), c.Subject, body.Code, merchantMeta(r, ""))
		if err != nil {
			respondMePasskey(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"public_key": opts.Response, "state": state})
	}))
	mux.HandleFunc("POST /v2/me/passkeys", me(func(w http.ResponseWriter, r *http.Request, c *identity.AccessClaims) {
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
		v, err := s.MerchantAuth.PasskeyRegister(r.Context(), c.Subject, body.State, body.Credential, body.Name, merchantMeta(r, ""))
		if err != nil {
			respondMePasskey(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusCreated, v)
	}))
	mux.HandleFunc("POST /v2/me/passkeys/delete", me(func(w http.ResponseWriter, r *http.Request, c *identity.AccessClaims) {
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
		if err := s.MerchantAuth.DeletePasskey(r.Context(), c.Subject, body.ID, body.Code, merchantMeta(r, "")); err != nil {
			respondMePasskey(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]bool{"deleted": true})
	}))

	// PK-1: native ilovalarni RP domeniga bog'lash. ondex.uz (Next.js)
	// bularni shu yerdan uzatadi. Sozlanmagan bo'lsa 404 (bo'sh ro'yxat
	// "hech qaysi ilova" degani — bu ham to'g'ri, lekin 404 aniqroq).
	wellKnown := func(get func() ([]byte, bool)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if s.MerchantAuth == nil {
				http.NotFound(w, r)
				return
			}
			b, ok := get()
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write(b)
		}
	}
	mux.HandleFunc("GET /.well-known/assetlinks.json", wellKnown(func() ([]byte, bool) { return s.MerchantAuth.PasskeyAssetLinks() }))
	mux.HandleFunc("GET /.well-known/apple-app-site-association", wellKnown(func() ([]byte, bool) { return s.MerchantAuth.PasskeyAppleAssociation() }))

	// Parolsiz kirish (Plane 317): passkey — BIRINCHI va yagona bosqich.
	// allowCredentials bo'sh (brauzer qurilmadagi kalitni o'zi taklif qiladi),
	// ya'ni telefon raqami so'ralmaydi va akkaunt mavjudligi oshkor bo'lmaydi.
	mux.HandleFunc("POST /v2/auth/passkey/options", func(w http.ResponseWriter, r *http.Request) {
		if !s.merchantAuthReady(w) || httpx.RateLimited(w, passkeyIPLimiter, httpx.ClientIP(r)) {
			return
		}
		var req struct {
			ClientID string `json:"client_id"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		// PK-2: admin passkey kirishi ham ADMIN_ALLOWED_CIDRS bilan cheklangan.
		if identity.IsAdminClient(req.ClientID) && !s.adminIPAllowed(r) {
			httpx.Error(w, http.StatusForbidden, errAdminIPDenied)
			return
		}
		opts, state, err := s.MerchantAuth.PasskeyDiscoverOptions(r.Context(), req.ClientID)
		if err != nil {
			respondPasskeyError(w, err)
			return
		}
		httpx.NoStore(w)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"public_key": opts.Response, "state": state})
	})

	mux.HandleFunc("POST /v2/auth/passkey/login", func(w http.ResponseWriter, r *http.Request) {
		if !s.merchantAuthReady(w) || httpx.RateLimited(w, passkeyIPLimiter, httpx.ClientIP(r)) {
			return
		}
		var req struct {
			ClientID   string          `json:"client_id"`
			State      string          `json:"state"`
			Credential json.RawMessage `json:"credential"`
			DeviceName string          `json:"device_name"`
		}
		if !httpx.DecodeJSON(w, r, &req) {
			return
		}
		if len(req.State) > 16<<10 || len(req.Credential) == 0 {
			httpx.Error(w, http.StatusBadRequest, identity.ErrPasskeyState)
			return
		}
		if identity.IsAdminClient(req.ClientID) && !s.adminIPAllowed(r) {
			httpx.Error(w, http.StatusForbidden, errAdminIPDenied)
			return
		}
		out, err := s.MerchantAuth.PasskeyDiscoverLogin(r.Context(), req.ClientID, req.State, req.Credential,
			merchantMeta(r, req.DeviceName))
		if err != nil {
			respondPasskeyError(w, err)
			return
		}
		writeOutcome(w, out)
	})

	mux.HandleFunc("POST /v2/auth/mfa/totp/enroll", func(w http.ResponseWriter, r *http.Request) {
		req, ok := decodeMFA(w, r)
		if !ok {
			return
		}
		en, err := s.MerchantAuth.EnrollStart(r.Context(), req.MFAToken)
		if err != nil {
			respondMerchantAuthError(w, err)
			return
		}
		httpx.NoStore(w)
		// qr_png — QR rasm serverda chiziladi (data: URI): kalit uchinchi
		// tomon QR xizmatiga ketmaydi; web kirish sahifasi shuni ko'rsatadi.
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"secret": en.Secret, "otpauth_uri": en.URI, "qr_png": qrDataURI(en.URI)})
	})

	mux.HandleFunc("POST /v2/auth/mfa/totp/confirm", func(w http.ResponseWriter, r *http.Request) {
		req, ok := decodeMFA(w, r)
		if !ok {
			return
		}
		tok, codes, err := s.MerchantAuth.EnrollConfirm(r.Context(), req.MFAToken, req.Code, merchantMeta(r, req.DeviceName))
		if err != nil {
			respondMerchantAuthError(w, err)
			return
		}
		httpx.NoStore(w)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"tokens": tok, "recovery_codes": codes})
	})
}
