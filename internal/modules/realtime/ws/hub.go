// Package ws — WebSocket hub: har bir ulangan foydalanuvchiga jonli
// eventlar yuboradi.
//
// ── KALITLAR ───────────────────────────────────────────────────────
// Kalit sxemasi `notify/topic.go` da BIR JOYDA belgilangan
// (`u:<id>`, `e:<module>:<id>`, `o:<id>`). Bu yerda kalit shunchaki
// satr — hub uning ma'nosini bilmaydi.
package ws

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"chustapp/internal/kit/safego"
)

// ┌─ VAQT CHEGARALARI ────────────────────────────────────────────────┐
// `pingPeriod` < `pongWait` bo'lishi SHART: server ping yuboradi,
// klient pong qaytaradi va o'qish muddati uzaytiriladi. Busiz
// "yarim ochiq" ulanish (mijoz tunnelga kirdi, TCP hali yopilmagan)
// soatlab tirik ko'rinib turardi va unga yuborilgan har bir xabar
// yo'qolardi.
// └───────────────────────────────────────────────────────────────────┘
const (
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = 50 * time.Second

	// outBuffer — bitta ulanish uchun navbatdagi xabarlar chegarasi.
	//
	// Sekin klient (zaif tarmoq) butun serverni ushlab turmasligi
	// kerak. Navbat to'lsa xabar TASHLANADI va ulanish yopiladi —
	// klient qayta ulanib, o'qilmagan bildirishnomalarni
	// `GET /notifications` orqali oladi (shuning uchun ular DB'ga
	// yoziladi).
	outBuffer = 64
)

// client — bitta WebSocket ulanish.
//
// ┌─ NEGA YOZUVCHI GOROUTINE ─────────────────────────────────────────┐
// Avval `Send` to'g'ridan-to'g'ri `conn.WriteJSON` chaqirardi, ya'ni
// HTTP handler o'lik soket uchun 10 SONIYAGACHA bloklanardi. Bir
// necha o'lik ulanish bo'lsa, buyurtma holatini o'zgartirish
// handleri o'nlab soniya qotardi.
//
// Endi `Send` faqat navbatga qo'yadi (bloklanmaydi), yozishni esa
// har bir ulanishning O'Z goroutine'i bajaradi.
// └───────────────────────────────────────────────────────────────────┘
type client struct {
	conn *websocket.Conn
	out  chan []byte
	// done — ulanish yopilganini bildiruvchi signal.
	//
	// ┌─ TUZATILGAN NOSOZLIK (bug.md 34-band) ─────────────────────────┐
	// Avval `stop()` `out` kanalining O'ZINI yopardi. Bitta klient bir
	// necha kalitga obuna bo'lgani uchun (`u:<id>`, `e:food:<id>`,
	// `o:<id>`) ikki goroutine unga BIR VAQTDA `Send` qilishi mumkin:
	//
	//	A: Send("e:food:r1") → navbat to'ldi → stop() → close(out)
	//	B: Send("u:u1")      → out <- msg    → PANIC
	//
	// Go'da yopilgan kanalga yozish HAR DOIM panic beradi va
	// `select` dagi `default` bundan saqlamaydi. `notify` qatlami
	// `Send` ni recover'siz goroutine'dan chaqirgani uchun bu panic
	// BUTUN jarayonni yiqitardi (barcha foydalanuvchilar uziladi).
	//
	// Endi `out` HECH QACHON yopilmaydi — yopilish alohida `done`
	// kanali orqali bildiriladi, unga esa faqat `close` qilinadi
	// (yozilmaydi), ya'ni poyga printsipial jihatdan mumkin emas.
	// └────────────────────────────────────────────────────────────────┘
	done chan struct{}
	// closeOnce — `close(done)` faqat bir marta bajarilsin.
	closeOnce sync.Once
}

func (c *client) stop() {
	c.closeOnce.Do(func() { close(c.done) })
}

// enqueue — xabarni navbatga qo'yadi. Navbat to'lgan bo'lsa `false`
// qaytaradi (chaqiruvchi ulanishni yopadi). Ulanish allaqachon
// yopilgan bo'lsa `true` qaytaradi: xabar tashlanadi, lekin bu xato
// emas va qayta `stop()` chaqirishga hojat yo'q.
func (c *client) enqueue(msg []byte) bool {
	select {
	case <-c.done:
		return true
	default:
	}
	select {
	case c.out <- msg:
		return true
	case <-c.done:
		return true
	default:
		return false
	}
}

