package kassa

import (
	"context"
	"fmt"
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
	status   map[string]string // o'zgargan holatlar (yo'q bo'lsa OrderInfo.Status)
	dinePay  map[string]DineInPayment
}

func (f *fakeOrders) cur(id string) string {
	if st, ok := f.status[id]; ok {
		return st
	}
	for _, o := range f.list {
		if o.ID == id {
			return o.Status
		}
	}
	return ""
}

func (f *fakeOrders) set(id, st string) {
	if f.status == nil {
		f.status = map[string]string{}
	}
	f.status[id] = st
}

func (f *fakeOrders) Status(_ context.Context, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cur(id), nil
}

func (f *fakeOrders) Advance(_ context.Context, id, to string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur(id) == "created" {
		f.accepted = append(f.accepted, id)
	}
	f.set(id, to)
	return nil
}

func (f *fakeOrders) Reject(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur(id) != "created" {
		return ErrNotAllowed
	}
	f.set(id, "rejected")
	return nil
}

func (f *fakeOrders) DineInPayment(_ context.Context, id string) (DineInPayment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dinePay[id], nil
}

// SetStatus — kuryer/OnDex tomonidagi o'zgarish (sinov uchun).
func (f *fakeOrders) SetStatus(id, st string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set(id, st)
}

func (f *fakeOrders) Recent(_ context.Context, _ string, since time.Time) ([]OrderInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []OrderInfo
	for _, o := range f.list {
		if o.CreatedAt.After(since) {
			out = append(out, o)
		}
	}
	return out, nil
}

func (f *fakeOrders) Accept(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accepted = append(f.accepted, id)
	f.set(id, "accepted")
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
	e.now = e.now.Add(time.Second)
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
		AddressText:      "Chust, Navoiy 5",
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
		req.Phone != "" || req.FirstName != "" || req.Payment != nil { // ONDEXECOSY-691: shaxsiy ma'lumot yo'q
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

// Poster'da bekor: yangi buyurtma OnDex'da rad etiladi; qabul qilingani -
// ogohlantirish (OnDex qoidasi restoranga bekor qildirmaydi).
func TestPosterCancelRejectsNewWarnsAccepted(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "6", nil)
	e.addOrder(t, "7", func(o *OrderInfo) { o.Status = "accepted" })
	e.tick(5 * time.Second)
	if len(e.fp.created) != 2 {
		t.Fatal("yuborilmadi")
	}
	e.fp.mu.Lock()
	e.fp.incoming[0]["status"] = 7
	e.fp.incoming[1]["status"] = "7"
	e.fp.mu.Unlock()
	e.tick(5 * time.Second)

	if st, _ := e.orders.Status(context.Background(), "o-6"); st != "rejected" {
		t.Fatalf("yangi buyurtma rad etilishi kerak edi: %s", st)
	}
	p7, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-7")
	if !p7.Done || !strings.Contains(p7.Warning, "bekor") {
		t.Fatalf("qabul qilingan: %+v", p7)
	}
	if st, _ := e.orders.Status(context.Background(), "o-7"); st != "accepted" {
		t.Fatalf("qabul qilingan buyurtma o'zgarmasligi kerak: %s", st)
	}
}

// To'liq oqim: Poster'da qabul -> tayyorlanmoqda -> tayyor; kuryer oldi ->
// Poster'da "yo'lda"; yetkazildi -> "yetkazildi" va kuzatuv tugaydi.
func TestFullFlowPosterAndOnDexInSync(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "10", nil)
	e.tick(5 * time.Second)
	tx := e.fp.accept(0)
	e.tick(5 * time.Second)
	st := func() string { s, _ := e.orders.Status(context.Background(), "o-10"); return s }
	if st() != "accepted" {
		t.Fatalf("qabul: %s", st())
	}
	e.fp.setTx(tx, 1, 20)
	e.tick(5 * time.Second)
	if st() != "preparing" {
		t.Fatalf("tayyorlanmoqda: %s", st())
	}
	e.fp.setTx(tx, 1, 30)
	e.tick(5 * time.Second)
	if st() != "ready" {
		t.Fatalf("tayyor: %s", st())
	}
	e.orders.SetStatus("o-10", "picked_up")
	e.tick(5 * time.Second)
	e.orders.SetStatus("o-10", "delivered")
	e.tick(5 * time.Second)
	e.tick(5 * time.Second)
	if strings.Join(e.fp.stages, ",") != tx+":40,"+tx+":50" {
		t.Fatalf("Poster'ga yozilgan bosqichlar: %v", e.fp.stages)
	}
	p, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-10")
	if !p.Done || p.PushedStage != 50 || p.CheckStatus != poster.CheckClosed || p.PosterStage != poster.StageClosed {
		t.Fatalf("holat: %+v", p)
	}
	// ONDEXECOSY-677: naqd buyurtma - chek OnDex jami bilan naqd yopiladi.
	if want := fmt.Sprintf("%s:%d.00:0.00", tx, p.TotalTiyin/100); strings.Join(e.fp.closed, ",") != want {
		t.Fatalf("yopilish: %v, kutilgan %s", e.fp.closed, want)
	}
}

