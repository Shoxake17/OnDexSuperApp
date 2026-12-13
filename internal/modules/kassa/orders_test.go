package kassa

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"chustapp/internal/kit/secretstore"
	"chustapp/internal/modules/kassa/poster"
)

type fakeOrders struct {
	mu       sync.Mutex
	list     []OrderInfo
	accepted []string
}

func (f *fakeOrders) Recent(_ context.Context, _ string, since time.Time) ([]OrderInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []OrderInfo
	for _, o := range f.list {
		if !o.CreatedAt.Before(since) {
			out = append(out, o)
		}
	}
	return out, nil
}

func (f *fakeOrders) Accept(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accepted = append(f.accepted, id)
	return nil
}

type orderEnv struct {
	s      *Service
	fp     *fakePoster
	orders *fakeOrders
	now    time.Time
	st     *MemStore
}

// newOrderEnv — Poster ulangan, menyu import qilingan (6 -> taom), buyurtma
// flagi yoqilgan restoran. Soat qo'lda suriladi.
func newOrderEnv(t *testing.T, ordersOn bool) *orderEnv {
	t.Helper()
	box, err := secretstore.New(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	e := &orderEnv{fp: &fakePoster{}, orders: &fakeOrders{}, st: NewMemStore(),
		now: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
	e.fp.products = []map[string]any{prod("6", "HotDog Mini", 1800000, 1800000, "1")}
	e.s = New(Deps{Store: e.st, Menu: newFakeMenu(), Secrets: box, PosterBaseURL: e.fp.server(t),
		Orders:        e.orders,
		OrdersAllowed: func(context.Context, string) bool { return ordersOn },
		Now:           func() time.Time { return e.now }})
	ctx := context.Background()
	if _, _, err := e.s.Connect(ctx, "r1", "b1", testToken, "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.SyncMenu(ctx, "r1"); err != nil {
		t.Fatal(err)
	}
	// Birinchi aylanish faqat boshlanish nuqtasini yozadi.
	e.s.SyncOrdersAll(ctx)
	return e
}

func (e *orderEnv) productID(t *testing.T) string {
	t.Helper()
	m, _ := e.st.ProductMap(context.Background(), "r1", ProviderPoster)
	if m["6"] == "" {
		t.Fatal("xarita bo'sh")
	}
	return m["6"]
}

func (e *orderEnv) addOrder(t *testing.T, num string, mut func(*OrderInfo)) OrderInfo {
	t.Helper()
	o := OrderInfo{ID: "o-" + num, Number: num, Status: "created", Type: "delivery",
		CustomerName: "Ali", CustomerPhone: "90 123 45 67", AddressText: "Chust, Navoiy 5",
		Lines:            []OrderLine{{ProductID: e.productID(t), Name: "HotDog Mini", Qty: 2, PriceTiyin: 1800000}},
		DeliveryFeeTiyin: 1000000, TotalTiyin: 4600000, CreatedAt: e.now}
	if mut != nil {
		mut(&o)
	}
	e.orders.mu.Lock()
	e.orders.list = append(e.orders.list, o)
	e.orders.mu.Unlock()
	return o
}

func (e *orderEnv) tick(d time.Duration) {
	e.now = e.now.Add(d)
	e.s.SyncOrdersAll(context.Background())
}

func TestOrderPushedOnceWithMappedProducts(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "131226-1", nil)
	e.tick(15 * time.Second)
	e.tick(15 * time.Second)

	if len(e.fp.created) != 1 {
		t.Fatalf("1 marta yuborilishi kerak edi, %d", len(e.fp.created))
	}
	req := e.fp.created[0]
	if req.SpotID != "1" || req.ServiceMode != poster.ServiceDelivery || req.DeliveryPrice != 1000000 ||
		req.Phone != "+998901234567" || req.Payment != nil {
		t.Fatalf("so'rov: %+v", req)
	}
	if len(req.Products) != 1 || req.Products[0].ProductID != "6" || req.Products[0].Count != 2 || req.Products[0].Price != 1800000 {
		t.Fatalf("taomlar: %+v", req.Products)
	}
	if !strings.Contains(req.Comment, "OnDex #131226-1") || !strings.Contains(req.Comment, "Naqd") {
		t.Fatalf("izoh: %q", req.Comment)
	}
	p, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-131226-1")
	if p.State != PushSent || p.ExternalID != "100" {
		t.Fatalf("holat: %+v", p)
	}
}

func TestOrdersBeforeFlagAndDineInNotPushed(t *testing.T) {
	e := newOrderEnv(t, true)
	// Flag yoqilishidan (boshlanish nuqtasidan) oldingi buyurtma.
	e.addOrder(t, "old", func(o *OrderInfo) { o.CreatedAt = e.now.Add(-time.Minute) })
	e.addOrder(t, "stol", func(o *OrderInfo) { o.Type = "dine_in" })
	e.addOrder(t, "bekor", func(o *OrderInfo) { o.Status = "cancelled" })
	e.tick(15 * time.Second)
	if len(e.fp.created) != 0 {
		t.Fatalf("yuborilmasligi kerak edi: %+v", e.fp.created)
	}
}

func TestOrdersFlagOff(t *testing.T) {
	e := newOrderEnv(t, false)
	e.addOrder(t, "1", nil)
	e.tick(15 * time.Second)
	if len(e.fp.created) != 0 {
		t.Fatal("flag o'chiq - yuborilmasligi kerak")
	}
}

func TestPrepaidOrderSendsPayment(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "2", func(o *OrderInfo) { o.Prepaid = true; o.Type = "pickup"; o.DeliveryFeeTiyin = 0 })
	e.tick(15 * time.Second)
	if len(e.fp.created) != 1 {
		t.Fatal("yuborilmadi")
	}
	req := e.fp.created[0]
	if req.Payment == nil || req.Payment.Type != 1 || req.Payment.Sum != 4600000 || req.Payment.Currency != "UZS" ||
		req.ServiceMode != poster.ServiceTakeaway || req.ClientAddress != nil {
		t.Fatalf("so'rov: %+v", req)
	}
}

