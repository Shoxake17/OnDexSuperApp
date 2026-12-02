package payments

import (
	"context"
	"errors"
	"testing"
	"time"

	"chustapp/internal/kit/outbox"
)

// obRepo — memRepo + outbox (UpdateWithEvents).
type obRepo struct {
	*memRepo
	st *outbox.MemoryStore
}

func (r *obRepo) UpdateWithEvents(ctx context.Context, p *Payment, evs []outbox.Event) error {
	if err := r.Update(ctx, p); err != nil {
		return err
	}
	r.st.Add(evs...)
	return nil
}

// flakyOrders — buyurtma tomoni birinchi marta xato beradi (ErrConflict,
// baza uzilishi va h.k.).
type flakyOrders struct {
	fakeOrders
	fails int
}

func (f *flakyOrders) OnPaymentHeld(ctx context.Context, id string) error {
	if f.fails > 0 {
		f.fails--
		return errors.New("buyurtma vaqtincha yangilanmadi")
	}
	return f.fakeOrders.OnPaymentHeld(ctx, id)
}

// ★ MM-2.2 tuzatgan bo'shliq: to'lov "paid" saqlandi, buyurtmaga xabar
// yiqildi. Avval provayderning keyingi callback'i `p.Status == status`
// tufayli jim qaytardi va buyurtma ABADIY "to'lov kutilmoqda" da qolardi.
// Endi xabar outbox hodisasi: qayta urinishda buyurtma yangilanadi.
func TestPaidNotificationRetriedViaOutbox(t *testing.T) {
	ctx := context.Background()
	st := outbox.NewMemoryStore()
	repo := &obRepo{memRepo: newMemRepo(), st: st}
	ord := &flakyOrders{fakeOrders: fakeOrders{amount: 1_000}, fails: 1}
	svc, err := NewService(repo, &fakeProvider{status: StatusPaid}, ord, func() string { return "pay-1" },
		Options{NotifyURL: "https://api.example/callback"})
	if err != nil {
		t.Fatal(err)
	}
	disp := outbox.NewDispatcher(st, outbox.Config{BaseBackoff: time.Millisecond, MaxBackoff: time.Millisecond})
	svc.WithOutbox(disp).RegisterOutbox(disp)

	p, err := svc.StartForOrder(ctx, "order-1", "c", "r", "d", "", false)
	if err != nil {
		t.Fatal(err)
	}
	cb := CallbackData{PaymentID: p.ID, Status: StatusPaid, AmountTiyin: 1_000,
		SignatureChecked: true, SignatureValid: true}
	if err := svc.HandleCallback(ctx, cb); err != nil {
		t.Fatal(err)
	}
	disp.Drain(ctx) // birinchi urinish: buyurtma yangilanmadi
	if ord.held != 0 {
		t.Fatal("birinchi urinish xato berishi kerak edi")
	}
	// Provayder callback'ni takrorlaydi - to'lov allaqachon paid, jim qaytadi.
	if err := svc.HandleCallback(ctx, cb); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond) // backoff tugashi
	disp.Drain(ctx)
	if ord.held != 1 {
		t.Fatalf("buyurtma qayta urinishda xabar olishi kerak edi (held=%d)", ord.held)
	}
	if s, _ := st.Stats(ctx); s.Pending != 0 || s.Dead != 0 {
		t.Fatalf("navbat bo'sh bo'lishi kerak: %+v", s)
	}
}
