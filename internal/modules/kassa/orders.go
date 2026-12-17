package kassa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"chustapp/internal/modules/kassa/poster"
)

// ┌─ BUYURTMALAR -> POSTER (P2, ONDEXECOSY-655/656) ─────────────────────┐
// OnDex buyurtmasi restoranning Poster kassasiga "onlayn buyurtma" bo'lib
// tushadi, kassir uni Poster'da qabul qiladi -> OnDex'da ham "qabul qilindi".
//
// Ishonchlilik (buyurtma yo'qolmaydi va ikki marta tushmaydi):
//   - Holat bazada (kassa.order_push): yuborishdan OLDIN "sending" yozuvi
//     olinadi (ClaimOrderPush) - ikki aylanish bitta buyurtmani olmaydi.
//   - Javob kelmay qolsa (tarmoq uzildi, server o'chdi) qayta yuborishdan
//     oldin Poster'dagi ro'yxatdan izohdagi "OnDex #<raqam>" belgisi
//     bo'yicha qidiriladi - topilsa o'sha bog'lanadi, qayta yaratilmaydi.
//   - Xato bo'lsa orqaga chekinib qayta uriniladi; maxPushAttempts dan
//     keyin to'xtaydi va panelda "qayta yuborish" tugmasi chiqadi.
//
// Egasi qarori (2026-12-13):
//   - buyurtma DARHOL yuboriladi (restoran OnDex'da qabul qilishini kutmay);
//   - Poster'da bekor qilinsa OnDex buyurtmasi avtomatik BEKOR QILINMAYDI
//     (pul qaytishi ishga tushadi) - panelda ogohlantirish chiqadi.
//
// v1 chegarasi: faqat yetkazish va olib ketish. Stol buyurtmalari
// ofitsiant ilovasida qoladi.
//
// "OnDex panelida qabul qilish" rejimi (AcceptInOnDex, ONDEXECOSY-673):
// Poster API onlayn buyurtmani qabul qila olmaydi - restoran OnDex'da
// qabul qilsa Poster'dagi onlayn buyurtma abadiy "yangi" qolardi. Bu
// rejimda yaratilganda hech narsa yuborilmaydi; buyurtma OnDex'da qabul
// qilingach Poster'da DARHOL qabul qilingan chek ochiladi (POST
// /api/orders, autoAccept). OnDex'da bekor/rad bo'lsa chek o'chiriladi.
// └──────────────────────────────────────────────────────────────────────┘

// OrdersFlagKey — buyurtmalarni Poster'ga yuborishni yoqadigan flag
// (menyu sinxronidan alohida - bosqichma-bosqich yoqiladi).
const OrdersFlagKey = "kassa.orders"

// OrderSyncInterval — buyurtma yuborish va holat kuzatuvi davri.
const OrderSyncInterval = 5 * time.Second

const (
	// orderLookback — shundan eski buyurtma yuborilmaydi (server uzoq
	// o'chib qolsa ham kechagi buyurtma kassaga to'satdan tushmasin).
	orderLookback = 2 * time.Hour
	// stuckSending — "sending" holatida shuncha turgan yozuv javobsiz qolgan.
	stuckSending = 2 * time.Minute
	// maxPushAttempts — undan keyin avtomatik urinish to'xtaydi.
	maxPushAttempts = 8
	// statusWatch — Poster holati shuncha vaqt kuzatiladi.
	statusWatch = 24 * time.Hour
	// maxStatusLookups — bir aylanishda bittalab so'raladigan holatlar chegarasi.
	maxStatusLookups = 10
	// orderMarker — Poster izohidagi belgi (javobsiz yuborishni topish uchun).
	orderMarker = "OnDex #"
)

// Yuborish holatlari.
const (
	PushSending = "sending"
	PushSent    = "sent"
	PushFailed  = "failed"
	// PushSkipped — yuborib bo'lmaydi (masalan taomlar Poster'da yo'q).
	PushSkipped = "skipped"
)

