package e2e

import "testing"

// kassaCashByCashier (ONDEXECOSY-704): "naqd chekni kassir yopadi".
//   - faqat restoran egasi; noto'g'ri tana 400; Poster ulanmagan restoran 409;
//   - standart o'chiq, yoqilgani holatda ko'rinadi, o'chirsa qaytadi.
//
// Chekni yopmaslik mantig'i kassa paketidagi unit testlarda (orders_cash_cashier_test.go).
func kassaCashByCashier(t *testing.T, w *World, base string) {
	t.Helper()
	path := base + "/cash-by-cashier"
	w.Do(t, w.Customer, "PUT", path, map[string]any{"enabled": true}).Expect(t, 403)
	w.Do(t, w.Owner, "PUT", path, map[string]any{}).Expect(t, 400)
	w.Do(t, w.Owner, "PUT", path, map[string]any{"enabled": "ha"}).Expect(t, 400)
	w.Do(t, w.Owner, "PUT", path, map[string]any{"enabled": true, "boshqa": 1}).Expect(t, 400)
	w.Do(t, w.OwnerB, "PUT", path, map[string]any{"enabled": true}).Expect(t, 409)

	state := func() bool {
		var st struct {
			Connection *struct {
				CashByCashier bool `json:"cash_by_cashier"`
			} `json:"connection"`
		}
		w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
		if st.Connection == nil {
			t.Fatal("ulanish holati yo'q")
		}
		return st.Connection.CashByCashier
	}
	if state() {
		t.Fatal("standart o'chiq bo'lishi kerak")
	}
	w.Do(t, w.Owner, "PUT", path, map[string]any{"enabled": true}).Expect(t, 204)
	if !state() {
		t.Fatal("yoqilgani holatda ko'rinmadi")
	}
	w.Do(t, w.Owner, "PUT", path, map[string]any{"enabled": false}).Expect(t, 204)
	if state() {
		t.Fatal("o'chirilgani holatda ko'rinmadi")
	}
}
