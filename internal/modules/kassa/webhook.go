package kassa

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // Poster imzo algoritmi (hujjat): md5, tanlov bizda emas
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ┌─ POSTER WEBHOOK'LARI (ONDEXECOSY-684) ───────────────────────────────┐
// Webhook faqat OnDex'ning Poster ILOVASI orqali keladi (shaxsiy tokenda
// yo'q): ilova dasturchi kabinetida ochiladi, webhook manzili va voqealar
// o'sha yerda tanlanadi, restoran ilovani o'z akkauntiga o'rnatadi (OAuth).
//
//  1. Qabul: imzo (md5, ilova siri) tekshiriladi, voqea kassa.poster_event
//     ga yoziladi (takror - e'tiborsiz) va DARHOL 200 qaytariladi. Poster
//     200 olmasa 2 kun qayta yuboradi, 50% dan ko'p javobsiz bo'lsa
//     yuborishni to'xtatadi - shuning uchun qabul hech qachon og'ir ish
//     qilmaydi.
//  2. Ishlov: ProcessWebhooks navbatdagi voqealarni akkaunt bo'yicha
//     guruhlaydi va mavjud sinxronni SHU restoran uchun darhol ishga
//     tushiradi (chek -> buyurtmalar + kassa sotuvlari, menyu -> menyu).
//     Davriy sinxron zaxira bo'lib qoladi: webhook yo'qolsa ham ma'lumot
//     baribir yetib keladi.
// └──────────────────────────────────────────────────────────────────────┘

// PosterApp — OnDex'ning Poster ilovasi. nil = OAuth va webhook o'chiq.
type PosterApp struct {
	ID     string
	Secret string
	// RedirectURI — Poster ilova sozlamasidagi manzil bilan AYNAN bir xil.
	RedirectURI string
	// AuthBase — bo'sh = https://{account}.joinposter.com. Testlarda soxta server.
	AuthBase string
	// AuthorizeURL — bo'sh = https://joinposter.com/api/auth.
	AuthorizeURL string
}

// WebhookEvent — Poster'dan kelgan bitta voqea.
type WebhookEvent struct {
	ID            int64
	Account       string
	AccountNumber string
	Object        string
	ObjectID      string
	Action        string
	Data          string
	SentAt        time.Time
	ReceivedAt    time.Time
}

// Webhook voqea turlari (Poster hujjati: "object").
const (
	ObjTransaction   = "transaction"
	ObjIncomingOrder = "incoming_order"
	ObjApplication   = "application"
)

var menuObjects = map[string]bool{"product": true, "dish": true, "category": true, "workshop": true}

var (
	// ErrSignature — imzo mos emas (soxta yoki boshqa ilova siri).
	ErrSignature = errors.New("webhook imzosi noto'g'ri")
	// ErrNoApp — OnDex Poster ilovasi sozlanmagan.
	ErrNoApp = errors.New("Poster ilovasi OnDex tomonida sozlanmagan")
)

const maxWebhookData = 4000

// rawText — JSON qiymatining imzo uchun matni: satr - o'zi, son - yozilishi.
func rawText(r json.RawMessage) string {
	r = bytes.TrimSpace(r)
	if len(r) == 0 || string(r) == "null" {
		return ""
	}
	if r[0] == '"' {
		var s string
		if json.Unmarshal(r, &s) == nil {
			return s
		}
	}
	return string(r)
}

// ParseWebhook — tanani o'qiydi va imzoni tekshiradi.
// verify = md5(account;object;object_id;action;[data;]time;secret).
func ParseWebhook(body []byte, secret string) (*WebhookEvent, error) {
	if secret == "" {
		return nil, ErrNoApp
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, ErrInvalid
	}
	ev := &WebhookEvent{
		Account:       rawText(raw["account"]),
		AccountNumber: rawText(raw["account_number"]),
		Object:        rawText(raw["object"]),
		ObjectID:      rawText(raw["object_id"]),
		Action:        rawText(raw["action"]),
		Data:          rawText(raw["data"]),
	}
	ts := rawText(raw["time"])
	verify := rawText(raw["verify"])
	if ev.Account == "" || ev.Object == "" || ev.Action == "" || ts == "" || verify == "" {
		return nil, ErrInvalid
	}
	parts := []string{ev.Account, ev.Object, ev.ObjectID, ev.Action}
	if _, has := raw["data"]; has {
		parts = append(parts, ev.Data)
	}
	parts = append(parts, ts, secret)
	sum := md5.Sum([]byte(strings.Join(parts, ";"))) //nolint:gosec // Poster imzosi
	want := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(want), []byte(strings.ToLower(verify))) != 1 {
		return nil, ErrSignature
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return nil, ErrInvalid
	}
	if sec > 1e12 { // millisoniya
		sec /= 1000
	}
	ev.SentAt = time.Unix(sec, 0).UTC()
	if len(ev.Data) > maxWebhookData {
		// Bayt bo'yicha kesish UTF-8 belgini bo'lishi mumkin: Postgres TEXT uni
		// rad etadi (500 -> Poster 15 marta qayta yuboradi). Yaroqsiz dum tashlanadi.
		ev.Data = strings.ToValidUTF8(ev.Data[:maxWebhookData], "")
	}
	if len(ev.Object) > 64 || len(ev.Action) > 32 || len(ev.ObjectID) > 64 || len(ev.Account) > 128 || len(ev.AccountNumber) > 32 {
		return nil, ErrInvalid
	}
	return ev, nil
}