// Chek to'landi (yopildi) - tayyorlash bosqichlari o'tkazib yuborilgan
// bo'lsa ham OnDex'da "tayyor"; chek o'chirilsa (qabul qilingan) - ogohlantirish.
func TestCheckClosedMeansReadyAndRemovedWarns(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "11", nil)
	e.addOrder(t, "12", nil)
	e.tick(5 * time.Second)
	tx1, tx2 := e.fp.accept(0), e.fp.accept(1)
	e.fp.setTx(tx1, 2, 60)
	e.fp.setTx(tx2, 3, 70)
	e.tick(5 * time.Second)
	if s, _ := e.orders.Status(context.Background(), "o-11"); s != "ready" {
		t.Fatalf("to'langan chek: %s", s)
	}
	p, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-12")
	if !p.Done || !strings.Contains(p.Warning, "bekor") {
		t.Fatalf("o'chirilgan chek: %+v", p)
	}
}

// ONDEXECOSY-685: OnDex'da rad etilgan (Poster'da hali yangi). Poster API
// onlayn buyurtmani bekor qila olmaydi - ogohlantirish (bir marta) va kuzatuv
// DAVOM etadi: kassir keyin qabul qilsa ochilgan chek o'chiriladi, bekor
// qilsa kuzatuv tugaydi.
func TestRejectedInOnDexKeepsWatchingUntilPoster(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "13", nil)
	e.addOrder(t, "14", nil)
	e.tick(5 * time.Second)
	e.orders.SetStatus("o-13", "rejected")
	e.orders.SetStatus("o-14", "rejected")
	e.tick(5 * time.Second)
	e.tick(5 * time.Second)
	p, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-13")
	if p.Done || strings.Count(p.Warning, "qo'lda bekor") != 1 {
		t.Fatalf("Poster javobigacha kuzatiladi, ogohlantirish bir marta: %+v", p)
	}
	tx := e.fp.accept(0) // kassir baribir qabul qildi - chek ochildi
	e.fp.mu.Lock()
	e.fp.incoming[1]["status"] = 7 // ikkinchisini bekor qildi
	e.fp.mu.Unlock()
	e.tick(5 * time.Second)
	p, _ = e.st.GetOrderPush(context.Background(), ProviderPoster, "o-13")
	if !p.Done || strings.Join(e.fp.removed, ",") != tx || p.CheckStatus != poster.CheckRemoved {
		t.Fatalf("OnDex'da rad etilgan buyurtma cheki o'chirilishi kerak: %+v, o'chirilgan: %v", p, e.fp.removed)
	}
	if p2, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-14"); !p2.Done {
		t.Fatalf("Poster'da bekor qilingach kuzatuv tugashi kerak: %+v", p2)
	}
}

