package kassa

import (
	"context"
	"testing"
	"time"
)

// ONDEXECOSY-695: bron <-> Poster.
func TestReservationsPoster(t *testing.T) {
	e := newOrderEnv(t, true)
	ctx := context.Background()
	start := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC) // 19:00 Toshkent
	busy := e.s.BusyTables(ctx, "r1", []string{"Zal · 4", "5", "99"}, start, start.Add(2*time.Hour))
	if !busy["Zal · 4"] || busy["5"] || busy["99"] {
		t.Fatalf("Poster'da 4-stol band, 5 bo'sh, 99 Poster'da yo'q: %v", busy)
	}

	e.s.PushReservation(ctx, ReservationInfo{ID: "rsv1", RestaurantID: "r1", TableLabel: "5", PartySize: 3,
		StartsAt: start, EndsAt: start.Add(2 * time.Hour), DepositTiyin: 150_000_00, Comment: "deraza yonida"})
	e.fp.mu.Lock()
	got := append([]map[string]any(nil), e.fp.reservations...)
	e.fp.mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("bitta bron kutilgan: %v", got)
	}
	r := got[0]
	if r["table_id"] != float64(12) || r["guests_count"] != float64(3) || r["duration"] != float64(7200) ||
		r["date_reservation"] != "2026-12-20 19:00:00" || r["client_id"] != float64(42) {
		t.Fatalf("bron maydonlari: %v", r)
	}
	if r["phone"] != nil || r["first_name"] != nil {
		t.Fatalf("mijoz ma'lumoti ketmasligi kerak: %v", r)
	}
	if c, _ := r["comment"].(string); c != "OnDex bron #rsv1, zaklad 150000 so'm to'langan. deraza yonida" {
		t.Fatalf("izoh: %q", c)
	}

	// Poster'da yo'q stol - bron yuborilmaydi.
	e.s.PushReservation(ctx, ReservationInfo{ID: "rsv2", RestaurantID: "r1", TableLabel: "99", PartySize: 2,
		StartsAt: start, EndsAt: start.Add(time.Hour)})
	e.fp.mu.Lock()
	n := len(e.fp.reservations)
	e.fp.mu.Unlock()
	if n != 1 {
		t.Fatalf("stol topilmasa yuborilmaydi: %d", n)
	}
}

// Buyurtma flag'i o'chiq - Poster'ga umuman murojaat yo'q.
func TestReservationsPosterFlagOff(t *testing.T) {
	e := newOrderEnv(t, false)
	start := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)
	if b := e.s.BusyTables(context.Background(), "r1", []string{"4"}, start, start.Add(time.Hour)); len(b) != 0 {
		t.Fatalf("flag o'chiq: %v", b)
	}
	e.s.PushReservation(context.Background(), ReservationInfo{ID: "x", RestaurantID: "r1", TableLabel: "4",
		PartySize: 2, StartsAt: start, EndsAt: start.Add(time.Hour)})
	if len(e.fp.reservations) != 0 {
		t.Fatal("flag o'chiq - bron yuborilmaydi")
	}
}