// AppConfigured — OnDex Poster ilovasi sozlanganmi (OAuth/webhook ishlaydimi).
func (s *Service) AppConfigured() bool {
	return s.d.App != nil && s.d.App.ID != "" && s.d.App.Secret != ""
}

// WebhookSecret — imzo tekshiruvi uchun ilova siri ("" - sozlanmagan).
func (s *Service) WebhookSecret() string {
	if !s.AppConfigured() {
		return ""
	}
	return s.d.App.Secret
}

// AcceptWebhook — imzosi tekshirilgan voqeani navbatga qo'yadi.
func (s *Service) AcceptWebhook(ctx context.Context, ev *WebhookEvent) error {
	ev.ReceivedAt = s.d.Now()
	saved, err := s.d.Store.SaveWebhookEvent(ctx, *ev)
	if err != nil {
		return err
	}
	if saved {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

// webhookDebounce — voqealar to'plami (bir chek bir nechta voqea beradi).
const webhookDebounce = 2 * time.Second

// webhookMenuGap — bitta restoranda webhook sababli menyu sinxronlari
// orasidagi eng kam vaqt (OnDex o'zi Poster'ga yozganda ham voqea keladi).
const webhookMenuGap = 15 * time.Second

// RunWebhooks — voqealar ishlovchisi (bitta API nusxasida).
func (s *Service) RunWebhooks(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	prune := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
			time.Sleep(webhookDebounce)
		case <-t.C:
		}
		pctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		s.ProcessWebhooks(pctx)
		if time.Since(prune) > time.Hour {
			if err := s.d.Store.PruneWebhookEvents(pctx, s.d.Now().Add(-30*24*time.Hour)); err != nil {
				slog.Warn("kassa: eski webhook voqealari o'chirilmadi", "err", err)
			}
			prune = time.Now()
		}
		cancel()
	}
}

// webhookWork — bitta restoran uchun bajariladigan ish.
type webhookWork struct {
	orders, menu, appRemoved bool
	// activity — kassa faoliyati turlari (ONDEXECOSY-696).
	activity []string
	// P6: kassa apparati, xodim, ulangan filial o'zgardi / o'chirildi.
	devices, staff, spotChanged, spotRemoved bool
}

// activityObjects — Poster webhook obyekti -> kassa faoliyati turi (ONDEXECOSY-696).
var activityObjects = map[string]string{
	"cash_shift_transaction": ActShift,
	"book_transaction":       ActFinance,
	"supply":                 ActSupply,
	"promotion":              ActPromotion,
	"waste":                  ActWaste,
}

// note — faoliyat turi (takrorsiz).
func (w *webhookWork) note(kind string) {
	if !slices.Contains(w.activity, kind) {
		w.activity = append(w.activity, kind)
	}
}

// ObjStock — ombor qoldig'i o'zgardi (har sotuvda keladi - faqat StockSync yoqilganda ishlanadi).
const ObjStock = "stock"

