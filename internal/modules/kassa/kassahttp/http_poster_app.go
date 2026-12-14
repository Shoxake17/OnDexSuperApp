package kassahttp

import (
	"errors"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/identity"
	"chustapp/internal/modules/kassa"
)

// ┌─ POSTER ILOVASI: OAUTH VA WEBHOOK (ONDEXECOSY-684) ──────────────────┐
// /oauth/start  - restoran (panel): muhrlangan holat bilan "go" havolasi.
// /oauth/go     - ochiq: holatni cookie'ga qo'yib Poster'ga yo'naltiradi
//                 (Poster state'ni qaytarmasa ham callback restoranni biladi).
// /oauth/callback - ochiq: code -> token, natija sahifasi (skriptsiz, CSP).
// /webhook      - ochiq: Poster voqealari; imzo ilova siri bilan.
// Ochiq marshrutlarda himoya - muhrlangan holat (AES-GCM, 10 daq) va imzo.
// └──────────────────────────────────────────────────────────────────────┘

const oauthCookie = "ondex_poster_oauth"

// maxWebhookBody — Poster voqeasi kichik (bir necha yuz bayt).
const maxWebhookBody = 64 << 10

func (h *HTTP) registerApp(mux *http.ServeMux) {
	mux.HandleFunc("POST /v2/kassa/poster/oauth/start", h.Auth([]identity.Role{identity.RoleRestaurant}, func(w http.ResponseWriter, r *http.Request) {
		rid, biz, ok := h.gate(w, r)
		if !ok {
			return
		}
		state, err := h.Svc.OAuthStart(rid, biz)
		if err != nil {
			writeAppErr(w, err)
			return
		}
		base := strings.TrimRight(h.PublicURL, "/")
		httpx.WriteJSON(w, http.StatusOK, map[string]string{
			"url": base + "/v2/kassa/poster/oauth/go?s=" + url.QueryEscape(state),
		})
	}))

	mux.HandleFunc("GET /v2/kassa/poster/oauth/go", func(w http.ResponseWriter, r *http.Request) {
		if h.Svc == nil || !h.Svc.AppConfigured() {
			http.NotFound(w, r)
			return
		}
		state := r.URL.Query().Get("s")
		if err := h.Svc.OAuthCheck(state); err != nil {
			oauthPage(w, http.StatusBadRequest, "Havola eskirgan", err.Error())
			return
		}
		http.SetCookie(w, &http.Cookie{Name: oauthCookie, Value: state, Path: "/v2/kassa/poster/oauth",
			MaxAge: int(kassa.OAuthStateTTL.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		// Manzil server sozlamasidan (Poster ruxsat sahifasi), foydalanuvchidan emas.
		http.Redirect(w, r, h.Svc.OAuthAuthorizeURL(state), http.StatusFound) //nolint:gosec // G710: manzil o'zgarmas joinposter.com
	})

	mux.HandleFunc("GET /v2/kassa/poster/oauth/callback", func(w http.ResponseWriter, r *http.Request) {
		if h.Svc == nil || !h.Svc.AppConfigured() {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		state := q.Get("state")
		if c, err := r.Cookie(oauthCookie); err == nil && c.Value != "" {
			state = c.Value // cookie ustun: state'ni Poster qaytarmasligi mumkin
		}
		http.SetCookie(w, &http.Cookie{Name: oauthCookie, Value: "", Path: "/v2/kassa/poster/oauth", MaxAge: -1,
			HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		c, err := h.Svc.OAuthComplete(r.Context(), state, q.Get("account"), q.Get("code"))
		if err != nil {
			slog.Warn("kassa: Poster OAuth yakunlanmadi", "err", err)
			oauthPage(w, http.StatusBadRequest, "Poster ulanmadi", appErrText(err))
			return
		}
		// AUDIT: token YOZILMAYDI.
		slog.Warn("kassa: Poster ilovasi ulandi (OAuth)", "restaurant", c.RestaurantID, "account", c.Account)
		oauthPage(w, http.StatusOK, "Poster ulandi",
			"OnDex Poster ilovasi "+c.AccountLogin+" akkauntiga ulandi. Bu oynani yopib, panelga qayting.")
	})

	mux.HandleFunc("POST /v2/kassa/poster/webhook", func(w http.ResponseWriter, r *http.Request) {
		if h.Svc == nil {
			http.NotFound(w, r)
			return
		}
		secret := h.Svc.WebhookSecret()
		if secret == "" {
			httpx.Error(w, http.StatusServiceUnavailable, kassa.ErrNoApp)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody))
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, errors.New("tana o'qilmadi"))
			return
		}
		ev, err := kassa.ParseWebhook(body, secret)
		switch {
		case errors.Is(err, kassa.ErrSignature):
			httpx.Error(w, http.StatusForbidden, err)
			return
		case err != nil:
			httpx.Error(w, http.StatusBadRequest, err)
			return
		}
		if err := h.Svc.AcceptWebhook(r.Context(), ev); err != nil {
			slog.Error("kassa: webhook yozilmadi", "object", ev.Object, "err", err)
			httpx.Error(w, http.StatusInternalServerError, errors.New("yozib bo'lmadi"))
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "accept"})
	})
}

func appErrText(err error) string {
	switch {
	case errors.Is(err, kassa.ErrOAuthExpired), errors.Is(err, kassa.ErrNoApp), errors.Is(err, kassa.ErrBadToken),
		errors.Is(err, kassa.ErrSpot), errors.Is(err, kassa.ErrUpstream), errors.Is(err, kassa.ErrUnavailable):
		return err.Error()
	case errors.Is(err, kassa.ErrInvalid):
		return "Poster javobi noto'g'ri - paneldan qaytadan urinib ko'ring"
	default:
		return "xato yuz berdi - paneldan qaytadan urinib ko'ring"
	}
}

func writeAppErr(w http.ResponseWriter, err error) {
	if errors.Is(err, kassa.ErrNoApp) {
		httpx.Unavailable(w, err.Error())
		return
	}
	writeErr(w, err)
}

// oauthPage — natija sahifasi. Skript yo'q (backend CSP inline skriptni yopadi).
func oauthPage(w http.ResponseWriter, code int, title, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, `<!doctype html><html lang="uz"><head><meta charset="utf-8">`+
		`<meta name="viewport" content="width=device-width,initial-scale=1"><title>`+html.EscapeString(title)+`</title></head>`+
		`<body style="font-family:sans-serif;max-width:480px;margin:15vh auto;padding:0 20px;text-align:center">`+
		`<h1 style="font-size:22px">`+html.EscapeString(title)+`</h1><p>`+html.EscapeString(msg)+`</p></body></html>`)
}