// writeLoop — navbatdagi xabarlarni yozadi va davriy ping yuboradi.
func (c *client) writeLoop() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		c.conn.Close()
	}()
	for {
		select {
		case <-c.done:
			// Ulanish yopildi — odob bilan xayrlashamiz.
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			_ = c.conn.WriteMessage(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
			return
		case msg := <-c.out:
			if err := c.conn.SetWriteDeadline(time.Now().Add(writeWait)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			if err := c.conn.SetWriteDeadline(time.Now().Add(writeWait)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

type Hub struct {
	mu       sync.RWMutex
	conns    map[string]map[*client]struct{} // kalit -> shu kalit ostidagi ulanishlar
	upgrader websocket.Upgrader
}

// NewHub — allowedOrigins bo'sh bo'lsa (masalan lokal dev, ALLOWED_ORIGINS
// sozlanmagan) HAMMA origin qabul qilinadi (ogohlantirish bilan) — aks
// holda faqat ro'yxatdagi origin'lardan kelgan brauzer so'rovlariga ruxsat
// beriladi. Origin header UMUMAN yo'q so'rovlar (native Android/iOS
// ilovalar — faqat brauzerlar Origin yuboradi) HAR DOIM qabul qilinadi,
// aks holda mobil ilovalar butunlay ishlamay qolardi.
func NewHub(allowedOrigins []string) *Hub {
	return &Hub{
		conns:    make(map[string]map[*client]struct{}),
		upgrader: NewUpgrader(allowedOrigins),
	}
}

// NewUpgrader — origin siyosati BIR JOYDA.
//
// Hub'dan tashqari ovozli rejim ham (`GET /ai/live`) o'z ulanishini
// ko'taradi. Ikki joyda ikki nusxa `CheckOrigin` tursa, ulardan biri
// o'zgarib qolib bitta kanal ochiq, ikkinchisi yopiq bo'lardi — va bu
// AYNAN xavfsizlik qarori, shuning uchun nusxalanmasligi kerak.
func NewUpgrader(allowedOrigins []string) websocket.Upgrader {
	allowedSet := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		o = strings.TrimSpace(o)
		if o != "" {
			allowedSet[o] = struct{}{}
		}
	}
	if len(allowedSet) == 0 {
		slog.Warn("ws: ALLOWED_ORIGINS sozlanmagan — istalgan brauzer origin'idan WebSocket ulanishga ruxsat berilyapti (faqat dev uchun, production'dan oldin sozlanishi SHART)")
	}
	return websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			if origin == "" {
				return true // native mobil ilova — Origin yubormaydi, bu me'yor
			}
			if len(allowedSet) == 0 {
				return true // sozlanmagan — dev fallback
			}
			_, ok := allowedSet[origin]
			return ok
		},
	}
}

// Serve — HTTP so'rovni WebSocket'ga ko'taradi va berilgan kalitlar ostida
// ro'yxatga oladi. Ulanish uzilguncha bloklaydi.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, keys ...string) {
	// Bo'sh kalitlarni OLDINDAN tashlaymiz. Avval ular ro'yxatga
	// tushardi: mijozning `EntityID` si bo'sh bo'lgani uchun HAMMA
	// mijoz "" kaliti ostida to'planardi (xabar yetmasdi, chunki
	// `Send("")` no-op edi, lekin xarita bekorga shishardi).
	clean := make([]string, 0, len(keys))
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		clean = append(clean, k)
	}
	if len(clean) == 0 {
		http.Error(w, "obuna kaliti yo'q", http.StatusBadRequest)
		return
	}

	// nosemgrep: go.gorilla.security.audit.websocket-missing-origin-check.websocket-missing-origin-check -- upgrader = NewUpgrader(allowedOrigins): CheckOrigin markaziy
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &client{
		conn: conn,
		out:  make(chan []byte, outBuffer),
		done: make(chan struct{}),
	}

	h.mu.Lock()
	for _, k := range clean {
		if h.conns[k] == nil {
			h.conns[k] = make(map[*client]struct{})
		}
		h.conns[k][c] = struct{}{}
	}
	h.mu.Unlock()
	slog.Info("ws: ulandi", "keys", clean)

	// `safego.Go` — recover bilan (bug.md 44-band): bu goroutine
	// HTTP handlerining panic tutuvchisidan tashqarida ishlaydi.
	// 34-band aynan shu yo'lda haqiqiy panic topgan edi.
	safego.Go("ws.writeLoop", c.writeLoop)

	defer func() {
		h.mu.Lock()
		for _, k := range clean {
			delete(h.conns[k], c)
			if len(h.conns[k]) == 0 {
				delete(h.conns, k)
			}
		}
		h.mu.Unlock()
		c.stop() // writeLoop tugaydi va ulanishni yopadi
		slog.Info("ws: uzildi", "keys", clean)
	}()

	// O'qish sikli: uzilishni sezish, pong'ni qabul qilish VA
	// klientning tiriklik so'roviga javob berish uchun.
	conn.SetReadLimit(4 << 10)
	_ = conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		// Klientdan kelgan har qanday freym ham ulanish tirikligini
		// bildiradi (faqat protokol pong'i emas).
		_ = conn.SetReadDeadline(time.Now().Add(pongWait))
		if isClientPing(msg) && !c.enqueue(pongFrame) {
			// Navbat to'lgan bo'lsa ulanishni cho'zishdan ma'no yo'q.
			c.stop()
			return
		}
	}
}

