package main

// `shaddiy zanjir -telefon` (ONDEXECOSY-535): kuryer va ofitsiant qadamlari
// telefondagi HAQIQIY OnDexGO/OnDexPro ilovasida bosiladi; har bosishdan
// keyin natija serverdan (API) tekshiriladi va skrinshot hisobotga yoziladi.
// Mijoz va restoran qadamlari API orqali (ular kompyuter/telefon ekranisiz).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"chustapp/internal/tools/shaddiy"
)

type phoneSide struct {
	ctx     context.Context
	c       *chain
	dev     *shaddiy.ADB
	goApp   *shaddiy.Explorer
	proApp  *shaddiy.Explorer
	restore func()
	dir     string
	shots   int
}

func (c *chain) attachPhone(ctx context.Context) (*phoneSide, error) {
	serial, err := pickDevice(ctx, c.cfg)
	if err != nil {
		return nil, err
	}
	dev := &shaddiy.ADB{Bin: c.cfg.ADB, Serial: serial}
	dir := filepath.Join(c.cfg.Output(), time.Now().Format("2006-01-02_150405")+"-zanjir")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	p := &phoneSide{ctx: ctx, c: c, dev: dev, restore: dev.Prepare(ctx), dir: dir}
	for _, t := range shaddiy.Targets(c.cfg) {
		x := &shaddiy.Explorer{Dev: dev, App: t.App, Pace: 1200 * time.Millisecond, Control: shaddiy.NewControl(),
			OnStep: func(s shaddiy.Step) {
				fmt.Printf("      📱 %s %s %s\n", s.App, s.Action, s.Target)
			},
			Shot: func(n string) string { return filepath.Join(dir, n+".png") }}
		switch t.Key {
		case "go":
			p.goApp = x
		case "pro":
			p.proApp = x
		}
	}
	if p.goApp == nil || p.proApp == nil {
		p.close()
		return nil, errors.New("sozlamada OnDexGO/OnDexPro yo'q")
	}
	fmt.Printf("📱 telefon %s — skrinshotlar: %s\n", serial, dir)
	return p, nil
}

func (p *phoneSide) close() {
	if p.restore != nil {
		p.restore()
	}
}

// shot — hisobot skrinshoti (tartib raqami bilan).
func (p *phoneSide) shot(x *shaddiy.Explorer, name string) {
	p.shots++
	x.Snapshot(p.ctx, fmt.Sprintf("%02d-%s", p.shots, name))
}

func (p *phoneSide) codes() shaddiy.Codes { return p.c.a.codes }

// openAsQA — ilovani ochadi va u AYNAN QA akkauntida ekanini tekshiradi
// (ekranda test restoran nomi). 2026-11-30: telefondagi OnDexGO egasining
// qo'lda sinovidan qolgan Book Cafe kuryeriga kirgan edi — Shaddiy bilmasdan
// HAQIQIY kuryerni liniyaga chiqardi. Endi begona akkauntda hech narsa
// bosilmaydi: egasi rozi bo'lsa (accept_clear_data) ma'lumot tozalanib QA
// bilan kiriladi, aks holda to'xtaydi.
func (p *phoneSide) openAsQA(x *shaddiy.Explorer, account string) error {
	for attempt := 0; attempt < 2; attempt++ {
		if err := x.Open(p.ctx, p.c.cfg.Accounts[account], p.codes()); err != nil {
			return fmt.Errorf("ochish/kirish: %w", err)
		}
		if _, err := x.WaitElement(p.ctx, 20*time.Second, p.c.restName); err == nil {
			return nil
		}
		if attempt > 0 || !p.c.cfg.AcceptClearData {
			return fmt.Errorf("%s ilovasi QA akkauntida emas (ekranda %q yo'q) — begona akkauntda ishlanmaydi; "+
				"ilovadan chiqing yoki config.json'da \"accept_clear_data\": true", x.App.Name, p.c.restName)
		}
		p.c.note("%s boshqa akkauntda — ma'lumot tozalanib QA akkaunti bilan kiriladi", x.App.Name)
		if err := p.dev.ClearData(p.ctx, x.App.Package); err != nil {
			return err
		}
	}
	return nil
}

// ---------- kuryer (OnDexGO) ----------

