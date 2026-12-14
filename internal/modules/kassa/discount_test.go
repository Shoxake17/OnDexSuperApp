package kassa

import (
	"testing"

	"chustapp/internal/modules/kassa/poster"
)

// ONDEXECOSY-678: chegirma chek qatorlariga tiyinigacha aniq taqsimlanadi.
func TestSpreadDiscountExact(t *testing.T) {
	cases := []struct {
		prods    []poster.IncomingProduct
		discount int64
	}{
		{[]poster.IncomingProduct{{ProductID: "1", Count: 3, Price: 2500000}}, 700000},
		{[]poster.IncomingProduct{{ProductID: "1", Count: 3, Price: 1000}, {ProductID: "2", Count: 7, Price: 333}}, 1001},
		{[]poster.IncomingProduct{{ProductID: "1", Count: 1, Price: 1800000}, {ProductID: "2", Count: 2, Price: 450000}}, 270000},
	}
	for i, c := range cases {
		var before, after int64
		counts := map[string]int{}
		for _, p := range c.prods {
			before += p.Price * int64(p.Count)
			counts[p.ProductID] += p.Count
		}
		out := SpreadDiscount(c.prods, c.discount)
		for _, p := range out {
			after += p.Price * int64(p.Count)
			counts[p.ProductID] -= p.Count
			if p.Price <= 0 || p.Count <= 0 {
				t.Fatalf("%d: noto'g'ri qator %+v", i, p)
			}
		}
		if after != before-c.discount {
			t.Fatalf("%d: summa %d, kutilgan %d (%+v)", i, after, before-c.discount, out)
		}
		for id, n := range counts {
			if n != 0 {
				t.Fatalf("%d: %s soni o'zgardi: %d", i, id, n)
			}
		}
	}
	// Chegirma qatorlardan katta - o'zgarmaydi.
	in := []poster.IncomingProduct{{ProductID: "1", Count: 1, Price: 100}}
	if out := SpreadDiscount(in, 100); len(out) != 1 || out[0].Price != 100 {
		t.Fatalf("to'liq chegirma o'zgartirmasligi kerak: %+v", out)
	}
}

func TestOrderDiscount(t *testing.T) {
	o := &OrderInfo{Lines: []OrderLine{{Qty: 2, PriceTiyin: 1000000}}, DeliveryFeeTiyin: 800000, TotalTiyin: 2500000}
	if d := orderDiscount(o); d != 300000 {
		t.Fatalf("chegirma %d", d)
	}
	o.TotalTiyin = 2800000
	if d := orderDiscount(o); d != 0 {
		t.Fatalf("chegirmasiz %d", d)
	}
}