// OrderPush — bitta OnDex buyurtmasining Poster'ga yuborilish holati.
type OrderPush struct {
	RestaurantID string `json:"-"`
	Provider     string `json:"-"`
	OrderID      string `json:"order_id"`
	OrderNumber  string `json:"order_number"`
	ExternalID   string `json:"external_id,omitempty"`
	State        string `json:"state"`
	// PosterStatus — 0 yangi, 1 qabul qilingan, 7 bekor; -1 noma'lum.
	PosterStatus  int       `json:"poster_status"`
	Attempts      int       `json:"attempts"`
	NextAttemptAt time.Time `json:"-"`
	LastError     string    `json:"last_error,omitempty"`
	Warning       string    `json:"warning,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	// TransactionID — Poster chek ID'si (onlayn buyurtma qabul qilingach paydo bo'ladi).
	TransactionID string `json:"-"`
	// PosterStage — chekning processing_status'i: 10 ochiq, 20 tayyorlanmoqda,
	// 30 tayyor, 40 yo'lda, 50 yetkazildi, 60 yopildi, 70 o'chirildi; 0 noma'lum.
	PosterStage int `json:"poster_stage"`
	// CheckStatus — chek: 1 ochiq, 2 yopildi (to'landi), 3 o'chirildi; 0 noma'lum.
	CheckStatus int `json:"check_status"`
	// PushedStage — OnDex'dan Poster'ga yozilgan oxirgi holat (40/50).
	PushedStage int `json:"-"`
	// Done — kuzatuv tugadi (buyurtma yakunlandi yoki bekor bo'ldi).
	Done bool `json:"done"`
	// Prepaid/TotalTiyin — yuborilgan paytdagi to'lov turi va OnDex jami
	// (chek yetkazilgach shu bilan yopiladi; 0 - eski yozuv, yopilmaydi).
	Prepaid    bool  `json:"prepaid"`
	TotalTiyin int64 `json:"total_tiyin"`
	// DineIn — stol buyurtmasi: chek stol hisobi to'langanda yopiladi.
	DineIn bool `json:"dine_in"`
}

// DineInPayment — stol hisobining to'lov holati (Orders.DineInPayment).
type DineInPayment struct {
	Paid          bool
	CashTiyin     int64
	CashlessTiyin int64
}

// OrderLine — buyurtma qatori.
type OrderLine struct {
	ProductID  string
	Name       string
	Qty        int
	PriceTiyin int64 // bir dona, qo'shimchalar ichida; LineDiscounts bo'lsa TO'LIQ narx, aks holda mahsulot chegirmasi bilan
	// DiscountTiyin (ONDEXECOSY-705) — shu qatorning JAMI chegirmasi
	// (faqat OrderInfo.LineDiscounts bo'lganda).
	DiscountTiyin int64
	Mods          []LineMod
}

// OrderInfo — Poster'ga yuborish uchun kerakli buyurtma ma'lumoti.
type OrderInfo struct {
	ID               string
	Number           string
	Status           string // OnDex holati: created, accepted, ...
	Type             string // delivery, pickup, dine_in
	AddressText      string
	AddressExtra     string // podyezd, qavat, kvartira, domofon
	AddressComment   string
	Lat, Lng         float64
	Lines            []OrderLine
	DeliveryFeeTiyin int64
	DiscountTiyin    int64
	// Promotion — eng ko'p hissa qo'shgan aksiya nomi (chek izohida, ONDEXECOSY-690).
	Promotion  string
	TotalTiyin int64
	Prepaid    bool // karta/hamyon bilan to'langan (yoki ushlab turilgan)
	// TableLabel — stol buyurtmasida stol nomi ("5", "VIP-2").
	TableLabel string
	// AwaitingPayment — onlayn to'lov hali o'tmagan: yuborilmaydi (to'langach yuboriladi).
	AwaitingPayment bool
	CreatedAt       time.Time
	// LineDiscounts (ONDEXECOSY-705) — qator chegirmalari ma'lum: Lines narxi
	// TO'LIQ, chegirma OrderLine.DiscountTiyin da va Poster chekida faqat
	// o'sha qatorlarga tushadi. false (eski buyurtma) - mutanosib taqsimot.
	LineDiscounts bool
}

// Orders — buyurtmalar porti (kompozitsiya ildizi orders moduli ustida).
type Orders interface {
	// Recent — restoranning since dan keyingi, restoranga ko'rinadigan buyurtmalari.
	Recent(ctx context.Context, restaurantID string, since time.Time) ([]OrderInfo, error)
	// Accept — buyurtma hali "created" bo'lsa "accepted" ga o'tkazadi.
	Accept(ctx context.Context, orderID string) error
	// Status — buyurtmaning joriy OnDex holati.
	Status(ctx context.Context, orderID string) (string, error)
	// Advance — restoran nomidan oldinga: "preparing" yoki "ready" gacha
	// (oradagi holatlar ham o'tiladi; orqaga yurmaydi).
	Advance(ctx context.Context, orderID, to string) error
	// Reject — buyurtma hali "created" bo'lsa rad etadi (to'lov qaytariladi);
	// aks holda ErrNotAllowed.
	Reject(ctx context.Context, orderID string) error
	// DineInPayment — stol buyurtmasi hisobining to'lov holati (hisobga
	// hali bog'lanmagan bo'lsa Paid=false, xato emas).
	DineInPayment(ctx context.Context, orderID string) (DineInPayment, error)
}

// ErrNotAllowed — OnDex qoidasi bu o'tishga ruxsat bermaydi.
var ErrNotAllowed = errors.New("OnDex qoidasi bu o'tishga ruxsat bermaydi")

// ErrPushNotRetryable — qayta yuborib bo'lmaydi (allaqachon yuborilgan).
var ErrPushNotRetryable = errors.New("bu buyurtma allaqachon Poster'ga yuborilgan")

var ordersMu sync.Map // restaurantID -> *sync.Mutex

// SyncOrdersAll — barcha ulanishlar bo'yicha buyurtma yuborish va holat
// kuzatuvi. Ikkala flag (menyu va buyurtma) yoqilgan biznesdagina ishlaydi.
func (s *Service) SyncOrdersAll(ctx context.Context) {
	if s.d.Orders == nil {
		return
	}
	conns, err := s.d.Store.Connections(ctx, ProviderPoster)
	if err != nil {
		slog.Warn("kassa: ulanishlar ro'yxati olinmadi", "err", err)
		return
	}
	for i := range conns {
		c := conns[i]
		if ctx.Err() != nil {
			return
		}
		if !s.ordersAllowed(ctx, &c) {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		if err := s.SyncOrders(cctx, c.RestaurantID); err != nil {
			slog.Warn("kassa: buyurtma sinxroni xato", "restaurant", c.RestaurantID, "err", err)
		}
		cancel()
	}
}

func (s *Service) ordersAllowed(ctx context.Context, c *Connection) bool {
	if c.BusinessID == "" {
		return false
	}
	if s.d.Allowed != nil && !s.d.Allowed(ctx, c.BusinessID) {
		return false
	}
	if s.d.OrdersAllowed == nil || !s.d.OrdersAllowed(ctx, c.BusinessID) {
		return false
	}
	return !(c.LastError == ErrBadToken.Error() && s.d.Now().Sub(c.UpdatedAt) < badTokenRetry)
}

// OrdersEnabled — panel uchun: shu biznesda buyurtma yuborish yoqilganmi.
func (s *Service) OrdersEnabled(ctx context.Context, businessID string) bool {
	return s.d.Orders != nil && s.d.OrdersAllowed != nil && businessID != "" && s.d.OrdersAllowed(ctx, businessID)
}

// SyncOrders — bitta restoran: yangi buyurtmalarni yuboradi, holatlarni kuzatadi.
func (s *Service) SyncOrders(ctx context.Context, restaurantID string) error {
	mu, _ := ordersMu.LoadOrStore(restaurantID, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()

	conn, err := s.d.Store.GetConnection(ctx, restaurantID, ProviderPoster)
	if err != nil {
		return err
	}
	now := s.d.Now()
	if conn.OrdersFrom.IsZero() {
		// Birinchi aylanish: shu paytdan boshlaymiz - flag yoqilishidan
		// oldingi buyurtmalar kassaga to'satdan tushmaydi.
		conn.OrdersFrom = now
		return s.d.Store.SaveConnection(ctx, *conn)
	}
	if s.d.Secrets == nil {
		return ErrUnavailable
	}
	token, err := s.d.Secrets.Open(conn.TokenEnc)
	if err != nil {
		return ErrUnavailable
	}
	cl := poster.New(s.d.PosterBaseURL, token)

	since := now.Add(-orderLookback)
	if conn.OrdersFrom.After(since) {
		since = conn.OrdersFrom
	}
	list, err := s.d.Orders.Recent(ctx, restaurantID, since)
	if err != nil {
		return err
	}
	if len(list) > 0 {
		known, err := s.d.Store.ProductMap(ctx, restaurantID, ProviderPoster)
		if err != nil {
			return err
		}
		rev := make(map[string]string, len(known))
		for ext, pid := range known {
			rev[pid] = ext
		}
		for i := range list {
			o := &list[i]
			if !pushable(o, conn.AcceptIn) {
				continue
			}
			s.pushOrder(ctx, cl, conn, o, rev)
		}
	}
	return s.pollStatuses(ctx, cl, conn)
}

func pushable(o *OrderInfo, acceptIn string) bool {
	if o.AwaitingPayment {
		return false
	}
	if o.Type == "dine_in" {
		// ONDEXECOSY-679: stol buyurtmasi qabul qilingach (ofitsiant/restoran)
		// Poster'da stol cheki bo'ladi - qabul OnDex'da bo'lgani uchun har doim.
		switch o.Status {
		case "accepted", "preparing", "ready", "served":
			return true
		}
		return false
	}
	if o.Type != "delivery" && o.Type != "pickup" {
		return false
	}
	if acceptIn == AcceptInOnDex {
		// Faqat OnDex'da qabul qilingandan keyin (rad etilgani Poster'ga tushmaydi).
		switch o.Status {
		case "accepted", "preparing", "ready":
			return true
		}
		return false
	}
	switch o.Status {
	case "created", "accepted", "preparing":
		return true
	}
	return false
}

// SetAcceptIn — panel: buyurtma qayerda qabul qilinadi (AcceptInPoster / AcceptInOnDex).
func (s *Service) SetAcceptIn(ctx context.Context, restaurantID, acceptIn string) error {
	if acceptIn != AcceptInPoster && acceptIn != AcceptInOnDex {
		return ErrInvalid
	}
	err := s.d.Store.SetAcceptIn(ctx, restaurantID, ProviderPoster, acceptIn)
	if errors.Is(err, ErrNotFound) {
		return ErrNotConnected
	}
	return err
}

// pushOrder — bitta buyurtmani yuboradi (yoki keyingi aylanishga qoldiradi).
func (s *Service) pushOrder(ctx context.Context, cl *poster.Client, conn *Connection, o *OrderInfo, rev map[string]string) {
	now := s.d.Now()
	p, err := s.d.Store.GetOrderPush(ctx, ProviderPoster, o.ID)
	switch {
	case errors.Is(err, ErrNotFound):
		p = &OrderPush{RestaurantID: conn.RestaurantID, Provider: ProviderPoster, OrderID: o.ID,
			OrderNumber: o.Number, State: PushSending, PosterStatus: -1, CreatedAt: now, UpdatedAt: now}
		ok, err := s.d.Store.ClaimOrderPush(ctx, *p)
		if err != nil || !ok {
			return
		}
	case err != nil:
		slog.Warn("kassa: yuborish holati o'qilmadi", "order", o.ID, "err", err)
		return
	default:
		switch p.State {
		case PushSent, PushSkipped:
			return
		case PushSending:
			if now.Sub(p.UpdatedAt) < stuckSending {
				return
			}
		case PushFailed:
			if p.Attempts >= maxPushAttempts || now.Before(p.NextAttemptAt) {
				return
			}
		}
		// Oldingi urinish javobsiz qolgan bo'lishi mumkin: avval Poster'da qidiramiz.
		if conn.AcceptIn == AcceptInOnDex || o.Type == "dine_in" {
			if tx := s.findCheck(ctx, cl, o); tx != "" {
				p.State, p.PosterStatus, p.LastError = PushSent, poster.IncomingAccepted, ""
				p.TransactionID, p.CheckStatus, p.PosterStage = tx, poster.CheckOpen, poster.StageOpen
				p.UpdatedAt = now
				s.savePush(ctx, p)
				return
			}
		} else if found := s.findSent(ctx, cl, o); found != nil {
			p.State, p.ExternalID, p.PosterStatus, p.LastError = PushSent, found.OrderID(), found.StatusCode(), ""
			p.UpdatedAt = now
			s.savePush(ctx, p)
			return
		}
		p.State, p.UpdatedAt = PushSending, now
		s.savePush(ctx, p)
	}

	var prods []poster.IncomingProduct
	var unmapped, extras []string
	var leftover int64
	for _, l := range o.Lines {
		ext := rev[l.ProductID]
		if ext == "" || l.Qty <= 0 {
			unmapped = append(unmapped, fmt.Sprintf("%s x%d", l.Name, l.Qty))
			continue
		}
		pp, other := posterLine(ext, l)
		if o.LineDiscounts {
			// Chegirma faqat shu qatorga (aksiyaga kirmagan taom to'liq narxda).
			// Qatorga sig'masa (bepul taom - narx 0 ga tushadi) qoldiq
			// pastda qolgan qatorlarga mutanosib taqsimlanadi.
			one := SpreadDiscount([]poster.IncomingProduct{pp}, l.DiscountTiyin)
			if l.DiscountTiyin > 0 && len(one) == 1 && one[0].Price == pp.Price {
				leftover += l.DiscountTiyin
			}
			prods = append(prods, one...)
		} else {
			prods = append(prods, pp)
		}
		if len(other) > 0 {
			extras = append(extras, fmt.Sprintf("%s: %s", l.Name, strings.Join(other, ", ")))
		}
	}
	switch {
	case !o.LineDiscounts:
		prods = SpreadDiscount(prods, orderDiscount(o))
	case leftover > 0:
		prods = SpreadDiscount(prods, leftover)
	}
	p.Prepaid, p.TotalTiyin, p.DineIn = o.Prepaid, o.TotalTiyin, o.Type == "dine_in"
	note := ""
	if len(unmapped) > 0 {
		note = "Poster menyusida yo'q: " + strings.Join(unmapped, ", ")
	}
	if len(extras) > 0 {
		note = appendNote(note, "Qo'shimchalar: "+strings.Join(extras, "; "))
	}
	p.Warning = note
	if len(prods) == 0 {
		p.State, p.LastError, p.UpdatedAt = PushSkipped, "buyurtmadagi taomlarning hech biri Poster menyusida yo'q", s.d.Now()
		s.savePush(ctx, p)
		return
	}

	var direct = conn.AcceptIn == AcceptInOnDex || p.DineIn
	externalID, tx, status, err := s.sendOrder(ctx, cl, conn, o, p, prods, note, direct)
	p.UpdatedAt = s.d.Now()
	if err != nil {
		perr := mapPosterErr(err)
		p.Attempts++
		p.State, p.LastError = PushFailed, perr.Error()
		p.NextAttemptAt = p.UpdatedAt.Add(pushBackoff(p.Attempts))
		s.savePush(ctx, p)
		slog.Warn("kassa: buyurtma Poster'ga yuborilmadi", "order", o.ID, "attempt", p.Attempts, "err", err)
		return
	}
	p.State, p.ExternalID, p.PosterStatus, p.LastError = PushSent, externalID, status, ""
	if tx != "" {
		p.TransactionID, p.CheckStatus, p.PosterStage = tx, poster.CheckOpen, poster.StageOpen
	}
	p.Attempts++
	s.savePush(ctx, p)
	slog.Info("kassa: buyurtma Poster'ga yuborildi", "order", o.ID, "poster_order", p.ExternalID, "check", p.TransactionID)
}

// sendOrder — buyurtmani Poster'ga yozadi: to'g'ridan-to'g'ri chek (OnDex'da
// qabul / stol buyurtmasi) yoki onlayn buyurtma (Poster'da qabul).
func (s *Service) sendOrder(ctx context.Context, cl *poster.Client, conn *Connection, o *OrderInfo, p *OrderPush,
	prods []poster.IncomingProduct, note string, direct bool) (externalID, tx string, status int, err error) {
	if !direct {
		req := BuildIncoming(o, conn.SpotID)
		// Poster telefon yoki client_id talab qiladi; telefon yuborilmaydi
		// (ONDEXECOSY-691) - umumiy "OnDex" mijozi.
		cid, err := s.onDexClientID(ctx, cl, conn)
		if err != nil {
			return "", "", 0, err
		}
		req.ClientID, _ = strconv.Atoi(cid)
		req.Products = prods
		if note != "" {
			req.Comment = appendNote(req.Comment, note)
		}
		res, err := cl.CreateIncomingOrder(ctx, req)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "client") {
				forgetOnDexClient(conn) // mijoz o'chirilgan bo'lishi mumkin
			}
			return "", "", 0, err
		}
		return res.OrderID(), "", res.StatusCode(), nil
	}
	courier := ""
	if o.Type == "delivery" {
		if courier = s.posterCourier(ctx, cl, conn); courier == "" {
			note = appendNote(note, "Poster'da kuryer xodimi yo'q - \"yo'lda\"/\"yetkazildi\" chekka yozilmaydi")
			p.Warning = note
		}
	}
	req := BuildOrder(o, conn.SpotID, courier, prods)
	if p.DineIn && o.TableLabel != "" {
		if id, terr := cl.TableFor(ctx, conn.SpotID, o.TableLabel); terr == nil && id > 0 {
			req.TableID = id
		} else {
			note = appendNote(note, "Poster'da \""+o.TableLabel+"\" stoli topilmadi - chek stolsiz")
			p.Warning = note
		}
	}
	if note != "" {
		req.Comment = appendNote(req.Comment, note)
	}
	tx, err = cl.CreateOrder(ctx, req)
	return "", tx, poster.IncomingAccepted, err
}

// couriers — restoran -> Poster kuryer xodim ID'si (faqat topilgani keshlanadi:
// kuryer keyin qo'shilsa keyingi buyurtmada topiladi).
var couriers sync.Map

// posterCourier — chekka biriktiriladigan Poster kuryeri ("" - yo'q).
func (s *Service) posterCourier(ctx context.Context, cl *poster.Client, conn *Connection) string {
	if v, ok := couriers.Load(conn.RestaurantID); ok {
		return v.(string)
	}
	emps, err := cl.Employees(ctx)
	if err != nil {
		slog.Warn("kassa: Poster xodimlari o'qilmadi", "restaurant", conn.RestaurantID, "err", err)
		return ""
	}
	id := poster.CourierOf(emps)
	if id != "" {
		couriers.Store(conn.RestaurantID, id)
	}
	return id
}

// findCheck — Poster'da shu buyurtmaning cheki (izohdagi belgi bo'yicha) bormi.
func (s *Service) findCheck(ctx context.Context, cl *poster.Client, o *OrderInfo) string {
	tz := s.tz()
	list, err := cl.Transactions(ctx, o.CreatedAt.In(tz), s.d.Now().In(tz))
	if err != nil {
		return ""
	}
	mark := orderMarker + o.Number
	for i := range list {
		if hasMarker(list[i].Comment, mark) {
			return string(list[i].ID)
		}
	}
	return ""
}

// pushBackoff — 30s, 1m, 2m, 4m, ... 30 daqiqagacha.
func pushBackoff(attempt int) time.Duration {
	d := 30 * time.Second
	for i := 1; i < attempt && d < 30*time.Minute; i++ {
		d *= 2
	}
	return min(d, 30*time.Minute)
}

func (s *Service) savePush(ctx context.Context, p *OrderPush) {
	if err := s.d.Store.SaveOrderPush(ctx, *p); err != nil {
		slog.Error("kassa: yuborish holati yozilmadi", "order", p.OrderID, "err", err)
	}
}

// findSent — Poster'da shu buyurtma (izohdagi belgi bo'yicha) bormi.
func (s *Service) findSent(ctx context.Context, cl *poster.Client, o *OrderInfo) *poster.IncomingOrder {
	tz := s.tz()
	list, err := cl.IncomingOrders(ctx, o.CreatedAt.Add(-15*time.Minute).In(tz), s.d.Now().Add(time.Minute).In(tz))
	if err != nil {
		return nil
	}
	mark := orderMarker + o.Number
	for i := range list {
		if hasMarker(list[i].Comment, mark) {
			return &list[i]
		}
	}
	return nil
}

// hasMarker — izohda aynan shu raqam bormi ("OnDex #12" "OnDex #123" ga mos kelmasin).
func hasMarker(comment, mark string) bool {
	for i := strings.Index(comment, mark); i >= 0; {
		end := i + len(mark)
		if end == len(comment) || !unicode.IsDigit(rune(comment[end])) && comment[end] != '-' {
			return true
		}
		next := strings.Index(comment[end:], mark)
		if next < 0 {
			return false
		}
		i = end + next
	}
	return false
}

// OrderPushes — panel uchun oxirgi yuborishlar.
func (s *Service) OrderPushes(ctx context.Context, restaurantID string) ([]OrderPush, error) {
	if restaurantID == "" {
		return nil, ErrInvalid
	}
	return s.d.Store.OrderPushes(ctx, restaurantID, ProviderPoster, 30)
}

// RetryOrder — panel tugmasi: xato/o'tkazib yuborilgan buyurtmani qayta navbatga qo'yadi.
func (s *Service) RetryOrder(ctx context.Context, restaurantID, orderID string) error {
	p, err := s.d.Store.GetOrderPush(ctx, ProviderPoster, orderID)
	if err != nil {
		return err
	}
	if p.RestaurantID != restaurantID {
		return ErrNotFound
	}
	if p.State == PushSent || p.State == PushSending {
		return ErrPushNotRetryable
	}
	p.State, p.Attempts, p.NextAttemptAt, p.UpdatedAt = PushFailed, 0, time.Time{}, s.d.Now()
	return s.d.Store.SaveOrderPush(ctx, *p)
}

func (s *Service) tz() *time.Location {
	if s.d.TZ != nil {
		return s.d.TZ
	}
	return time.FixedZone("UZT", 5*3600)
}

// BuildIncoming — OnDex buyurtmasi -> Poster so'rovi (taomlarsiz: ular
// mahsulot xaritasi bilan pushOrder'da qo'shiladi).
func BuildIncoming(o *OrderInfo, spotID string) poster.IncomingOrderRequest {
	req := poster.IncomingOrderRequest{
		SpotID: spotID, // mijoz ismi/telefoni yuborilmaydi (ONDEXECOSY-691)
	}
	comment := orderMarker + o.Number
	switch o.Type {
	case "delivery":
		req.ServiceMode = poster.ServiceDelivery
		req.DeliveryPrice = o.DeliveryFeeTiyin
		req.ClientAddress = &poster.ClientAddress{
			Address1: truncateRunes(o.AddressText, 200),
			Address2: truncateRunes(o.AddressExtra, 200),
			Comment:  truncateRunes(o.AddressComment, 200),
			Lat:      o.Lat, Lng: o.Lng,
		}
	default:
		req.ServiceMode = poster.ServiceTakeaway
	}
	if o.Prepaid {
		req.Payment = &poster.Payment{Type: 1, Sum: o.TotalTiyin, Currency: "UZS"}
		comment = appendNote(comment, "To'langan (onlayn)")
	} else {
		comment = appendNote(comment, "Naqd to'lov")
	}
	if d := orderDiscount(o); d > 0 {
		comment = appendNote(comment, discountNote(o, d))
	}
	req.Comment = comment
	return req
}

// BuildOrder — OnDex'da qabul qilingan buyurtma -> Poster cheki (POST
// /api/orders). Pul SO'MDA: tiyin / 100.
func BuildOrder(o *OrderInfo, spotID, courierID string, prods []poster.IncomingProduct) poster.OrderRequest {
	req := poster.OrderRequest{SpotID: spotID, AutoAccept: true}
	// Mijoz ismi/telefoni YUBORILMAYDI (egasi qarori, ONDEXECOSY-691) -
	// faqat yetkazish manzili (kuryer uchun).
	cl := &poster.OrderClient{}
	comment := orderMarker + o.Number + " | OnDex'da qabul qilingan"
	switch o.Type {
	case "dine_in":
		req.ServiceMode = poster.ServiceDineIn
		if o.TableLabel != "" {
			comment = appendNote(comment, "Stol "+o.TableLabel)
		}
	case "delivery":
		req.ServiceMode = poster.ServiceDelivery
		req.Delivery = &poster.OrderDelivery{DeliveryPrice: float64(o.DeliveryFeeTiyin) / 100}
		if n, err := strconv.Atoi(courierID); err == nil && n > 0 {
			req.Delivery.CourierID = n
		}
		cl.Address = &poster.OrderAddress{
			Street:         truncateRunes(o.AddressText, 200),
			AdditionalInfo: truncateRunes(o.AddressExtra, 200),
			Comment:        truncateRunes(o.AddressComment, 200),
			Lat:            o.Lat, Lng: o.Lng,
		}
	default:
		req.ServiceMode = poster.ServiceTakeaway
	}
	if cl.Address != nil {
		req.Client = cl
	}
	for _, p := range prods {
		op := poster.OrderProduct{ID: p.ProductID, ModificatorID: p.ModificatorID, Count: p.Count, Price: float64(p.Price) / 100}
		for _, id := range p.DishMods {
			op.Modification = append(op.Modification, poster.OrderMod{ID: id, Count: 1})
		}
		req.Products = append(req.Products, op)
	}
	// To'lov chekka yozilmaydi (Poster to'lovli chekni yopib qo'yishi mumkin -
	// keyin bosqich yozilmaydi); kassir izohdan ko'radi.
	if o.Prepaid {
		comment = appendNote(comment, fmt.Sprintf("To'langan (onlayn): %d so'm", o.TotalTiyin/100))
	} else {
		comment = appendNote(comment, "Naqd to'lov")
	}
	if d := orderDiscount(o); d > 0 {
		comment = appendNote(comment, discountNote(o, d))
	}
	req.Comment = comment
	return req
}

// discountNote — chegirma izohi; aksiya bo'lsa nomi bilan (kassir Poster'da ko'radi).
func discountNote(o *OrderInfo, d int64) string {
	note := fmt.Sprintf("OnDex chegirmasi %d so'm narxlarga taqsimlangan", d/100)
	if name := strings.TrimSpace(o.Promotion); name != "" {
		note = "Aksiya: " + truncateRunes(name, 80) + " - " + note
	}
	return note
}

func appendNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + " | " + b
}

// NormalizePhone — "+998XXXXXXXXX" ko'rinishi (bo'lmasa bo'sh emas, borini).
func NormalizePhone(s string) string {
	var d strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			d.WriteRune(r)
		}
	}
	n := d.String()
	switch {
	case len(n) == 9:
		return "+998" + n
	case len(n) == 12 && strings.HasPrefix(n, "998"):
		return "+" + n
	case n == "":
		return ""
	}
	return "+" + n
}

func truncateRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// orderDiscount — qatorlar narxiga kirmagan buyurtma chegirmasi (aksiya,
// promokod, olib ketish chegirmasi): qatorlar + yetkazish - jami.
func orderDiscount(o *OrderInfo) int64 {
	var lines int64
	for _, l := range o.Lines {
		lines += l.PriceTiyin * int64(l.Qty)
	}
	if d := lines + o.DeliveryFeeTiyin - o.TotalTiyin; d > 0 {
		return d
	}
	return 0
}

// SpreadDiscount (ONDEXECOSY-678) — buyurtma chegirmasini Poster chek
// qatorlariga ulush bo'yicha taqsimlaydi: chek summasi OnDex'da mijoz
// to'lagan summaga TIYINIGACHA teng bo'ladi. Bo'linmay qolgan qoldiq uchun
// qator ikkiga ajratiladi (n-r dona narx, r dona narx+1). Chegirma qatorlardan
// katta yoki bir dona narxi 0 ga tushsa - o'zgartirilmaydi (izohda qoladi).
func SpreadDiscount(prods []poster.IncomingProduct, discount int64) []poster.IncomingProduct {
	var sum int64
	for _, p := range prods {
		sum += p.Price * int64(p.Count)
	}
	if discount <= 0 || sum <= 0 || discount >= sum {
		return prods
	}
	totals := make([]int64, len(prods))
	left := discount
	for i, p := range prods {
		line := p.Price * int64(p.Count)
		cut := discount * line / sum
		totals[i], left = line-cut, left-cut
	}
	for i := range totals { // butun bo'linmagan qoldiq (< qatorlar soni)
		if left == 0 {
			break
		}
		take := min(left, totals[i])
		totals[i], left = totals[i]-take, left-take
	}
	out := make([]poster.IncomingProduct, 0, len(prods)+1)
	for i, p := range prods {
		n := int64(p.Count)
		unit, rem := totals[i]/n, totals[i]%n
		if unit <= 0 {
			return prods
		}
		line := func(count int, price int64) poster.IncomingProduct {
			q := p
			q.Count, q.Price = count, price
			return q
		}
		if rem == 0 {
			out = append(out, line(p.Count, unit))
			continue
		}
		if n-rem > 0 {
			out = append(out, line(int(n-rem), unit))
		}
		out = append(out, line(int(rem), unit+1))
	}
	return out
}
