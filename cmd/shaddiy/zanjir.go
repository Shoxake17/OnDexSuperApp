package main

// `shaddiy zanjir` (ONDEXECOSY-535): prod'da buyurtmaning TO'LIQ hayoti —
// to'rt tomon (mijoz, restoran, kuryer, ofitsiant) QA akkauntlari nomidan,
// faqat test restoranda (QA sandbox; boshqa hech kimga ko'rinmaydi).
//
//	yetkazish: mijoz buyurtma -> restoran qabul -> kuryerga taklif -> kuryer
//	           qabul -> tayyorlash -> tayyor -> olib ketdi -> yetkazdi
//	stol (QR): QR token -> mijoz stolga buyurtma -> restoran qabul (kuryer
//	           CHAQIRILMAYDI) -> tayyor -> ofitsiant "Olaman" -> olib bordi
//
// Tugmalarni bosib emas, ilovalar ishlatadigan AYNAN o'sha API va WebSocket
// orqali: har qadamning kutilgan natijasi aniq tekshiriladi — holat, kim
// biriktirildi, jonli xabar (new_order, offer, order_status) kerakli tomonga
// yetib keldimi. Birinchi xatoda to'xtaydi va sababini aytadi.
//
// Kuryer taklifi faqat restoranning O'Z kuryerlariga ketadi (dispatch.go:
// CourierPool = restoran ID) — haqiqiy kuryerlarga hech narsa bormaydi. To'lov
// faqat naqd (pul yurmaydi).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"chustapp/internal/tools/shaddiy"
)

type chain struct {
	a       *qaAPI
	cfg     *shaddiy.Config
	cfgPath string

	cust, mer, cour, waiter string // sessiya tokenlari
	rid, courierID, product string
	productName             string
	restName                string // telefondagi ilova QA akkauntida ekanini shu nom bilan tekshiramiz
	lat, lng                float64

	n        int
	problems []string
	created  []string // shu yugurishda yaratilgan buyurtmalar (xatoda yopiladi)
	feeds    []*feed
	// phone — bo'lsa kuryer va ofitsiant qadamlari telefondagi HAQIQIY
	// OnDexGO/OnDexPro'da bosiladi (`-telefon`), API faqat tekshiradi.
	phone *phoneSide
}

