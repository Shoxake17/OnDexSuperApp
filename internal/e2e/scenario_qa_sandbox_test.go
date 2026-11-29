package e2e

import (
	"testing"
)

// ONDEXECOSY-509: QA sandbox. B restorani — "Shaddiy Test": oddiy mijoz
// (va anonim, va tashqi agent) uni ko'rmaydi va unga buyurtma bera olmaydi;
// QA akkaunti (begona-mijoz) FAQAT uni ko'radi va haqiqiy restoranga
// buyurtma bera olmaydi.
func TestQASandbox(t *testing.T) {
	w := NewWorldWith(t, "QA sandbox: test restorani faqat Shaddiy'ga (509)", Options{
		QAPhones: []string{"+998900000003"}, QAKey: "e2e-qa", QARestaurants: []string{RestB},
	})
	qa := w.Other
	has := func(list []any, id string) bool {
		for _, x := range list {
			if m, _ := x.(map[string]any); m["id"] == id {
				return true
			}
		}
		return false
	}

	w.Step(t, "anonim va oddiy mijoz test restoranini ko'rmaydi", func(t *testing.T) {
		for _, a := range []*Actor{nil, w.Customer} {
			var list []any
			w.Do(t, a, "GET", "/restaurants", nil).Expect(t, 200).JSON(t, &list)
			if has(list, RestB) || !has(list, RestA) {
				t.Fatalf("ro'yxat noto'g'ri: B bor=%v, A bor=%v", has(list, RestB), has(list, RestA))
			}
			w.Do(t, a, "GET", "/restaurants/"+RestB, nil).Expect(t, 404)
			w.Do(t, a, "GET", "/restaurants/"+RestB+"/menu", nil).Expect(t, 404)
		}
	})
	w.Step(t, "QA akkaunti faqat test restoranini ko'radi", func(t *testing.T) {
		var list []any
		w.Do(t, qa, "GET", "/restaurants", nil).Expect(t, 200).JSON(t, &list)
		if !has(list, RestB) || has(list, RestA) {
			t.Fatalf("QA ro'yxati noto'g'ri: B bor=%v, A bor=%v", has(list, RestB), has(list, RestA))
		}
		w.Do(t, qa, "GET", "/restaurants/"+RestB+"/menu", nil).Expect(t, 200)
	})
	w.Step(t, "buyurtma chegarasi ikki tomonga ham yopiq", func(t *testing.T) {
		w.Do(t, w.Customer, "POST", "/orders", map[string]any{
			"items": Cart(ProdB, 1), "payment_method": "cash", "idempotency_key": "qa-sb-1",
		}).Expect(t, 404)
		w.Do(t, qa, "POST", "/orders", map[string]any{
			"items": Cart(ProdOsh, 1), "payment_method": "cash", "idempotency_key": "qa-sb-2",
		}).Expect(t, 404)
		w.PlaceOrder(t, qa, Cart(ProdB, 1), "cash", "qa-sb-3")
	})
	w.Step(t, "test buyurtmasi platforma statistikasiga kirmaydi", func(t *testing.T) {
		st := w.Do(t, w.Admin, "GET", "/admin/stats?period=today", nil).Expect(t, 200).Map(t)
		if n, _ := st["orders_today"].(float64); n != 0 {
			t.Fatalf("orders_today = %v, test buyurtmasi hisoblanmasligi kerak", n)
		}
		if n, _ := st["restaurants_total"].(float64); n != 1 {
			t.Fatalf("restaurants_total = %v, test restorani sanalmasligi kerak", n)
		}
	})
}