// ┌─ KLIENT TIRIKLIK SO'ROVI ─────────────────────────────────────────┐
// Protokol darajasidagi ping/pong'ni SERVER boshlaydi va brauzer/Dart
// klienti unga avtomatik javob beradi — lekin javob klient KODIGA
// ko'rinmaydi. Shu sabab klient "soket ochiq, ammo serverdan hech
// narsa kelmayapti" holatini (yarim ochiq ulanish) aniqlay olmasdi:
// restoran paneli aynan shunday jimgina o'lik soket bilan 12 daqiqa
// turgan va buyurtmalar jonli yetmagan (2026-10-20).
//
// Endi klient `{"type":"ping"}` yuboradi, server `{"type":"pong"}`
// qaytaradi. Javob kelmasa klient o'zi qayta ulanadi.
// └───────────────────────────────────────────────────────────────────┘
var pongFrame = []byte(`{"type":"pong"}`)

// isClientPing — xabar klientning tiriklik so'rovimi.
//
// Qat'iy JSON tahlili: `"ping"` satrini shunchaki izlash boshqa
// hodisa matnida tasodifan uchrab qolishi mumkin edi.
func isClientPing(msg []byte) bool {
	var m struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(msg, &m); err != nil {
		return false
	}
	return m.Type == "ping"
}

// Send — kalit ostidagi barcha ulanishlarga JSON event yuboradi.
//
// BLOKLAMAYDI: xabar har bir ulanishning navbatiga qo'yiladi.
// Ulanish yo'q bo'lsa jimgina o'tib ketadi (foydalanuvchi offline).
func (h *Hub) Send(key string, v any) {
	if key == "" {
		return
	}
	// JSON BIR MARTA kodlanadi — avval har ulanish uchun alohida
	// kodlanardi (bir xil xabar 3 ta ulanishga ketsa, 3 marta).
	msg, err := json.Marshal(v)
	if err != nil {
		slog.Warn("ws: xabarni kodlab bo'lmadi", "key", key, "err", err)
		return
	}

	h.mu.RLock()
	clients := make([]*client, 0, len(h.conns[key]))
	for c := range h.conns[key] {
		clients = append(clients, c)
	}
	h.mu.RUnlock()

	for _, c := range clients {
		if !c.enqueue(msg) {
			// Navbat to'ldi — klient juda sekin. Ulanishni yopamiz;
			// u qayta ulanib, o'qilmaganlarni HTTP orqali oladi.
			slog.Warn("ws: navbat to'ldi, ulanish yopildi", "key", key)
			c.stop()
		}
	}
}

// Online — shu kalit ostida ochiq ulanish bormi.
//
// Push (FCM) qatlami shuni tekshiradi: foydalanuvchi ilovani ochiq
// ushlab turgan bo'lsa, unga qo'shimcha push yuborish keraksiz
// bezovtalik bo'lardi.
func (h *Hub) Online(key string) bool {
	if key == "" {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.conns[key]) > 0
}