func runZanjir(which string, onPhone bool) error {
	cfg, path, err := shaddiy.LoadConfig()
	if err != nil {
		return err
	}
	if cfg.QAKey == "" {
		return errors.New("QA kaliti yo'q — avval `shaddiy kalit` va `shaddiy tayyorla`")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cl := &http.Client{Timeout: 20 * time.Second}
	c := &chain{cfg: cfg, cfgPath: path, a: &qaAPI{ctx: ctx, base: strings.TrimRight(cfg.API, "/"), http: cl,
		codes: shaddiy.Codes{API: cfg.API, QAKey: cfg.QAKey, Client: cl}}}
	defer c.close()

	fmt.Println("━━━ Kirish (4 tomon) ━━━")
	err = c.login()
	if serr := shaddiy.SaveConfig(cfg, path); serr != nil {
		fmt.Println("  ! config.json saqlanmadi:", serr)
	}
	if err != nil {
		return err
	}
	if err := c.prepare(); err != nil {
		return err
	}
	c.cleanupStale()
	if onPhone {
		p, err := c.attachPhone(ctx)
		if err != nil {
			return err
		}
		c.phone = p
		defer p.close()
	}
	if which == "" || which == "yetkazish" {
		fmt.Println("\n━━━ 1. Yetkazish zanjiri ━━━")
		if err := c.delivery(); err != nil {
			c.abandonOpen()
			return fmt.Errorf("yetkazish zanjiri: %w", err)
		}
	}
	if which == "" || which == "stol" {
		fmt.Println("\n━━━ 2. Stol (QR) zanjiri ━━━")
		if err := c.dineIn(); err != nil {
			c.abandonOpen()
			return fmt.Errorf("stol zanjiri: %w", err)
		}
	}
	if len(c.problems) > 0 {
		return fmt.Errorf("zanjir o'tdi, lekin %d ta muammo: %s", len(c.problems), strings.Join(c.problems, "; "))
	}
	fmt.Printf("\n✔ Zanjir to'liq o'tdi: %d tekshiruv\n", c.n)
	return nil
}

func (c *chain) ok(format string, args ...any) {
	c.n++
	fmt.Printf("  ✔ %2d. %s\n", c.n, fmt.Sprintf(format, args...))
}

// courierDistanceKM — kuryerning serverdagi oxirgi joylashuvidan test
// restorangacha (joylashuv yo'q bo'lsa — cheksiz).
func (c *chain) courierDistanceKM() float64 {
	var k map[string]any
	if c.a.call("GET", "/couriers/"+c.courierID, c.cour, nil, &k) != nil || num(k, "lat") == 0 {
		return math.Inf(1)
	}
	la1, lo1 := num(k, "lat")*math.Pi/180, num(k, "lng")*math.Pi/180
	la2, lo2 := c.lat*math.Pi/180, c.lng*math.Pi/180
	h := math.Pow(math.Sin((la2-la1)/2), 2) + math.Cos(la1)*math.Cos(la2)*math.Pow(math.Sin((lo2-lo1)/2), 2)
	return 2 * 6371 * math.Asin(math.Sqrt(h))
}

// cleanupStale — oldingi (yiqilgan) yugurishlardan qolgan ochiq QA
// buyurtmalari yopiladi. Kuryer qidiruvi "tayyor"gacha muddatsiz (6 soatgacha)
// aylanadi: 2026-11-30 da #7898858 20+ daqiqa qidiruvda turdi — QA kuryeri
// liniyaga chiqsa, yangi buyurtma o'rniga ESKISINING taklifi kelardi.
func (c *chain) cleanupStale() {
	var list []map[string]any
	if err := c.a.call("GET", "/me/orders", c.cust, nil, &list); err != nil {
		c.note("eski buyurtmalar o'qilmadi: %v", err)
		return
	}
	for _, o := range list {
		if str(o, "restaurant_id") == c.rid {
			c.created = append(c.created, str(o, "id"))
		}
	}
	c.abandonOpen()
	c.created = nil
}

// abandonOpen — zanjir yiqilsa, shu yugurishda yaratilgan va yakunlanmagan
// buyurtmalar osilib qolmasin (2026-11-30: #7898858 kuryer qidiruvida qoldi).
// Mijoz "yaratildi/qabul qilindi" da bekor qila oladi; tayyor stol
// buyurtmasini restoran "olib borildi" deb yopadi. Boshqasi — ID bilan aytiladi.
func (c *chain) abandonOpen() {
	for _, id := range c.created {
		st := c.status(id)
		var err error
		switch st {
		case "", "delivered", "served", "cancelled", "rejected", "not_picked_up":
			continue
		case "created", "accepted":
			err = c.move(c.cust, id, "cancelled", 0)
		case "ready":
			err = c.move(c.mer, id, "served", 0) // faqat stol buyurtmasida o'tadi
		default:
			err = fmt.Errorf("holat %q — avtomatik yopib bo'lmaydi", st)
		}
		if err != nil {
			c.note("buyurtma %s ochiq qoldi (%s): %v", id, st, err)
		} else {
			c.note("yiqilgan zanjir buyurtmasi yopildi: %s (%s edi)", id, st)
		}
	}
}

// fail — zanjirni to'xtatmaydigan, lekin yakunda xato sifatida qaytadigan muammo.
func (c *chain) fail(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	c.problems = append(c.problems, msg)
	fmt.Printf("  ✖ %s\n", msg)
}

// originCheck — brauzer panelidek (Origin sarlavhasi bilan) WebSocket ulanadimi.
func (c *chain) originCheck(origin string) error {
	var tk struct {
		Ticket string `json:"ticket"`
	}
	if err := c.a.call("POST", "/ws/ticket", c.mer, map[string]any{}, &tk); err != nil {
		return fmt.Errorf("bilet: %w", err)
	}
	url := "ws" + strings.TrimPrefix(c.a.base, "http") + "/ws?ticket=" + tk.Ticket
	conn, res, err := websocket.DefaultDialer.DialContext(c.a.ctx, url, http.Header{"Origin": {origin}})
	if res != nil && res.Body != nil {
		_ = res.Body.Close()
	}
	if err != nil {
		if res != nil {
			return fmt.Errorf("server %d qaytardi (ALLOWED_ORIGINS'da yo'qmi?)", res.StatusCode)
		}
		return err
	}
	return conn.Close()
}

func (c *chain) note(format string, args ...any) {
	fmt.Printf("      · %s\n", fmt.Sprintf(format, args...))
}

func (c *chain) close() {
	for _, f := range c.feeds {
		_ = f.conn.Close()
	}
	if c.cour != "" && c.courierID != "" {
		_ = c.a.call("POST", "/couriers/"+c.courierID+"/available", c.cour, map[string]bool{"available": false}, nil)
	}
	// Xodim sessiyalari ATAYLAB yopilmaydi — keyingi yugurish ularni
	// yangilaydi (kod so'ramasdan). Mijoz parol bilan kiradi — yopiladi.
	if c.cust != "" {
		c.a.logout(c.cust)
	}
}

// ---------- kirish ----------

func (c *chain) login() error {
	acc := c.cfg.Accounts
	mij := acc["mijoz"]
	if mij.Password == "" {
		return errors.New("mijoz paroli config.json'da yo'q — `shaddiy tayyorla`")
	}
	var o outcome
	if err := c.a.call("POST", "/auth/login", "", map[string]string{"login": mij.Phone, "password": mij.Password}, &o); err != nil {
		return fmt.Errorf("mijoz kirishi: %w", err)
	}
	if c.cust = o.access(); c.cust == "" {
		return errors.New("mijoz: sessiya ochilmadi")
	}
	c.ok("mijoz (%s) kirdi — parol", mij.Phone)

	for _, s := range []struct {
		key, client, who string
		tok              *string
	}{
		// Merchant: Windows panel klienti (ochiq refresh ruxsat etilgan).
		{"merchant", "merchant-desktop", "restoran egasi (Merchant panel)", &c.mer},
		{"kuryer", "ondex-go", "kuryer (OnDexGO)", &c.cour},
		{"ofitsiant", "ondex-pro", "ofitsiant (OnDexPro)", &c.waiter},
	} {
		a := acc[s.key]
		tok, reused, err := c.staff(&a, s.client)
		acc[s.key] = a
		if err != nil {
			return fmt.Errorf("%s kirishi: %w", s.who, err)
		}
		*s.tok = tok
		how := "kod"
		if reused {
			how = "saqlangan sessiya"
		}
		c.ok("%s (%s) kirdi — %s", s.who, a.Phone, how)
	}
	return nil
}

// staff — xodim ilovalari kirishi. Avval saqlangan sessiya yangilanadi
// (refresh) — kod so'ralmaydi: raqamga kuniga 10 ta kod limiti bor. Bo'lmasa
// QA qutisidan kod -> (merchant: TOTP), sessiya keyingi yugurish uchun saqlanadi.
// Klient ochiq refresh'ga ruxsat bergan bo'lishi SHART (merchant-web emas:
// uning tokeni ochiq refresh'ga kelsa server sessiyani o'g'irlik deb yopadi).
func (c *chain) staff(acc *shaddiy.Account, client string) (string, bool, error) {
	key := acc.Phone + "|" + client
	if rt := c.cfg.Sessions[key]; rt != "" {
		var o outcome
		err := c.a.call("POST", "/v2/auth/token/refresh", "", map[string]string{"refresh_token": rt}, &o)
		if err == nil && o.access() != "" {
			c.keep(key, o.refresh())
			return o.access(), true, nil
		}
		c.keep(key, "")
	}
	code, err := c.a.code(acc.Phone)
	if err != nil {
		return "", false, err
	}
	var o outcome
	if err := c.a.call("POST", "/v2/auth/merchant/otp/verify", "", map[string]string{"phone": acc.Phone, "code": code,
		"client_id": client, "device_name": "Shaddiy zanjir"}, &o); err != nil {
		return "", false, err
	}
	fin, err := c.a.mfa(&o, acc)
	if err != nil {
		return "", false, err
	}
	c.keep(key, fin.refresh())
	return fin.access(), false, nil
}

// keep — refresh tokenni DARHOL saqlaydi (aylanadi: eskisi endi yaroqsiz).
func (c *chain) keep(key, refresh string) {
	if c.cfg.Sessions == nil {
		c.cfg.Sessions = map[string]string{}
	}
	if refresh == "" {
		delete(c.cfg.Sessions, key)
	} else {
		c.cfg.Sessions[key] = refresh
	}
	if err := shaddiy.SaveConfig(c.cfg, c.cfgPath); err != nil {
		fmt.Println("  ! sessiya saqlanmadi:", err)
	}
}

// prepare — restoran, kuryer va taom ma'lumotlari.
func (c *chain) prepare() error {
	var me struct {
		EntityID string `json:"entity_id"`
	}
	if err := c.a.call("GET", "/me", c.mer, nil, &me); err != nil || me.EntityID == "" {
		return fmt.Errorf("restoran ID: %v", err)
	}
	c.rid = me.EntityID
	if err := c.a.call("GET", "/me", c.cour, nil, &me); err != nil || me.EntityID == "" {
		return fmt.Errorf("kuryer ID: %v", err)
	}
	c.courierID = me.EntityID
	var w struct {
		RestaurantID string `json:"restaurant_id"`
	}
	if err := c.a.call("GET", "/waiter/me", c.waiter, nil, &w); err != nil {
		return fmt.Errorf("ofitsiant: %w", err)
	}
	if w.RestaurantID != c.rid {
		return fmt.Errorf("ofitsiant boshqa restoranda: %s (test restoran %s)", w.RestaurantID, c.rid)
	}
	var rest map[string]any
	if err := c.a.call("GET", "/restaurants/"+c.rid, c.cust, nil, &rest); err != nil {
		return fmt.Errorf("mijoz test restoranni ko'rmayapti: %w", err)
	}
	c.lat, c.lng = num(rest, "lat"), num(rest, "lng")
	if c.lat == 0 || c.lng == 0 {
		return fmt.Errorf("test restoranning joylashuvi yo'q: %v", rest)
	}
	if err := c.a.menu(c.mer, c.rid); err != nil { // test menyu sotuvda bo'lsin
		return err
	}
	var products []map[string]any
	if err := c.a.call("GET", "/restaurants/"+c.rid+"/products", c.mer, nil, &products); err != nil {
		return fmt.Errorf("menyu: %w", err)
	}
	for _, p := range products {
		if num(p, "price_tiyin") > 0 && p["available"] != false {
			c.product, c.productName = str(p, "id"), str(p, "name")
			break
		}
	}
	if c.product == "" {
		return errors.New("test restoranda sotuvdagi taom yo'q — `shaddiy tayyorla`")
	}
	c.restName = str(rest, "name")
	c.ok("test restoran %q, kuryer va ofitsiant shu restoranda; taom %q", c.restName, c.productName)
	return nil
}

// ---------- yetkazish ----------

// panelOrigins — brauzer panellari Origin yuboradi, CLI yubormaydi. 2026-11-30:
// prod ALLOWED_ORIGINS'da merchant/admin yo'q edi — web panel jonli xabarni
// umuman olmasdi, zanjir esa yashil edi. Endi shu ham tekshiriladi.
func (c *chain) panelOrigins() {
	for _, origin := range []string{"https://merchant.ondex.uz", "https://admin.ondex.uz"} {
		if err := c.originCheck(origin); err != nil {
			c.fail("web panel jonli kanali (%s): %v", origin, err)
		} else {
			c.ok("web panel jonli kanali ulanadi (%s)", origin)
		}
	}
}

// courierShift — kuryer liniyaga chiqadi (telefonda yoki API orqali).
func (c *chain) courierShift() error {
	if c.phone != nil {
		// Test restoran Chustda, sinov telefoni esa boshqa shaharda bo'lishi
		// mumkin: dispatch kuryerni restorandan 7 km ichida qidiradi va
		// telefonning haqiqiy GPS'i bilan taklif umuman kelmaydi (2026-11-30
		// 23:05). Shuning uchun telefon liniyaga chiqishidan OLDIN joylashuv
		// restoran yoniga yoziladi; keyingi haqiqiy GPS nuqtalari "teleport"
		// himoyasida ~1 daqiqa rad etiladi (logda WARN) — taklif shu oraliqda.
		if km := c.courierDistanceKM(); km > 7 {
			if err := c.a.call("POST", "/couriers/"+c.courierID+"/location", c.cour,
				map[string]float64{"lat": c.lat, "lng": c.lng}, nil); err != nil {
				c.fail("telefon restorandan %.0f km uzoqda va joylashuvni restoran yoniga qo'yib bo'lmadi (%v) — "+
					"taklif kelmaydi; test restoranni sinov joyiga ko'chirish kerak", km, err)
			} else {
				c.note("telefon restorandan %.0f km uzoqda — sinov uchun kuryer joylashuvi restoran yoniga qo'yildi", km)
			}
		}
		if err := c.phone.courierOnline(); err != nil {
			return fmt.Errorf("telefon (OnDexGO): %w", err)
		}
		if err := c.until(15*time.Second, func() (bool, error) {
			var k map[string]any
			err := c.a.call("GET", "/couriers/"+c.courierID, c.cour, nil, &k)
			return k["available"] == true, err
		}); err != nil {
			return errors.New("telefonda liniyaga chiqildi, lekin serverda kuryer bo'sh emas")
		}
		c.ok("telefon: OnDexGO'da \"Liniyaga chiqish\" bosildi — serverda kuryer liniyada")
		return nil
	}
	if err := c.a.call("POST", "/couriers/"+c.courierID+"/location", c.cour,
		map[string]float64{"lat": c.lat, "lng": c.lng}, nil); err != nil {
		c.note("kuryer joylashuvi qabul qilinmadi (%v) — oxirgi joylashuvi bilan davom", err)
	}
	if err := c.a.call("POST", "/couriers/"+c.courierID+"/available", c.cour, map[string]bool{"available": true}, nil); err != nil {
		return fmt.Errorf("kuryer liniyaga chiqmadi: %w", err)
	}
	c.ok("kuryer liniyada (restoran yonida)")
	return nil
}

func (c *chain) delivery() error {
	mf, err := c.listen("restoran", c.mer)
	if err != nil {
		return err
	}
	kf, err := c.listen("kuryer", c.cour)
	if err != nil {
		return err
	}
	cf, err := c.listen("mijoz", c.cust)
	if err != nil {
		return err
	}
	c.ok("jonli kanal (WebSocket) ulandi: restoran, kuryer, mijoz")
	c.panelOrigins()
	if err := c.courierShift(); err != nil {
		return err
	}

	if err := c.a.call("POST", "/me/address", c.cust, map[string]any{"lat": c.lat + 0.003, "lng": c.lng + 0.003,
		"text": "Shaddiy QA manzili (sinov)"}, nil); err != nil {
		return fmt.Errorf("mijoz manzili: %w", err)
	}
	items := []map[string]any{{"product_id": c.product, "qty": 1}}
	var q map[string]any
	if err := c.a.call("POST", "/restaurants/"+c.rid+"/quote", c.cust, map[string]any{"items": items}, &q); err != nil {
		return fmt.Errorf("narxlash: %w", err)
	}
	c.ok("narx: jami %s, yetkazish %s", som(q, "total_tiyin"), som(q, "delivery_fee_tiyin"))

	var o map[string]any
	if err := c.a.call("POST", "/orders", c.cust, map[string]any{"items": items, "payment_method": "cash",
		"idempotency_key":      fmt.Sprintf("zanjir-%d", time.Now().UnixNano()),
		"expected_total_tiyin": num(q, "total_tiyin")}, &o); err != nil {
		return fmt.Errorf("buyurtma berish: %w", err)
	}
	id := str(o, "id")
	c.created = append(c.created, id)
	if str(o, "status") != "created" || num(o, "total_tiyin") != num(q, "total_tiyin") {
		return fmt.Errorf("buyurtma noto'g'ri: holat %v, jami %v (narx %v)", o["status"], o["total_tiyin"], q["total_tiyin"])
	}
	c.ok("mijoz buyurtma berdi: #%v, naqd, %s", o["order_number"], som(o, "total_tiyin"))

	if mf.wait(20*time.Second, isEvent("new_order", id)) == nil {
		return errors.New("restoran paneliga \"new_order\" jonli xabari kelmadi")
	}
	c.ok("restoran paneliga yangi buyurtma jonli keldi")

	if err := c.move(c.mer, id, "accepted", 5); err != nil {
		return err
	}
	c.ok("restoran qabul qildi (5 daqiqa) — kuryer qidiruvi boshlandi")

	if c.phone != nil {
		return c.deliveryOnPhone(id, kf, cf)
	}
	var offerSeen bool
	err = c.until(90*time.Second, func() (bool, error) {
		var r struct {
			Offer map[string]any `json:"offer"`
		}
		if err := c.a.call("GET", "/couriers/"+c.courierID+"/offer", c.cour, nil, &r); err != nil {
			return false, err
		}
		offerSeen = r.Offer != nil && str(r.Offer, "order_id") == id
		return offerSeen, nil
	})
	if err != nil || !offerSeen {
		return fmt.Errorf("kuryerga 90 soniyada taklif kelmadi (%v)", err)
	}
	ws := "WebSocket ham"
	if kf.wait(5*time.Second, isEvent("offer", id)) == nil {
		ws = "WebSocket'da YO'Q, faqat API'da"
	}
	c.ok("kuryerga taklif keldi (%s)", ws)

	if err := c.a.call("POST", "/couriers/"+c.courierID+"/respond", c.cour,
		map[string]any{"order_id": id, "accepted": true}, nil); err != nil {
		return fmt.Errorf("kuryer taklifni qabul qila olmadi: %w", err)
	}
	if err := c.until(20*time.Second, func() (bool, error) {
		var x map[string]any
		err := c.a.call("GET", "/orders/"+id, c.cust, nil, &x)
		return str(x, "courier_id") == c.courierID, err
	}); err != nil {
		return errors.New("kuryer buyurtmaga biriktirilmadi")
	}
	c.ok("kuryer qabul qildi va buyurtmaga biriktirildi")

	for _, s := range []struct{ tok, to, who string }{
		{c.mer, "preparing", "restoran: tayyorlanmoqda"},
		{c.mer, "ready", "restoran: tayyor"},
		{c.cour, "picked_up", "kuryer: olib ketdi"},
		{c.cour, "delivered", "kuryer: yetkazdi"},
	} {
		if err := c.move(s.tok, id, s.to, 0); err != nil {
			return err
		}
		c.ok("%s", s.who)
	}
	var fin map[string]any
	if err := c.a.call("GET", "/orders/"+id, c.cust, nil, &fin); err != nil || str(fin, "status") != "delivered" {
		return fmt.Errorf("mijozda yakuniy holat %v (%v)", fin["status"], err)
	}
	c.ok("mijoz ko'radi: yetkazildi")
	if cf.wait(5*time.Second, func(m map[string]any) bool { return len(m) > 0 }) != nil {
		c.ok("mijozga jonli xabarlar keldi: %s", cf.types())
	} else {
		c.note("mijozning jonli kanaliga xabar kelmadi (push/bildirishnoma orqali)")
	}
	if err := c.a.call("POST", "/couriers/"+c.courierID+"/available", c.cour, map[string]bool{"available": false}, nil); err == nil {
		c.ok("kuryer liniyadan chiqdi")
	}
	return nil
}

// ---------- stol (QR) ----------

func (c *chain) dineIn() error {
	token, label, err := c.table()
	if err != nil {
		return err
	}
	c.ok("stol %q QR kodi olindi", label)

	mf, err := c.listen("restoran", c.mer)
	if err != nil {
		return err
	}
	wf, err := c.listen("ofitsiant", c.waiter)
	if err != nil {
		return err
	}
	var res map[string]any
	if err := c.a.call("GET", "/tables/resolve?token="+token, c.cust, nil, &res); err != nil {
		return fmt.Errorf("mijoz QR ni ochdi: %w", err)
	}
	if str(res, "restaurant_id") != c.rid {
		return fmt.Errorf("QR boshqa restoranni ochdi: %v", res)
	}
	c.ok("mijoz QR ni skanerladi — test restoran stoli ochildi")

	items := []map[string]any{{"product_id": c.product, "qty": 1}}
	var q map[string]any
	if err := c.a.call("POST", "/restaurants/"+c.rid+"/quote", c.cust, map[string]any{"items": items, "dine_in": true}, &q); err != nil {
		return fmt.Errorf("narxlash: %w", err)
	}
	if num(q, "delivery_fee_tiyin") != 0 {
		return fmt.Errorf("stolda yetkazish haqi olinmoqda: %s", som(q, "delivery_fee_tiyin"))
	}
	var o map[string]any
	if err := c.a.call("POST", "/orders", c.cust, map[string]any{"items": items, "table_token": token, "party_size": 2,
		"payment_method": "cash", "idempotency_key": fmt.Sprintf("zanjir-stol-%d", time.Now().UnixNano())}, &o); err != nil {
		return fmt.Errorf("stol buyurtmasi: %w", err)
	}
	id := str(o, "id")
	c.created = append(c.created, id)
	if str(o, "type") != "dine_in" || num(o, "delivery_fee_tiyin") != 0 {
		return fmt.Errorf("stol buyurtmasi noto'g'ri: tur %v, yetkazish %v", o["type"], o["delivery_fee_tiyin"])
	}
	c.ok("mijoz stoldan buyurtma berdi: #%v, %s, yetkazish haqisiz", o["order_number"], som(o, "total_tiyin"))

	if m := mf.wait(20*time.Second, isEvent("new_order", id)); m == nil || str(m, "order_type") != "dine_in" {
		return errors.New("restoran paneliga stol buyurtmasi (new_order, dine_in) jonli kelmadi")
	}
	c.ok("restoran paneliga stol buyurtmasi jonli keldi")

	if err := c.move(c.mer, id, "accepted", 10); err != nil {
		return err
	}
	var x map[string]any
	if err := c.a.call("GET", "/orders/"+id, c.mer, nil, &x); err != nil {
		return err
	}
	if str(x, "courier_id") != "" || str(x, "dispatch_state") != "" {
		return fmt.Errorf("stol buyurtmasiga kuryer qidirildi: %v / %v", x["courier_id"], x["dispatch_state"])
	}
	c.ok("restoran qabul qildi — kuryer CHAQIRILMADI (to'g'ri)")

	if err := c.move(c.mer, id, "preparing", 0); err != nil {
		return err
	}
	var ae *apiErr
	if err := c.a.call("POST", "/waiter/orders/"+id+"/claim", c.waiter, nil, nil); !errors.As(err, &ae) || ae.Status != http.StatusConflict {
		return fmt.Errorf("tayyor bo'lmagan buyurtmani ofitsiant olishi rad etilmadi: %v", err)
	}
	c.ok("restoran: tayyorlanmoqda (ofitsiant hali ololmaydi — to'g'ri)")
	if err := c.move(c.mer, id, "ready", 0); err != nil {
		return err
	}
	c.ok("restoran: tayyor")
	if wf.wait(15*time.Second, func(m map[string]any) bool {
		return str(m, "type") == "order_status" && str(m, "order_id") == id && str(m, "status") == "ready"
	}) == nil {
		return errors.New("ofitsiant ilovasiga \"tayyor\" jonli xabari kelmadi")
	}
	c.ok("ofitsiant ilovasiga \"tayyor\" jonli keldi")
	if c.phone != nil {
		return c.dineInOnPhone(id)
	}

	var list []map[string]any
	if err := c.a.call("GET", "/waiter/orders", c.waiter, nil, &list); err != nil {
		return err
	}
	if !hasID(list, id) {
		return errors.New("buyurtma ofitsiant ro'yxatida yo'q")
	}
	var cl map[string]any
	if err := c.a.call("POST", "/waiter/orders/"+id+"/claim", c.waiter, nil, &cl); err != nil {
		return fmt.Errorf("ofitsiant \"Olaman\": %w", err)
	}
	if cl["mine"] != true {
		return fmt.Errorf("ofitsiant olgani belgilanmadi: %v", cl)
	}
	c.ok("ofitsiant \"Olaman\" bosdi — buyurtma unga biriktirildi")
	if err := c.move(c.waiter, id, "served", 0); err != nil {
		return err
	}
	c.ok("ofitsiant stolga olib bordi")
	var fin map[string]any
	if err := c.a.call("GET", "/orders/"+id, c.cust, nil, &fin); err != nil || str(fin, "status") != "served" {
		return fmt.Errorf("mijozda yakuniy holat %v (%v)", fin["status"], err)
	}
	c.ok("mijoz ko'radi: stolga keltirildi")
	return nil
}

// table — test restoranning "QA-1" stoli (yo'q bo'lsa yaratiladi).
func (c *chain) table() (token, label string, err error) {
	var list []map[string]any
	if err := c.a.call("GET", "/restaurants/"+c.rid+"/tables", c.mer, nil, &list); err != nil {
		return "", "", fmt.Errorf("stollar: %w", err)
	}
	for _, t := range list {
		if str(t, "label") == "QA-1" && t["active"] != false && str(t, "qr_token") != "" {
			return str(t, "qr_token"), str(t, "display_label"), nil
		}
	}
	var t map[string]any
	if err := c.a.call("POST", "/restaurants/"+c.rid+"/tables", c.mer,
		map[string]any{"label": "QA-1", "zone": "Shaddiy", "kind": "table", "capacity": 2}, &t); err != nil {
		return "", "", fmt.Errorf("stol yaratish: %w", err)
	}
	if str(t, "qr_token") == "" {
		return "", "", errors.New("yangi stolda QR token yo'q")
	}
	return str(t, "qr_token"), str(t, "display_label"), nil
}

// ---------- yordamchilar ----------

func (c *chain) move(tok, id, to string, prep int) error {
	body := map[string]any{"to": to}
	if prep > 0 {
		body["preparation_minutes"] = prep
	}
	var o map[string]any
	if err := c.a.call("POST", "/orders/"+id+"/transition", tok, body, &o); err != nil {
		return fmt.Errorf("%q ga o'tish: %w", to, err)
	}
	if str(o, "status") != to {
		return fmt.Errorf("%q ga o'tmadi: holat %v", to, o["status"])
	}
	return nil
}

func (c *chain) until(d time.Duration, f func() (bool, error)) error {
	deadline := time.Now().Add(d)
	var last error
	for time.Now().Before(deadline) {
		done, err := f()
		if done {
			return nil
		}
		last = err
		select {
		case <-c.a.ctx.Done():
			return c.a.ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if last == nil {
		last = errors.New("vaqt tugadi")
	}
	return last
}

// feed — bitta tomonning jonli (WebSocket) xabarlari.
type feed struct {
	name string
	conn *websocket.Conn
	mu   sync.Mutex
	msgs []map[string]any
}

func (c *chain) listen(name, tok string) (*feed, error) {
	var tk struct {
		Ticket string `json:"ticket"`
	}
	if err := c.a.call("POST", "/ws/ticket", tok, map[string]any{}, &tk); err != nil || tk.Ticket == "" {
		return nil, fmt.Errorf("%s: WebSocket bileti: %v", name, err)
	}
	url := "ws" + strings.TrimPrefix(c.a.base, "http") + "/ws?ticket=" + tk.Ticket
	h := http.Header{"User-Agent": {"Shaddiy-QA/1"}}
	conn, res, err := websocket.DefaultDialer.DialContext(c.a.ctx, url, h)
	if res != nil && res.Body != nil {
		_ = res.Body.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("%s: WebSocket ulanmadi: %w", name, err)
	}
	f := &feed{name: name, conn: conn}
	go func() {
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				f.mu.Lock()
				f.msgs = append(f.msgs, m)
				f.mu.Unlock()
			}
		}
	}()
	c.feeds = append(c.feeds, f)
	time.Sleep(time.Second) // serverda ro'yxatga olinsin
	return f, nil
}

func (f *feed) wait(d time.Duration, pred func(map[string]any) bool) map[string]any {
	deadline := time.Now().Add(d)
	for {
		f.mu.Lock()
		for _, m := range f.msgs {
			if pred(m) {
				f.mu.Unlock()
				return m
			}
		}
		f.mu.Unlock()
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (f *feed) types() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, m := range f.msgs {
		if t := str(m, "type"); t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return strings.Join(out, ", ")
}

func isEvent(typ, orderID string) func(map[string]any) bool {
	return func(m map[string]any) bool { return str(m, "type") == typ && str(m, "order_id") == orderID }
}

func hasID(list []map[string]any, id string) bool {
	for _, x := range list {
		if str(x, "id") == id {
			return true
		}
	}
	return false
}

func str(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func num(m map[string]any, k string) float64 {
	if v, ok := m[k].(float64); ok {
		return v
	}
	return 0
}

func som(m map[string]any, k string) string {
	return fmt.Sprintf("%.0f so'm", num(m, k)/100)
}