// Poster buyurtmani yaratdi, lekin javob yetib kelmadi: qayta urinishda
// izohdagi belgi bo'yicha topiladi - ikkinchi nusxa YARATILMAYDI.
func TestLostResponseDoesNotDuplicate(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "3", nil)
	e.fp.createFail = true
	e.tick(15 * time.Second)
	p, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-3")
	if p.State != PushFailed || p.Attempts != 1 {
		t.Fatalf("holat: %+v", p)
	}
	e.fp.createFail = false
	e.tick(time.Minute)
	if len(e.fp.created) != 1 {
		t.Fatalf("dublikat yaratildi: %d", len(e.fp.created))
	}
	p, _ = e.st.GetOrderPush(context.Background(), ProviderPoster, "o-3")
	if p.State != PushSent || p.ExternalID != "100" {
		t.Fatalf("topilmadi: %+v", p)
	}
}

func TestUnmappedProductsWarnOrSkip(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "4", func(o *OrderInfo) {
		o.Lines = append(o.Lines, OrderLine{ProductID: "boshqa", Name: "Choy", Qty: 1, PriceTiyin: 300000})
	})
	e.addOrder(t, "5", func(o *OrderInfo) {
		o.Lines = []OrderLine{{ProductID: "boshqa", Name: "Choy", Qty: 1, PriceTiyin: 300000}}
	})
	e.tick(15 * time.Second)
	if len(e.fp.created) != 1 || !strings.Contains(e.fp.created[0].Comment, "Choy x1") {
		t.Fatalf("yuborilgan: %+v", e.fp.created)
	}
	p4, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-4")
	p5, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-5")
	if !strings.Contains(p4.Warning, "Choy") || p5.State != PushSkipped {
		t.Fatalf("p4=%+v p5=%+v", p4, p5)
	}
	// Panel tugmasi: o'tkazib yuborilganini qayta navbatga qo'yish mumkin,
	// yuborilganini emas; boshqa restoran ko'rmaydi.
	if err := e.s.RetryOrder(context.Background(), "r1", "o-4"); err != ErrPushNotRetryable {
		t.Fatalf("yuborilgan: %v", err)
	}
	if err := e.s.RetryOrder(context.Background(), "r2", "o-5"); err != ErrNotFound {
		t.Fatalf("boshqa restoran: %v", err)
	}
	if err := e.s.RetryOrder(context.Background(), "r1", "o-5"); err != nil {
		t.Fatal(err)
	}
}

