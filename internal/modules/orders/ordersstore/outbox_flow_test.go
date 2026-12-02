package ordersstore_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"chustapp/internal/kit/outbox"
	"chustapp/internal/modules/orders"
	"chustapp/internal/modules/orders/ordersstore"
)

type nopNotifier struct{}

func (nopNotifier) OrderCreated(*orders.Order)                      {}
func (nopNotifier) OrderStatusChanged(*orders.Order, orders.Status) {}

// flakyGateway — birinchi capture xato beradi (provayder vaqtincha o'chiq).
type flakyGateway struct {
	mu       sync.Mutex
	fails    int
	captured []int64
}

func (g *flakyGateway) CaptureForOrder(_ context.Context, _ string, amount int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fails > 0 {
		g.fails--
		return errors.New("provayder vaqtincha ishlamayapti")
	}
	g.captured = append(g.captured, amount)
	return nil
}
func (g *flakyGateway) ReleaseForOrder(context.Context, string) error { return nil }

func (g *flakyGateway) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.captured)
}

type cashbackWallet struct {
	mu       sync.Mutex
	cashback map[string]int
}

func (w *cashbackWallet) DebitForOrder(context.Context, string, string, int64) error  { return nil }
func (w *cashbackWallet) RefundForOrder(context.Context, string, string, int64) error { return nil }
func (w *cashbackWallet) CreditCashback(_ context.Context, orderID, _ string, _ int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cashback[orderID]++
	return nil
}

// MM-2.2: holat o'zgarishi bilan birga outbox hodisasi yoziladi; capture
// ChangeStatus ichida EMAS, dispatcher'da bajariladi va provayder xatosida
// qayta uriniladi - pul yo'qolmaydi, holat oxir-oqibat "paid".
func TestStatusChangeEffectsGoThroughOutbox(t *testing.T) {
	ctx := context.Background()
	st := outbox.NewMemoryStore()
	repo := ordersstore.NewMemoryOrderRepo().WithOutbox(st)
	gw := &flakyGateway{fails: 1}
	disp := outbox.NewDispatcher(st, outbox.Config{Workers: 2, Poll: 5 * time.Millisecond,
		BaseBackoff: time.Millisecond, MaxBackoff: 5 * time.Millisecond})
	n := 0
	svc := orders.NewService(repo, nopNotifier{}, func() string { n++; return "o-" + string(rune('0'+n)) }, nil).
		WithPayments(gw).WithOutbox(disp)
	svc.RegisterOutbox(disp)

	o, err := svc.Create(ctx, &orders.Order{
		CustomerID: "c1", RestaurantID: "r1",
		Items:         []orders.Item{{ProductID: "p1", Name: "Osh", Qty: 1, PriceTiyin: 1_200_000}},
		PaymentMethod: orders.PaymentCard, PaymentState: orders.PaymentAwaiting,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.OnPaymentHeld(ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ChangeStatus(ctx, o.ID, orders.StatusAccepted, orders.ActorRestaurant); err != nil {
		t.Fatal(err)
	}
	if gw.count() != 0 {
		t.Fatal("capture ChangeStatus ichida bajarilmasligi kerak (outbox rejimi)")
	}
	if s, _ := st.Stats(ctx); s.Pending != 1 {
		t.Fatalf("bitta kutayotgan hodisa kutilgan: %+v", s)
	}

	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { disp.Run(runCtx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		got, _ := repo.GetByID(ctx, o.ID)
		if got.PaymentState == orders.PaymentPaid {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf("to'lov holati paid bo'lmadi: %s", got.PaymentState)
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if gw.count() != 1 {
		t.Fatalf("capture aynan 1 marta muvaffaqiyatli bo'lishi kerak, %d", gw.count())
	}
	if _, failed, _ := disp.Counters(); failed < 1 {
		t.Fatal("birinchi urinish xato berib qayta urinilishi kerak edi")
	}
	if s, _ := st.Stats(ctx); s.Pending != 0 || s.Dead != 0 {
		t.Fatalf("navbat bo'sh bo'lishi kerak: %+v", s)
	}
}

// Outboxsiz (sinxron) yo'l o'zgarmagan: yetkazilmagan buyurtmaga keshbek yo'q.
func TestCashbackSyncPathUnchanged(t *testing.T) {
	ctx := context.Background()
	repo := ordersstore.NewMemoryOrderRepo()
	w := &cashbackWallet{cashback: map[string]int{}}
	svc := orders.NewService(repo, nopNotifier{}, func() string { return "o-1" }, nil).WithWallet(w)
	o, err := svc.Create(ctx, &orders.Order{CustomerID: "c1", RestaurantID: "r1",
		Items: []orders.Item{{ProductID: "p1", Name: "Osh", Qty: 1, PriceTiyin: 100}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []orders.Status{orders.StatusAccepted, orders.StatusPreparing} {
		if _, err := svc.ChangeStatus(ctx, o.ID, to, orders.ActorRestaurant); err != nil {
			t.Fatalf("%s: %v", to, err)
		}
	}
	if w.cashback[o.ID] != 0 {
		t.Fatal("yetkazilmagan buyurtmaga keshbek berilmasligi kerak")
	}
}
