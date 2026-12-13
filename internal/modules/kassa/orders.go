package kassa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
// └──────────────────────────────────────────────────────────────────────┘

// OrdersFlagKey — buyurtmalarni Poster'ga yuborishni yoqadigan flag
// (menyu sinxronidan alohida - bosqichma-bosqich yoqiladi).
const OrdersFlagKey = "kassa.orders"

// OrderSyncInterval — buyurtma yuborish va holat kuzatuvi davri.
const OrderSyncInterval = 15 * time.Second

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
}

// OrderLine — buyurtma qatori.
type OrderLine struct {
	ProductID  string
	Name       string
	Qty        int
	PriceTiyin int64 // bir dona, chegirma bilan (mijoz to'lagan narx)
}

// OrderInfo — Poster'ga yuborish uchun kerakli buyurtma ma'lumoti.
type OrderInfo struct {
	ID               string
	Number           string
	Status           string // OnDex holati: created, accepted, ...
	Type             string // delivery, pickup, dine_in
	CustomerName     string
	CustomerPhone    string
	AddressText      string
	AddressExtra     string // podyezd, qavat, kvartira, domofon
	AddressComment   string
	Lat, Lng         float64
	Lines            []OrderLine
	DeliveryFeeTiyin int64
	DiscountTiyin    int64
	TotalTiyin       int64
	Prepaid          bool // karta/hamyon bilan to'langan (yoki ushlab turilgan)
	// AwaitingPayment — onlayn to'lov hali o'tmagan: yuborilmaydi (to'langach yuboriladi).
	AwaitingPayment bool
	CreatedAt       time.Time
}

// Orders — buyurtmalar porti (kompozitsiya ildizi orders moduli ustida).
type Orders interface {
	// Recent — restoranning since dan keyingi, restoranga ko'rinadigan buyurtmalari.
	Recent(ctx context.Context, restaurantID string, since time.Time) ([]OrderInfo, error)
	// Accept — buyurtma hali "created" bo'lsa "accepted" ga o'tkazadi.
	Accept(ctx context.Context, orderID string) error
}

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
			if !pushable(o) {
				continue
			}
			s.pushOrder(ctx, cl, conn, o, rev)
		}
	}
	return s.pollStatuses(ctx, cl, conn)
}

func pushable(o *OrderInfo) bool {
	if o.Type != "delivery" && o.Type != "pickup" || o.AwaitingPayment {
		return false
	}
	switch o.Status {
	case "created", "accepted", "preparing":
		return true
	}
	return false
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
		if found := s.findSent(ctx, cl, o); found != nil {
			p.State, p.ExternalID, p.PosterStatus, p.LastError = PushSent, found.OrderID(), found.StatusCode(), ""
			p.UpdatedAt = now
			s.savePush(ctx, p)
			return
		}
		p.State, p.UpdatedAt = PushSending, now
		s.savePush(ctx, p)
	}

	req := BuildIncoming(o, conn.SpotID)
	warn, mapped := "", false
	var unmapped []string
	for _, l := range o.Lines {
		ext := rev[l.ProductID]
		if ext == "" || l.Qty <= 0 {
			unmapped = append(unmapped, fmt.Sprintf("%s x%d", l.Name, l.Qty))
			continue
		}
		req.Products = append(req.Products, poster.IncomingProduct{ProductID: ext, Count: l.Qty, Price: l.PriceTiyin})
		mapped = true
	}
	if len(unmapped) > 0 {
		note := "Poster menyusida yo'q: " + strings.Join(unmapped, ", ")
		req.Comment = appendNote(req.Comment, note)
		warn = appendNote(warn, note)
	}
	p.Warning = warn
	if !mapped {
		p.State, p.LastError, p.UpdatedAt = PushSkipped, "buyurtmadagi taomlarning hech biri Poster menyusida yo'q", s.d.Now()
		s.savePush(ctx, p)
		return
	}

	res, err := cl.CreateIncomingOrder(ctx, req)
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
	p.State, p.ExternalID, p.PosterStatus, p.LastError = PushSent, res.OrderID(), res.StatusCode(), ""
	p.Attempts++
	s.savePush(ctx, p)
	slog.Info("kassa: buyurtma Poster'ga yuborildi", "order", o.ID, "poster_order", p.ExternalID)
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

// pollStatuses — Poster'da qabul qilingan/bekor qilingan buyurtmalar.
func (s *Service) pollStatuses(ctx context.Context, cl *poster.Client, conn *Connection) error {
	now := s.d.Now()
	open, err := s.d.Store.OpenOrderPushes(ctx, conn.RestaurantID, ProviderPoster, now.Add(-statusWatch))
	if err != nil || len(open) == 0 {
		return err
	}
	oldest := now
	for _, p := range open {
		if p.CreatedAt.Before(oldest) {
			oldest = p.CreatedAt
		}
	}
	tz := s.tz()
	list, err := cl.IncomingOrders(ctx, oldest.Add(-15*time.Minute).In(tz), now.Add(time.Minute).In(tz))
	if err != nil {
		return mapPosterErr(err)
	}
	byID := make(map[string]poster.IncomingOrder, len(list))
	for _, io := range list {
		byID[io.OrderID()] = io
	}
	lookups := 0
	for i := range open {
		p := &open[i]
		io, ok := byID[p.ExternalID]
		if !ok && p.ExternalID != "" && lookups < maxStatusLookups {
			// Ro'yxat faqat yangi buyurtmalarni qaytarishi mumkin - bittalab so'raymiz.
			lookups++
			if one, err := cl.IncomingOrder(ctx, p.ExternalID); err == nil {
				io, ok = *one, true
			}
		}
		if !ok {
			continue
		}
		st := io.StatusCode()
		if st == p.PosterStatus {
			continue
		}
		p.PosterStatus, p.UpdatedAt = st, now
		switch st {
		case poster.IncomingAccepted:
			if err := s.d.Orders.Accept(ctx, p.OrderID); err != nil {
				slog.Warn("kassa: Poster'da qabul qilingan buyurtma OnDex'da qabul qilinmadi", "order", p.OrderID, "err", err)
			}
		case poster.IncomingCanceled:
			// Egasi qarori: avtomatik bekor YO'Q (pul qaytishi) - ogohlantirish.
			p.Warning = appendNote(p.Warning, "Poster'da bekor qilindi — OnDex'da buyurtmani tekshiring")
			slog.Warn("kassa: buyurtma Poster'da bekor qilindi", "order", p.OrderID)
		}
		s.savePush(ctx, p)
	}
	return nil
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
		SpotID:    spotID,
		Phone:     NormalizePhone(o.CustomerPhone),
		FirstName: truncateRunes(strings.TrimSpace(o.CustomerName), 60),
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
	if o.DiscountTiyin > 0 {
		comment = appendNote(comment, fmt.Sprintf("OnDex chegirmasi: %d so'm", o.DiscountTiyin/100))
	}
	req.Comment = comment
	return req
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