// ProcessWebhooks — navbatdagi voqealarni bajaradi. Bajarilganlar soni.
func (s *Service) ProcessWebhooks(ctx context.Context) int {
	events, err := s.d.Store.PendingWebhookEvents(ctx, 500)
	if err != nil {
		slog.Warn("kassa: webhook navbati o'qilmadi", "err", err)
		return 0
	}
	if len(events) == 0 {
		s.flushPendingMenus(ctx)
		return 0
	}
	conns, err := s.d.Store.Connections(ctx, ProviderPoster)
	if err != nil {
		slog.Warn("kassa: ulanishlar ro'yxati olinmadi", "err", err)
		return 0
	}
	byAccount := map[string][]Connection{}
	for _, c := range conns {
		byAccount[c.Account] = append(byAccount[c.Account], c)
	}
	work := map[string]*webhookWork{} // restaurantID
	var done []int64
	now := s.d.Now()
	for _, ev := range events {
		targets := byAccount[ev.AccountNumber]
		if len(targets) == 0 {
			done = append(done, ev.ID) // bizga tegishli ulanish yo'q
			continue
		}
		for _, c := range targets {
			w := work[c.RestaurantID]
			if w == nil {
				w = &webhookWork{}
				work[c.RestaurantID] = w
			}
			switch {
			case ev.Object == ObjTransaction || ev.Object == ObjIncomingOrder:
				w.orders = true
			case menuObjects[ev.Object], ev.Object == ObjStock && c.StockSync && c.MenuMaster != MenuMasterOnDex:
				w.menu = true
			case activityObjects[ev.Object] != "":
				w.note(activityObjects[ev.Object])
				// Aksiya o'zgardi - darhol qayta sinxron (aksiyalar SyncMenu ichida);
				// ta'minot / hisobdan chiqarish - ombor qoldig'i o'zgardi.
				if ev.Object == "promotion" || ((ev.Object == "supply" || ev.Object == "waste") && c.StockSync && c.MenuMaster != MenuMasterOnDex) {
					w.menu = true
				}
			case ev.Object == ObjApplication && ev.Action == "removed":
				w.appRemoved = true
			case ev.Object == ObjRegister:
				w.devices = true
			case ev.Object == ObjWaiter:
				w.staff = true
			case ev.Object == ObjSpot && ev.ObjectID == c.SpotID:
				if ev.Action == "removed" {
					w.spotRemoved = true
				} else {
					w.spotChanged = true
				}
			}
		}
		done = append(done, ev.ID)
	}
	for _, c := range conns {
		w := work[c.RestaurantID]
		if w == nil || ctx.Err() != nil {
			continue
		}
		s.applyWebhookWork(ctx, &c, w, now)
	}
	if ctx.Err() == nil {
		if err := s.d.Store.MarkWebhookEvents(ctx, done, now); err != nil {
			slog.Warn("kassa: webhook voqealari belgilanmadi", "err", err)
		}
	}
	s.flushPendingMenus(ctx)
	return len(done)
}

func (s *Service) applyWebhookWork(ctx context.Context, c *Connection, w *webhookWork, now time.Time) {
	if err := s.d.Store.TouchWebhook(ctx, c.RestaurantID, ProviderPoster, now, w.activity); err != nil {
		slog.Warn("kassa: webhook vaqti yozilmadi", "restaurant", c.RestaurantID, "err", err)
	}
	if w.appRemoved {
		// Restoran Poster'da OnDex ilovasini o'chirdi - ilova tokeni endi
		// ishlamaydi. Panelda aniq ko'rinsin, sinxron bekorga urinmasin.
		c.AppLinked = false
		c.LastError = ErrBadToken.Error()
		c.UpdatedAt = now
		if err := s.d.Store.SaveConnection(ctx, *c); err != nil {
			slog.Warn("kassa: ilova o'chirilgani yozilmadi", "restaurant", c.RestaurantID, "err", err)
		}
		return
	}
	s.applyStructure(ctx, c, w)
	if w.orders && s.ordersAllowed(ctx, c) {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		if err := s.SyncOrders(cctx, c.RestaurantID); err != nil {
			slog.Warn("kassa: webhook - buyurtma sinxroni", "restaurant", c.RestaurantID, "err", err)
		}
		cancel()
	}
	if (w.orders || w.menu) && (c.BusinessID == "" || (s.d.Allowed != nil && !s.d.Allowed(ctx, c.BusinessID))) {
		return
	}
	if w.orders {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		s.importPOSLogged(cctx, c.RestaurantID)
		cancel()
	}
	if w.menu {
		s.webhookMenuSync(ctx, c.RestaurantID, now)
	}
}

// webhookMenuSync — menyu sinxroni (webhookMenuGap bilan siyraklashtirilgan).
// Oraliq ichida kelgan o'zgarish YO'QOLMAYDI: kechiktiriladi va keyingi
// aylanishda (30 s gacha) bajariladi - aks holda tez sotuvda oxirgi "qoldiq 0"
// voqeasi yutilib, taom sotuvda qolardi.
func (s *Service) webhookMenuSync(ctx context.Context, restaurantID string, now time.Time) {
	if now.Sub(s.lastWebhookMenu(restaurantID)) < webhookMenuGap {
		s.menuPending.Store(restaurantID, true)
		return
	}
	s.menuPending.Delete(restaurantID)
	s.webhookMenu.Store(restaurantID, now)
	cctx, cancel := context.WithTimeout(ctx, autoSyncTimeout)
	defer cancel()
	if _, err := s.SyncMenu(cctx, restaurantID); err != nil {
		slog.Warn("kassa: webhook - menyu sinxroni", "restaurant", restaurantID, "err", err)
	}
}

// flushPendingMenus — kechiktirilgan menyu sinxronlari.
func (s *Service) flushPendingMenus(ctx context.Context) {
	now := s.d.Now()
	s.menuPending.Range(func(k, _ any) bool {
		if ctx.Err() != nil {
			return false
		}
		rid, _ := k.(string)
		if now.Sub(s.lastWebhookMenu(rid)) >= webhookMenuGap {
			s.webhookMenuSync(ctx, rid, now)
		}
		return true
	})
}

func (s *Service) lastWebhookMenu(restaurantID string) time.Time {
	if v, ok := s.webhookMenu.Load(restaurantID); ok {
		return v.(time.Time)
	}
	return time.Time{}
}
