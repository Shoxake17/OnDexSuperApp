package kassa

import (
	"context"
	"strings"
	"testing"
	"time"

	"chustapp/internal/modules/kassa/poster"
)

// ONDEXECOSY-704: "naqd chekni kassir yopadi" yoqilgan - yetkazilgan naqd
// buyurtma cheki OnDex tomonidan yopilmaydi (fiskal chek kassada), kuzatish tugaydi.
func TestCashByCashierLeavesDeliveredCashCheckOpen(t *testing.T) {
	e := newOrderEnv(t, true)
	if err := e.s.SetCashByCashier(context.Background(), "r1", true); err != nil {
		t.Fatal(err)
	}
	e.addOrder(t, "30", nil)
	e.tick(5 * time.Second)
	tx := e.fp.accept(0)
	e.tick(5 * time.Second)
	e.orders.SetStatus("o-30", "picked_up")
	e.tick(5 * time.Second)
	e.orders.SetStatus("o-30", "delivered")
	e.tick(5 * time.Second)
	e.tick(5 * time.Second)
	if strings.Join(e.fp.stages, ",") != tx+":40,"+tx+":50" {
		t.Fatalf("bosqichlar baribir yoziladi: %v", e.fp.stages)
	}
	p, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-30")
	if !p.Done || len(e.fp.closed) != 0 || p.CheckStatus == poster.CheckClosed {
		t.Fatalf("naqd chek kassirga qolishi kerak: %+v %v", p, e.fp.closed)
	}
}

// Naqd ulushli stol hisobi ham kassirga qoladi.
func TestCashByCashierLeavesDineInCashCheckOpen(t *testing.T) {
	e := newOrderEnv(t, true)
	if err := e.s.SetCashByCashier(context.Background(), "r1", true); err != nil {
		t.Fatal(err)
	}
	e.addOrder(t, "31", func(o *OrderInfo) {
		o.Type, o.Status, o.TableLabel, o.DeliveryFeeTiyin, o.TotalTiyin = "dine_in", "accepted", "vip", 0, 3600000
		o.AddressText = ""
	})
	e.tick(5 * time.Second)
	e.orders.SetStatus("o-31", "served")
	e.orders.mu.Lock()
	e.orders.dinePay = map[string]DineInPayment{"o-31": {Paid: true, CashTiyin: 1000000, CashlessTiyin: 3000000}}
	e.orders.mu.Unlock()
	e.tick(5 * time.Second)
	p, _ := e.st.GetOrderPush(context.Background(), ProviderPoster, "o-31")
	if !p.Done || len(e.fp.closed) != 0 {
		t.Fatalf("naqd ulushli stol cheki kassirga qolishi kerak: %+v %v", p, e.fp.closed)
	}
}

// Ulanish yo'q - sozlama saqlanmaydi; qayta ulash sozlamani o'chirmaydi.
func TestCashByCashierSettingPersists(t *testing.T) {
	e := newOrderEnv(t, false)
	ctx := context.Background()
	if err := e.s.SetCashByCashier(ctx, "yoq", true); err != ErrNotConnected {
		t.Fatalf("ulanmagan restoran: %v", err)
	}
	if err := e.s.SetCashByCashier(ctx, "r1", true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.Connect(ctx, "r1", "b1", testToken, "1"); err != nil {
		t.Fatal(err)
	}
	c, err := e.st.GetConnection(ctx, "r1", ProviderPoster)
	if err != nil || !c.CashByCashier {
		t.Fatalf("qayta ulashdan keyin sozlama saqlanishi kerak: %+v %v", c, err)
	}
}
