// Ilova ichidagi AI yordamchi (`POST /ai/chat`).
//
// ┌─ `/agent/v1/*` DAN FARQI ──────────────────────────────────────────┐
// `/agent/v1/*` — TASHQI integratsiya (boshqa server, grant, pul
// chegarasi). Bu esa OnDex ilovasining O'ZIDAGI yordamchi: oddiy
// foydalanuvchi JWT'si bilan ishlaydi, grant talab qilmaydi va
// BUYURTMA YARATA OLMAYDI — faqat savat taklifini qaytaradi.
//
// Ikkala yo'l bir-biriga tegmaydi.
// └────────────────────────────────────────────────────────────────────┘
package assistant

import (
	"encoding/json"
	"errors"
	"net/http"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/modules/identity/users"
)

// HTTP — modulning HTTP qismi (MM-1.3, ADR-003). Bog'liqliklarni
// kompozitsiya ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth          users.AuthFunc
	Assistant     *Service
	AssistantLive *LiveConfig
	UserRepo      users.Repository
}

// aiChatLimiter — foydalanuvchi bo'yicha.
//
// HAR BIR so'rov tashqi til modelini chaqiradi, ya'ni PUL sarflaydi.
// Chegarasiz qoldirilsa bitta akkaunt bilan hisobni ko'tarish
// mumkin edi (moliyaviy DoS) — bu `geoUserLimiter` bilan bir xil
// mantiq.
//
// Daqiqasiga ~12 (portlash 6): odam yozib yoki gapirib bunga yetib
// bormaydi, sikldagi skript esa darhol to'xtaydi.
var aiChatLimiter = ratelimit.New(0.2, 6).Shared("aiChatLimiter")

func (h *HTTP) RegisterAssistant(mux *http.ServeMux) {
	// GET /ai/status — ilova yordamchi tugmasini ko'rsatsinmi.
	//
	// Busiz ilova tugmani chizib, bosilganda 503 ko'rsatardi —
	// ya'ni bo'lmagan funksiyani va'da qilardi.
	mux.HandleFunc("GET /ai/status", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			httpx.WriteJSON(w, http.StatusOK, map[string]any{
				"enabled": h.Assistant != nil,
				// voice — OVOZLI rejim (Gemini Live) yoqilganmi.
				//
				// Alohida maydon: kalit qo'yilmagan serverda chat
				// ishlaydi, ovoz esa yo'q. Busiz ilova mikrofon
				// tugmasini chizib, bosilganda 404 ko'rsatardi.
				"voice": h.Assistant != nil && h.AssistantLive != nil,
				// voice_input_rate / voice_output_rate — ilova audio
				// qatlamini shu qiymatlar bilan sozlaydi. Server
				// tomonda o'zgarsa ilovani qayta yozish shart
				// bo'lmasin (noto'g'ri chastota = "cho'zilgan" ovoz).
				"voice_input_rate":  16000,
				"voice_output_rate": LiveOutputRate,
			})
		}))

	// POST /ai/chat — bitta savol.
	mux.HandleFunc("POST /ai/chat", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			if h.Assistant == nil {
				httpx.Unavailable(w, "AI yordamchi hozircha mavjud emas")
				return
			}
			claims := users.ClaimsFrom(r)
			if ok, wait := aiChatLimiter.AllowWithWait(claims.Subject); !ok {
				httpx.TooManyRequests(w, wait)
				return
			}

			var req struct {
				Message string `json:"message"`
				// History — suhbat tarixi MIJOZDA saqlanadi.
				// Server sessiya ushlab turmaydi; kelgan tarix
				// `trimHistory` da tozalanadi (`system` roli va
				// soxta tool natijalari tashlanadi).
				History []Message `json:"history"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				httpx.Error(w, http.StatusBadRequest, err)
				return
			}

			// ★ RUXSATLAR SERVERDAN. Mijoz ularni YUBORMAYDI —
			// aks holda o'chirilgan amalni qayta yoqish uchun
			// so'rovni o'zgartirish kifoya bo'lardi.
			disabled, err := h.UserRepo.DisabledAITools(r.Context(), claims.Subject)
			if err != nil {
				// Ruxsatlarni o'qib bo'lmasa suhbatni to'xtatmaymiz,
				// lekin XAVFSIZ tomonga og'amiz: hech narsa
				// o'chirilmagan deb hisoblash noto'g'ri bo'lardi.
				httpx.Unavailable(w, "ruxsatlarni o'qib bo'lmadi, qayta urining")
				return
			}

			res, err := h.Assistant.Chat(r.Context(), claims.Subject,
				req.Message, req.History, disabled)
			if err != nil {
				if errors.Is(err, ErrTooLong) {
					httpx.Error(w, http.StatusBadRequest, err)
					return
				}
				// Provayder xatolari ma'noli matn bilan keladi
				// ("juda ko'p so'rov"), shuning uchun 502 va o'sha
				// matn — foydalanuvchi nima bo'layotganini biladi.
				httpx.Error(w, http.StatusBadGateway, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, res)
		}))
}