func (p *phoneSide) courierOnline() error {
	x := p.goApp
	if err := p.openAsQA(x, "kuryer"); err != nil {
		return err
	}
	e, err := x.WaitElement(p.ctx, 25*time.Second, "Liniyaga chiqish", "Liniyadan chiqish")
	if err != nil {
		return err
	}
	// Ekran "Liniyada", server esa yo'q (boshqa joydan chiqarilgan; eski
	// OnDexGO buni bilmasdi — 2026-11-30). Avval o'chirib, keyin yoqamiz.
	if strings.Contains(strings.ToLower(e.Label), "liniyadan chiqish") && !p.c.courierAvailable() {
		p.c.note("telefonda holat eskirgan: ekranda \"Liniyada\", serverda yo'q — qayta ulanadi")
		if err := x.TapOn(p.ctx, powerButton(e, x.ScreenWidth(p.ctx)), "Liniyadan chiqish"); err != nil {
			return err
		}
		if e, err = x.WaitElement(p.ctx, 15*time.Second, "Liniyaga chiqish"); err != nil {
			return err
		}
	}
	if strings.Contains(strings.ToLower(e.Label), "liniyaga chiqish") {
		if err := x.TapOn(p.ctx, powerButton(e, x.ScreenWidth(p.ctx)), "Liniyaga chiqish"); err != nil {
			return err
		}
		if _, err := x.WaitElement(p.ctx, 15*time.Second, "Liniyadan chiqish"); err != nil {
			return fmt.Errorf("liniyaga chiqilmadi: %w", err)
		}
	}
	p.shot(x, "go-liniyada")
	return nil
}

// powerButton — quvvat tugmasi. Eski OnDexGO build'ida (container: true
// tuzatishidan oldin) uning yorlig'i butun sarlavha bilan bitta tugunga
// qo'shilgan: markaz bosilsa hech narsa bo'lmaydi, tugma esa chap chetdagi
// doira — tugun balandligidagi chap kvadratning markazi bosiladi.
func powerButton(e shaddiy.Element, width int) shaddiy.Element {
	b := e.Bounds
	if width <= 0 || b.X2-b.X1 < width*6/10 {
		return e
	}
	h := b.Y2 - b.Y1
	e.Bounds = shaddiy.Rect{X1: b.X1, Y1: b.Y1, X2: b.X1 + h, Y2: b.Y2}
	return e
}

// slide — slayderni surib, `done` bajarilguncha (3 urinish) kutadi.
func (p *phoneSide) slide(x *shaddiy.Explorer, label string, done func() bool) error {
	for attempt := 0; attempt < 3; attempt++ {
		e, err := x.WaitElement(p.ctx, 40*time.Second, label)
		if err != nil {
			return err
		}
		if err := x.SlideOn(p.ctx, e, label, attempt, x.ScreenWidth(p.ctx)); err != nil {
			return err
		}
		if p.c.until(8*time.Second, func() (bool, error) { return done(), nil }) == nil {
			return nil
		}
		// Surishdan keyin tasdiq oynasi chiqqan bo'lishi mumkin (naqd pul).
		if b, err := x.WaitElement(p.ctx, 2*time.Second, "naqd oldim", "Tasdiqlash", "Ha,"); err == nil {
			_ = x.TapOn(p.ctx, b, b.Label)
			if p.c.until(8*time.Second, func() (bool, error) { return done(), nil }) == nil {
				return nil
			}
		}
	}
	return fmt.Errorf("%q surildi, lekin natija bo'lmadi", label)
}

// courierAvailable — serverda kuryer liniyadami.
func (c *chain) courierAvailable() bool {
	var k map[string]any
	_ = c.a.call("GET", "/couriers/"+c.courierID, c.cour, nil, &k)
	return k["available"] == true
}

func (c *chain) status(id string) string {
	var o map[string]any
	_ = c.a.call("GET", "/orders/"+id, c.cust, nil, &o)
	return str(o, "status")
}

