package reservation

import (
	"context"
	"sync"
	"testing"
	"time"
)

type fakeKassa struct {
	mu     sync.Mutex
	busy   map[string]bool
	booked chan Reservation
}

func (k *fakeKassa) BusyTables(_ context.Context, _ string, _ []string, _, _ time.Time) map[string]bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.busy
}

func (k *fakeKassa) Booked(_ context.Context, r Reservation) { k.booked <- r }

func (k *fakeKassa) wait(t *testing.T) Reservation {
	t.Helper()
	select {
	case r := <-k.booked:
		return r
	case <-time.After(2 * time.Second):
		t.Fatal("bron kassaga yuborilmadi")
		return Reservation{}
	}
}

// ONDEXECOSY-695: Poster'da band stol tanlanmaydi; tasdiqlangan bron kassaga ketadi.
func TestKassaBusyTablesAndBooked(t *testing.T) {
	f := newFix(t)
	k := &fakeKassa{busy: map[string]bool{"4": true}, booked: make(chan Reservation, 4)}
	f.svc.d.Kassa = k
	ctx := context.Background()

	res := f.create(t, "c1", 3, evening, MethodCard)
	if res.Reservation.TableID != "v6" {
		t.Fatalf("Poster'da band 4-stol o'rniga keyingisi: %+v", res.Reservation)
	}
	select {
	case r := <-k.booked:
		t.Fatalf("held (to'lanmagan) bron kassaga ketmasligi kerak: %+v", r)
	default:
	}
	if err := f.svc.OnDepositPaid(ctx, res.Reservation.ID); err != nil {
		t.Fatal(err)
	}
	if got := k.wait(t); got.ID != res.Reservation.ID || got.TableLabel != "VIP-1" {
		t.Fatalf("to'langan bron kassaga: %+v", got)
	}

	// Hamma mos stol Poster'da band - bron yo'q.
	k.mu.Lock()
	k.busy = map[string]bool{"4": true, "VIP-1": true}
	k.mu.Unlock()
	if _, err := f.svc.Create(ctx, CreateInput{RestaurantID: rid, CustomerID: "c2", StartsAt: evening.Add(3 * time.Hour),
		PartySize: 3, Method: MethodCard}); err != ErrNoTable {
		t.Fatalf("ErrNoTable kutilgan: %v", err)
	}

	// Zakladsiz bron darhol tasdiqlanadi va kassaga ketadi.
	s, _ := f.svc.Settings(ctx, rid)
	s.DepositPerPersonTiyin, s.ZoneDeposits = 0, nil
	if _, err := f.svc.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	k.mu.Lock()
	k.busy = nil
	k.mu.Unlock()
	r2 := f.create(t, "c3", 2, evening.Add(3*time.Hour), "")
	if got := k.wait(t); got.ID != r2.Reservation.ID {
		t.Fatalf("zakladsiz bron kassaga: %+v", got)
	}
}
