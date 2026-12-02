package notify

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/identity/users"
)

// HTTP — modulning HTTP qismi (MM-1.3, ADR-003). Bog'liqliklarni
// kompozitsiya ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth          users.AuthFunc
	Notifications Store
	PushTokens    TokenStore
}

// Bildirishnomalar (migration 0030).
//
// ┌─ NEGA HTTP ENDPOINT KERAK ────────────────────────────────────────┐
// WebSocket xabari FAQAT ilova ochiq bo'lganda yetadi. Ilova yopiq,
// tarmoq uzilgan yoki soket o'lik bo'lsa xabar yo'qolardi. Endi u
// DB'ga yoziladi va foydalanuvchi ilovani ochganda shu endpointlar
// orqali o'qilmaganlarni ko'radi.
// └───────────────────────────────────────────────────────────────────┘
// pushTarget — so'rovdagi eski FCM tokeni YOKI FID'ni bazadagi manzilga
// aylantiradi (`FIDTarget`). Aynan bittasi bo'lishi shart.
//
// FID - 22 belgili base64url (Firebase Installations); qat'iy shakl
// tekshirilmaydi (Google o'zgartirishi mumkin), lekin belgilar to'plami
// va uzunlik cheklanadi. Token `fid:` bilan boshlana olmaydi - aks holda
// eski mijoz o'zini FID deb ko'rsatib, boshqa qoidaga tushardi.
func pushTarget(token, fid string) (string, error) {
	token, fid = strings.TrimSpace(token), strings.TrimSpace(fid)
	switch {
	case token != "" && fid != "":
		return "", errors.New("token yoki fid - faqat bittasi")
	case fid != "":
		if len(fid) > 64 || strings.Trim(fid,
			"abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") != "" {
			return "", errors.New("fid noto'g'ri")
		}
		return FIDTarget(fid), nil
	default:
		// Uzunlik chegarasi: FCM tokeni ~160-200 belgi. Chegarasiz
		// qoldirilsa bu jadval xotira yeguvchiga aylanardi.
		if token == "" || len(token) > 512 || IsFIDTarget(token) {
			return "", errors.New("token noto'g'ri")
		}
		return token, nil
	}
}

func (h *HTTP) RegisterNotifications(mux *http.ServeMux) {
	// GET /notifications?limit=50 — eng yangilaridan.
	mux.HandleFunc("GET /notifications", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			if h.Notifications == nil {
				httpx.Unavailable(w, "bildirishnomalar sozlanmagan")
				return
			}
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			list, err := h.Notifications.List(r.Context(), users.ClaimsFrom(r).Subject, limit)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			// `nil` emas, BO'SH MASSIV qaytariladi: `nil` slice JSON'da
			// `null` bo'lib ketadi va klientda ro'yxatni aylantirish
			// xatoga olib keladi.
			if list == nil {
				list = []*Notification{}
			}
			httpx.WriteJSON(w, http.StatusOK, list)
		}))

	// GET /notifications/unread-count — qo'ng'iroq belgisidagi raqam.
	mux.HandleFunc("GET /notifications/unread-count", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			if h.Notifications == nil {
				httpx.WriteJSON(w, http.StatusOK, map[string]int{"count": 0})
				return
			}
			n, err := h.Notifications.UnreadCount(r.Context(), users.ClaimsFrom(r).Subject)
			if err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]int{"count": n})
		}))

	// POST /notifications/{id}/read
	//
	// XAVFSIZLIK: `user_id` sharti do'kon qatlamida SQL'ning O'ZIDA
	// (`MarkRead` izohiga qarang) — begona bildirishnomani o'qilgan
	// qilib bo'lmaydi.
	mux.HandleFunc("POST /notifications/{id}/read", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			if h.Notifications == nil {
				httpx.Unavailable(w, "bildirishnomalar sozlanmagan")
				return
			}
			id := r.PathValue("id")
			if err := h.Notifications.MarkRead(r.Context(), users.ClaimsFrom(r).Subject, id); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}))

	// POST /notifications/read-all
	mux.HandleFunc("POST /notifications/read-all", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			if h.Notifications == nil {
				httpx.Unavailable(w, "bildirishnomalar sozlanmagan")
				return
			}
			if err := h.Notifications.MarkAllRead(r.Context(), users.ClaimsFrom(r).Subject); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}))

	// ---------- Push tokenlari ----------

	// POST /me/push-token {"token":"...","platform":"android"}
	//
	// Ilova FCM tokenini olgach shu yerga yuboradi. Token BOSHQA
	// foydalanuvchida bo'lsa yangi egasiga o'tadi (bitta telefonda
	// ikki hisob almashgan holat) — busiz chiqib ketgan foydalanuvchi
	// begona buyurtmalar haqida push olishda davom etardi.
	mux.HandleFunc("POST /me/push-token", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			if h.PushTokens == nil {
				httpx.WriteJSON(w, http.StatusOK, map[string]bool{"saved": false})
				return
			}
			var req struct {
				Token    string `json:"token"`
				FID      string `json:"fid"` // yangi ilovalar (ONDEXECOSY-566)
				Platform string `json:"platform"`
			}
			if !httpx.DecodeJSON(w, r, &req) {
				return
			}
			target, err := pushTarget(req.Token, req.FID)
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			// `platform` ham cheklanadi. Umumiy tana chegarasi 1MB
			// (`withBodyLimit`), ya'ni DoS emas — lekin usiz har bir
			// qurilma yozuviga megabaytlik axlat saqlash mumkin edi.
			// Bu maydon faqat diagnostika uchun, mantiqqa ta'sir
			// qilmaydi, shuning uchun XATO QAYTARILMAYDI: noto'g'ri
			// qiymat sababli push ro'yxatdan o'tmay qolishi
			// tekshiruvning foydasidan ko'ra zararli bo'lardi.
			req.Platform = strings.TrimSpace(req.Platform)
			if len(req.Platform) > 32 {
				req.Platform = req.Platform[:32]
			}
			if err := h.PushTokens.SaveToken(r.Context(),
				users.ClaimsFrom(r).Subject, target, req.Platform); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]bool{"saved": true})
		}))

	// DELETE /me/push-token — chiqishda chaqiriladi.
	//
	// NEGA MUHIM: token o'chirilmasa, chiqib ketgan foydalanuvchining
	// telefoni keyingi egasining bildirishnomalarini olishda davom
	// etardi.
	mux.HandleFunc("DELETE /me/push-token", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			if h.PushTokens == nil {
				httpx.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
				return
			}
			q := r.URL.Query()
			if q.Get("token") == "" && q.Get("fid") == "" {
				httpx.Error(w, http.StatusBadRequest, errors.New("token yo'q"))
				return
			}
			target, err := pushTarget(q.Get("token"), q.Get("fid"))
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}
			if err := h.PushTokens.DeleteToken(r.Context(), target); err != nil {
				httpx.Error(w, http.StatusInternalServerError, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}))
}