func TestPosterStatusAcceptsAndCancelWarns(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "6", nil)
	e.addOrder(t, "7", nil)
	e.tick(15 * time.Second)
	if len(e.fp.created) != 2 {
		t.Fatal("yuborilmadi")
	}
	e.fp.mu.Lock()
	e.fp.incoming[0]["status"] = "1"
	e.fp.incoming[1]["status"] = 7
	e.fp.mu.Unlock()
	e.tick(15 * time.Second)
	e.tick(15 * time.Second)

	if len(e.orders.accepted) != 1 || e.orders.accepted[0] != "o-6" {
		t.Fatalf("qabul: %v", e.orders.accepted)
	}
	p7, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-7")
	if p7.PosterStatus != poster.IncomingCanceled || !strings.Contains(p7.Warning, "bekor") {
		t.Fatalf("bekor: %+v", p7)
	}
	list, _ := e.s.OrderPushes(context.Background(), "r1")
	if len(list) != 2 {
		t.Fatalf("ro'yxat: %d", len(list))
	}
}

func TestHasMarkerExact(t *testing.T) {
	if hasMarker("OnDex #12 | Naqd", "OnDex #123") || !hasMarker("x | OnDex #123 | Naqd", "OnDex #123") ||
		hasMarker("OnDex #123-4", "OnDex #123") || !hasMarker("OnDex #12-1 OnDex #12", "OnDex #12") {
		t.Fatal("belgi aniq solishtirilmadi")
	}
}

func TestImportLinksSameNameProduct(t *testing.T) {
	s, menu, fp := newSvc(t)
	ctx := context.Background()
	existing, _ := menu.SaveProduct(ctx, "r1", CatalogProduct{Name: "HotDog Mini ", ImageURL: "https://cdn.ondex.uz/eski.webp", Available: true})
	if _, _, err := s.Connect(ctx, "r1", "b1", testToken, "1"); err != nil {
		t.Fatal(err)
	}
	fp.products = []map[string]any{prod("6", "hotdog mini", 1800000, 1800000, "1")}
	res, err := s.SyncMenu(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 0 || len(menu.byID) != 1 {
		t.Fatalf("dublikat yaratildi: %+v, %d taom", res, len(menu.byID))
	}
	m, _ := s.d.Store.ProductMap(ctx, "r1", ProviderPoster)
	if m["6"] != existing || menu.byID[existing].PriceTiyin != 1800000 {
		t.Fatalf("bog'lanmadi: %v %+v", m, menu.byID[existing])
	}
}

func TestAwaitingPaymentNotPushedUntilPaid(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "8", func(o *OrderInfo) { o.AwaitingPayment = true })
	e.tick(15 * time.Second)
	if len(e.fp.created) != 0 {
		t.Fatal("to'lanmagan onlayn buyurtma yuborildi")
	}
	e.orders.mu.Lock()
	e.orders.list[0].AwaitingPayment, e.orders.list[0].Prepaid = false, true
	e.orders.mu.Unlock()
	e.tick(15 * time.Second)
	if len(e.fp.created) != 1 || e.fp.created[0].Payment == nil {
		t.Fatalf("to'langach yuborilishi kerak edi: %+v", e.fp.created)
	}
}

// getIncomingOrders qabul qilinganini qaytarmasa ham holat bittalab so'raladi.
func TestStatusFallbackToSingleLookup(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "9", nil)
	e.tick(15 * time.Second)
	e.fp.mu.Lock()
	e.fp.incoming[0]["status"] = 1
	e.fp.hideAccepted = true
	e.fp.mu.Unlock()
	e.tick(15 * time.Second)
	if len(e.orders.accepted) != 1 {
		t.Fatalf("qabul aniqlanmadi: %v", e.orders.accepted)
	}
}