func (c *chain) deliveryOnPhone(id string, kf, cf *feed) error {
	p := c.phone
	x := p.goApp
	e, err := x.WaitElement(p.ctx, 90*time.Second, "Qabul qilish ·")
	if err != nil {
		return fmt.Errorf("telefonda taklif ko'rinmadi: %w", err)
	}
	p.shot(x, "go-taklif")
	c.ok("telefon: OnDexGO'da taklif chiqdi (WebSocket: %v)", kf.wait(time.Second, isEvent("offer", id)) != nil)
	if err := x.TapOn(p.ctx, e, "Qabul qilish"); err != nil {
		return err
	}
	if err := c.until(20*time.Second, func() (bool, error) {
		var o map[string]any
		err := c.a.call("GET", "/orders/"+id, c.cust, nil, &o)
		return str(o, "courier_id") == c.courierID, err
	}); err != nil {
		return errors.New("telefonda \"Qabul qilish\" bosildi, lekin kuryer biriktirilmadi")
	}
	p.shot(x, "go-qabul")
	c.ok("telefon: kuryer \"Qabul qilish\" bosdi — serverda biriktirildi")

	if err := p.slide(x, "Yetib keldim", func() bool {
		_, err := x.WaitElement(p.ctx, time.Second, "tayyorlamoqda", "Buyurtma olindi")
		return err == nil
	}); err != nil {
		return err
	}
	p.shot(x, "go-yetib-keldi")
	c.ok("telefon: \"Yetib keldim\" surildi — taom kutilmoqda")

	for _, to := range []string{"preparing", "ready"} {
		if err := c.move(c.mer, id, to, 0); err != nil {
			return err
		}
	}
	c.ok("restoran: tayyorlanmoqda → tayyor")

	if err := p.slide(x, "Buyurtma olindi", func() bool { return c.status(id) == "picked_up" }); err != nil {
		return err
	}
	p.shot(x, "go-olindi")
	c.ok("telefon: \"Buyurtma olindi\" surildi — serverda olib ketildi")

	if err := p.slide(x, "Mijozga yetkazdim", func() bool { return c.status(id) == "delivered" }); err != nil {
		return err
	}
	p.shot(x, "go-yetkazdi")
	c.ok("telefon: \"Mijozga yetkazdim\" surildi — serverda yetkazildi")
	c.ok("mijozga jonli xabarlar: %s", cf.types())

	if e, err := x.WaitElement(p.ctx, 15*time.Second, "Liniyadan chiqish"); err == nil {
		_ = x.TapOn(p.ctx, powerButton(e, x.ScreenWidth(p.ctx)), "Liniyadan chiqish")
		c.ok("telefon: kuryer liniyadan chiqdi")
	}
	return nil
}

// ---------- ofitsiant (OnDexPro) ----------

func (c *chain) dineInOnPhone(id string) error {
	p := c.phone
	x := p.proApp
	if err := p.openAsQA(x, "ofitsiant"); err != nil {
		return fmt.Errorf("telefon (OnDexPro): %w", err)
	}
	// Ilova oxirgi ochiq bo'limda ochiladi (masalan "Xabarlar") — avval
	// pastki paneldagi "Buyurtmalar".
	if tab, err := x.WaitElement(p.ctx, 15*time.Second, "Buyurtmalar"); err == nil && tab.Clickable {
		if err := x.TapOn(p.ctx, tab, "Buyurtmalar"); err != nil {
			return err
		}
	}
	e, err := x.WaitElement(p.ctx, 60*time.Second, "Olaman")
	if err != nil {
		return fmt.Errorf("telefonda tayyor buyurtma (\"Olaman\") ko'rinmadi: %w", err)
	}
	p.shot(x, "pro-tayyor")
	if err := x.TapOn(p.ctx, e, "Olaman"); err != nil {
		return err
	}
	if err := c.until(15*time.Second, func() (bool, error) {
		var o map[string]any
		err := c.a.call("GET", "/orders/"+id, c.mer, nil, &o)
		return str(o, "waiter_id") != "" || str(o, "waiter_name") != "", err
	}); err != nil {
		return errors.New("telefonda \"Olaman\" bosildi, lekin serverda ofitsiant biriktirilmadi")
	}
	c.ok("telefon: ofitsiant \"Olaman\" bosdi — serverda biriktirildi")

	e, err = x.WaitElement(p.ctx, 20*time.Second, "Olib bordim")
	if err != nil {
		return err
	}
	if err := x.TapOn(p.ctx, e, "Olib bordim"); err != nil {
		return err
	}
	e, err = x.WaitElement(p.ctx, 10*time.Second, "Ha, olib bordim")
	if err != nil {
		return err
	}
	p.shot(x, "pro-tasdiq")
	if err := x.TapOn(p.ctx, e, "Ha, olib bordim"); err != nil {
		return err
	}
	if err := c.until(15*time.Second, func() (bool, error) { return c.status(id) == "served", nil }); err != nil {
		return errors.New("telefonda \"Ha, olib bordim\" bosildi, lekin serverda holat served emas")
	}
	p.shot(x, "pro-yetkazildi")
	c.ok("telefon: \"Olib bordim\" tasdiqlandi — mijozda: stolga keltirildi")
	return nil
}
