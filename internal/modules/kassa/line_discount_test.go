package kassa

import (
	"testing"
	"time"

	"chustapp/internal/modules/kassa/poster"
)

// ONDEXECOSY-705: aksiya faqat bitta taomga tushgan - Poster chekida
// chegirma aynan o'sha qatorda, boshqa taom to'liq narxda (prod 2026-12-17:
// avval 5% hamma qatorga taqsimlanardi).
func TestLineDiscountStaysOnItsLine(t *testing.T) {
	e := newOrderEnv(t, true)
	pid := e.productID(t)
	e.addOrder(t, "40", func(o *OrderInfo) {
		o.LineDiscounts = true
		o.Lines = []OrderLine{
			{ProductID: pid, Name: "HotDog Mini", Qty: 1, PriceTiyin: 1800000},
			{ProductID: pid, Name: "HotDog Mini", Qty: 3, PriceTiyin: 1800000, DiscountTiyin: 1080001},
		}
		o.DiscountTiyin = 1080001
		o.TotalTiyin = 1800000*4 - 1080001 + o.DeliveryFeeTiyin
	})
	e.tick(5 * time.Second)
	got := sentProducts(t, e)
	// 3 x 18 000 - 10 800.01 = 43 199.99 -> 2 x 14 400.00 + 1 x 14 399.99.
	want := []poster.IncomingProduct{
		{ProductID: "6", Count: 1, Price: 1800000},
		{ProductID: "6", Count: 1, Price: 1439999},
		{ProductID: "6", Count: 2, Price: 1440000},
	}
	if !sameLines(got, want) || lineSum(got) != 1800000*4-1080001 {
		t.Fatalf("qatorlar: %+v", got)
	}
}

// Qatorga sig'maydigan chegirma (bepul taom) qolgan qatorlarga
// mutanosib - chek jami baribir OnDex jamiga teng.
func TestLineDiscountLeftoverSpread(t *testing.T) {
	e := newOrderEnv(t, true)
	pid := e.productID(t)
	e.addOrder(t, "41", func(o *OrderInfo) {
		o.LineDiscounts = true
		o.Lines = []OrderLine{
			{ProductID: pid, Name: "HotDog Mini", Qty: 1, PriceTiyin: 1800000, DiscountTiyin: 1800000},
			{ProductID: pid, Name: "HotDog Mini", Qty: 1, PriceTiyin: 1800000},
		}
		o.DiscountTiyin = 1800000
		o.TotalTiyin = 1800000 + o.DeliveryFeeTiyin
	})
	e.tick(5 * time.Second)
	if got := sentProducts(t, e); lineSum(got) != 1800000 {
		t.Fatalf("chek jami OnDex'ga teng bo'lishi kerak: %+v", got)
	}
}

// Eski buyurtma (qator chegirmasi yo'q) - avvalgidek mutanosib.
func TestNoLineDiscountsKeepsProportionalSpread(t *testing.T) {
	e := newOrderEnv(t, true)
	pid := e.productID(t)
	e.addOrder(t, "42", func(o *OrderInfo) {
		o.Lines = []OrderLine{
			{ProductID: pid, Name: "HotDog Mini", Qty: 1, PriceTiyin: 1800000},
			{ProductID: pid, Name: "HotDog Mini", Qty: 1, PriceTiyin: 1800000},
		}
		o.DiscountTiyin = 360000
		o.TotalTiyin = 3600000 - 360000 + o.DeliveryFeeTiyin
	})
	e.tick(5 * time.Second)
	got := sentProducts(t, e)
	if len(got) != 2 || got[0].Price != 1620000 || got[1].Price != 1620000 {
		t.Fatalf("mutanosib taqsimot: %+v", got)
	}
}

func sentProducts(t *testing.T, e *orderEnv) []poster.IncomingProduct {
	t.Helper()
	e.fp.mu.Lock()
	defer e.fp.mu.Unlock()
	if len(e.fp.created) != 1 {
		t.Fatalf("bitta buyurtma yuborilishi kerak edi: %d", len(e.fp.created))
	}
	return e.fp.created[0].Products
}

func lineSum(ps []poster.IncomingProduct) int64 {
	var s int64
	for _, p := range ps {
		s += p.Price * int64(p.Count)
	}
	return s
}

func sameLines(a, b []poster.IncomingProduct) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ProductID != b[i].ProductID || a[i].Count != b[i].Count || a[i].Price != b[i].Price {
			return false
		}
	}
	return true
}