// ONDEXECOSY-706: Poster qabul qilinmagan onlayn buyurtmaga ham chek ochadi.
// OnDex'da rad etilsa shu chek o'chiriladi - onlayn buyurtma "yangi"
// navbatdan chiqadi, kassirga qo'lda ish va ogohlantirish qolmaydi.
func TestRejectedInOnDexRemovesPendingCheck(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "15", nil)
	e.tick(5 * time.Second)
	tx := e.fp.pending(0)
	e.orders.SetStatus("o-15", "rejected")
	e.tick(5 * time.Second)
	p, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-15")
	if !p.Done || p.CheckStatus != poster.CheckRemoved || strings.Join(e.fp.removed, ",") != tx {
		t.Fatalf("kutilmagan chek avtomatik o'chirilishi kerak: %+v, o'chirilgan: %v", p, e.fp.removed)
	}
	if strings.Contains(p.Warning, "qo'lda") {
		t.Fatalf("avtomatik bekor qilinganda qo'lda ogohlantirish bo'lmasligi kerak: %q", p.Warning)
	}
	e.fp.mu.Lock()
	st := e.fp.incoming[0]["status"]
	e.fp.mu.Unlock()
	if st != 1 {
		t.Fatalf("onlayn buyurtma 'yangi' navbatda qoldi: %v", st)
	}
	e.tick(5 * time.Second) // tugagan - qayta o'chirmaydi
	if len(e.fp.removed) != 1 {
		t.Fatalf("chek ikki marta o'chirildi: %v", e.fp.removed)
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

// Chek yopilgan (to'langan) bo'lsa Poster'ga bosqich yozilmaydi; yetkazilgach
// kuzatuv tugaydi. Poster rad etsa (API xatosi) har aylanishda qayta urinilmaydi.
func TestClosedCheckNotPushedAndAPIErrorNotRetried(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "20", nil)
	e.addOrder(t, "21", nil)
	e.tick(5 * time.Second)
	tx1, tx2 := e.fp.accept(0), e.fp.accept(1)
	e.fp.setTx(tx1, 2, 60)
	e.tick(5 * time.Second)
	e.orders.SetStatus("o-20", "delivered")
	e.tick(5 * time.Second)
	p, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-20")
	if !p.Done || len(e.fp.stages) != 0 {
		t.Fatalf("yopilgan chek: %+v, yozilgan: %v", p, e.fp.stages)
	}

	tablets.Store("r1", "999") // noto'g'ri kassa apparati -> Poster rad etadi
	defer tablets.Delete("r1")
	e.orders.SetStatus("o-21", "picked_up")
	for range 4 {
		e.tick(5 * time.Second)
	}
	p, _ = e.st.GetOrderPush(context.Background(), ProviderPoster, "o-21")
	if p.PushedStage != 40 || !strings.Contains(p.Warning, "yozilmadi") || len(e.fp.stages) != 0 {
		t.Fatalf("rad etilgan yozuv: %+v %v (tx %s)", p, e.fp.stages, tx2)
	}
}

// Chek to'langach (yopildi) kuryer yetkazdi: chek oldin o'qilmagan bo'lsa ham
// yozishdan oldin o'qiladi - yopiq chekka bosqich yuborilmaydi, kuzatuv tugaydi.
func TestDeliveredReadsCheckBeforePush(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "30", nil)
	e.tick(5 * time.Second)
	tx := e.fp.accept(0)
	e.tick(5 * time.Second)
	e.fp.setTx(tx, 2, 60) // Poster'da to'landi
	e.orders.SetStatus("o-30", "delivered")
	e.tick(5 * time.Second)
	p, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-30")
	if len(e.fp.stages) != 0 || !p.Done || p.CheckStatus != 2 || p.Warning != "" {
		t.Fatalf("yopiq chekka yozildi yoki kuzatuv tugamadi: %+v %v", p, e.fp.stages)
	}
}

// ONDEXECOSY-679: stol buyurtmasi - stol cheki (serviceMode 1, Poster stoli
// nomi bo'yicha); berilgach ham hisob to'lanmaguncha ochiq; to'langach naqd/
// naqdsiz ulush bo'yicha yopiladi.
func TestDineInCheckClosedWhenBillPaid(t *testing.T) {
	e := newOrderEnv(t, true)
	e.addOrder(t, "21", func(o *OrderInfo) {
		o.Type, o.Status, o.TableLabel, o.DeliveryFeeTiyin, o.TotalTiyin = "dine_in", "accepted", "vip", 0, 3600000
		o.AddressText = ""
	})
	e.tick(5 * time.Second)
	if len(e.fp.direct) != 1 {
		t.Fatalf("stol buyurtmasi chek bo'lishi kerak: %d", len(e.fp.direct))
	}
	req := e.fp.direct[0]
	if req["serviceMode"] != float64(1) || req["tableId"] != float64(12) || req["autoAccept"] != true {
		t.Fatalf("stol cheki so'rovi: %+v", req)
	}
	e.orders.SetStatus("o-21", "served")
	e.tick(5 * time.Second)
	p, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-21")
	if p.Done || p.CheckStatus != poster.CheckOpen || len(e.fp.closed) != 0 {
		t.Fatalf("hisob to'lanmaguncha chek ochiq qolishi kerak: %+v %v", p, e.fp.closed)
	}
	e.orders.mu.Lock()
	e.orders.dinePay = map[string]DineInPayment{"o-21": {Paid: true, CashTiyin: 1000000, CashlessTiyin: 3000000}}
	e.orders.mu.Unlock()
	e.tick(5 * time.Second)
	p, _ = e.st.GetOrderPush(context.Background(), ProviderPoster, "o-21")
	// 36 000 so'm: naqd 1/4 = 9 000, qolgani karta.
	if !p.Done || p.CheckStatus != poster.CheckClosed || strings.Join(e.fp.closed, ",") != "7000:9000.00:27000.00" {
		t.Fatalf("stol cheki ulush bo'yicha yopilishi kerak: %+v %v", p, e.fp.closed)
	}
}
