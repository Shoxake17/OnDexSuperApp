package wshttp

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/identity/users"
	"chustapp/internal/modules/notify"
	"chustapp/internal/modules/realtime/ws"
)

// HTTP — MM-1.3: shu modul endpointlari. Bog'liqliklarni kompozitsiya
// ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth               users.AuthFunc
	Hub                *ws.Hub
	VerifyBearer       func(ctx context.Context, raw string) (*users.Claims, error)
	WsSubscriptionKeys func(r *http.Request, userID, entityID, role string) []string
	WsTickets          *ws.TicketStore
}

func (h *HTTP) RegisterWsRoutes(mux *http.ServeMux) {
	// POST /ws/ticket — GET /ws uchun qisqa muddatli (30s), bir martalik
	// ulanish bileti. Nega kerak: brauzer JavaScript WebSocket API'si
	// handshake'da maxsus header (Authorization) qo'yishga umuman ruxsat
	// bermaydi — shuning uchun avval bu yerda (oddiy HTTP, Authorization
	// header orqali, xavfsiz) qisqa bilet olinadi, keyin WebSocket'ga shu
	// bilet bilan ulaniladi. Uzoq muddatli (30 kunlik) asosiy JWT hech
	// qachon URL'da/loglarda ko'rinmaydi (internal/ws/tickets.go'ga qarang).
	mux.HandleFunc("POST /ws/ticket", h.Auth(nil,
		func(w http.ResponseWriter, r *http.Request) {
			claims := users.ClaimsFrom(r)
			ticket := h.WsTickets.Issue(ws.TicketClaims{
				Subject:  claims.Subject,
				EntityID: claims.EntityID,
				// Rol AYNAN shu yerda, tekshirilgan tokendan olinadi
				// (izoh: `ws.TicketClaims.Role`).
				Role: string(claims.Role),
			})
			httpx.WriteJSON(w, http.StatusCreated, map[string]string{"ticket": ticket})
		}))

	// GET /ws — jonli eventlar oqimi. Brauzer bo'lmagan (native mobil)
	// klientlar handshake'da Authorization header qo'ya oladi — shular
	// uchun to'g'ridan-to'g'ri header qabul qilinadi. Brauzer klientlari
	// (buni qila olmaydi) avval POST /ws/ticket orqali bilet olib, uni
	// ?ticket=... sifatida yuboradi — xom uzoq muddatli token endi
	// HECH QACHON query'da yurmaydi.
	// restaurantTopic — menyu/aksiya jonli yangilanishlari uchun umumiy
	// kalit (foydalanuvchiga emas, RESTORANga bog'liq) — shu restoran
	// menyusini ochib turgan HAMMA mijozlarga bir vaqtda yetkaziladi
	// (pastdagi ?restaurant_id= parametriga qarang).

	// orderTopic — kuryerning JONLI GPS joylashuvini shu buyurtmani kuzatib
	// turgan mijozga yetkazish uchun (pastdagi ?order_id= parametriga va
	// POST /couriers/{id}/location handler'idagi s.Hub.Send chaqiruviga
	// qarang).

	// adminTopicIfAdmin — ma'muriyat kanaliga obuna FAQAT `admin`
	// roliga ochiladi.
	//
	// Rol ikkala shoxda ham SERVER manbasidan keladi: Bearer shoxida
	// tekshirilgan JWT'dan, bilet shoxida esa bilet yaratilganda
	// saqlangan qiymatdan (`ws.TicketClaims.Role`). Mijoz uni hech
	// qayerda ayta olmaydi — aks holda bu kanal orqali PLATFORMADAGI
	// BARCHA buyurtmalar oqimi begonaga ochilardi.
	// (adminTopicIfAdmin va wsSubscriptionKeys — shu faylning oxirida,
	// `*Server` metodlari sifatida: ular sof funksiyalar va WebSocket
	// ko'tarmasdan sinaladi — `routes_ws_test.go`.)

	mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) {
		// restaurantID bo'lsa, foydalanuvchi kalitlariga QO'SHIMCHA shu
		// restoranning OCHIQ mavzusiga obuna qilinadi — menyu ekrani
		// ochiq turganda restoran mahsulot/aksiya o'zgartirsa, DARHOL
		// (refresh'siz) bilinishi uchun (menu_screen.dart'ga qarang).
		//
		// ┌─ TUZATILGAN NOSOZLIK (bug.md 29-band) ─────────────────────┐
		// Bu yerda AVVAL `notify.Entity(notify.ModuleFood, restaurantID)` turardi —
		// ya'ni XODIM kanali, tekshiruvsiz, so'rov parametridan.
		// Restoran ID'lari `GET /restaurants` da ochiq berilgani uchun
		// istalgan mijoz raqibning butun buyurtma oqimini (summa,
		// stol, kuryer) kuzata olardi; kuryer ID'si ham shu fazoda
		// bo'lgani uchun kuryerning taklif oqimi — restoran manzili va
		// KOORDINATASI — ham ochiq edi.
		//
		// Endi bu parametr FAQAT ochiq kanalga obuna qiladi. Xodim
		// kanaliga obuna quyida, tokendagi `EntityID` dan keladi —
		// ya'ni serverdan, mijozdan emas.
		// └────────────────────────────────────────────────────────────┘
		//
		// Kuryer GPS joylashuvi ham SHAXSIY ma'lumot: `?order_id=` ni
		// bilgan HAR KIM emas, faqat o'sha buyurtmaning HAQIQIY mijozi
		// obuna bo'la oladi (`wsSubscriptionKeys` ichidagi egalik
		// tekshiruvi).
		if hv := r.Header.Get("Authorization"); strings.HasPrefix(hv, "Bearer ") {
			// verifyBearer: bekor qilingan sessiya va markaziy (EdDSA) token
			// ham shu yerda tekshiriladi (bug.md 33-band).
			claims, err := h.VerifyBearer(r.Context(), strings.TrimPrefix(hv, "Bearer "))
			if err != nil {
				httpx.Error(w, http.StatusUnauthorized, err)
				return
			}
			h.Hub.Serve(w, r, h.WsSubscriptionKeys(r,
				claims.Subject, claims.EntityID, string(claims.Role))...)
			return
		}
		ticket := r.URL.Query().Get("ticket")
		if ticket == "" {
			httpx.Error(w, http.StatusUnauthorized,
				errors.New("Authorization header yoki ?ticket= (avval POST /ws/ticket orqali olinadi) talab qilinadi"))
			return
		}
		claims, ok := h.WsTickets.Consume(ticket)
		if !ok {
			httpx.Error(w, http.StatusUnauthorized, errors.New("bilet yaroqsiz yoki muddati tugagan"))
			return
		}
		// ┌─ TUZATILGAN NOSOZLIK ─────────────────────────────────────┐
		// Bu yerda AVVAL xom ID'lar turardi:
		//
		//	keys := append([]string{claims.Subject, claims.EntityID}, ...)
		//
		// Yuqoridagi Bearer shoxi esa `notify.User(...)`/
		// `notify.Entity(notify.ModuleFood, ...)` ishlatadi va xabarlar ham AYNAN
		// o'sha prefiksli kalitlarga yuboriladi (`notify/topic.go`:
		// "u:<id>", "e:food:<id>").
		//
		// Natijada bilet orqali ulanadigan HAR QANDAY klient —
		// brauzer, Telegram Mini App, Flutter web panellari —
		// hech qanday jonli xabar OLMASDI: obuna kalitlari hech
		// qachon mos kelmasdi. Xato jimgina edi, chunki ulanish
		// muvaffaqiyatli o'rnatilardi.
		//
		// Endi ikkala shox ham bir xil funksiyalardan o'tadi.
		// └───────────────────────────────────────────────────────────┘
		h.Hub.Serve(w, r, h.WsSubscriptionKeys(r,
			claims.Subject, claims.EntityID, claims.Role)...)
	})

	// ---------- Katalog ----------

	// GET /restaurants — ochiq: mijoz ilovasining bosh sahifasi. Eng ko'p
	// so'raladigan endpoint (har mijoz ilova ochganda) — shuning uchun
	// Redis'da qisqa muddatga (30s) keshlanadi. Restoran ma'lumoti
	// o'zgarganda (yaratish/tahrirlash/ochiq-yopiq) kesh darhol tozalanadi
	// (restaurantsCacheKey konstantasiga qarang), shuning uchun 30s —
	// "eng yomon holatda shuncha eskirishi mumkin" chegarasi, oddiy TTL
	// emas.
}

// adminTopicIfAdmin — ma'muriyat kanaliga obuna FAQAT `admin` roliga
// ochiladi.
//
// Rol ikkala shoxda ham SERVER manbasidan keladi: Bearer shoxida
// tekshirilgan JWT'dan, bilet shoxida esa bilet yaratilganda saqlangan
// qiymatdan (`ws.TicketClaims.Role`). Mijoz uni hech qayerda ayta
// olmaydi — aks holda bu kanal orqali PLATFORMADAGI BARCHA buyurtmalar
// oqimi begonaga ochilardi.
func AdminTopicIfAdmin(role string) []string {
	if role != string(users.RoleAdmin) {
		return nil
	}
	return []string{notify.Admin()}
}
