package e2e

import "testing"

// TestProductModifiers (ONDEXECOSY-683): taom qo'shimchalari.
//   - panel guruh/variantlarni saqlaydi (noto'g'ri chegaralar 400), mijoz
//     menyusida ko'rinadi; modifiers maydonisiz saqlash ularni O'CHIRMAYDI;
//   - buyurtmada narx serverda: (asosiy + qo'shimchalar) x soni; majburiy
//     guruh tanlanmasa, noma'lum/yo'q variant yoki chegaradan oshsa - 400;
//   - qatorda tanlangan qo'shimchalar surati saqlanadi; boshqa restoran
//     taomini o'zgartira olmaydi.
func TestProductModifiers(t *testing.T) {
	w := NewWorld(t, "Taom qo'shimchalari")
	const base = int64(2_000_000)
	mods := []map[string]any{
		{"id": "g-sous", "name": "Sous", "min": 1, "max": 1, "options": []map[string]any{
			{"id": "o-ket", "name": "Ketchup", "price_tiyin": 0, "available": true},
			{"id": "o-chz", "name": "Pishloqli", "price_tiyin": 300_000, "available": true}}},
		{"id": "g-add", "name": "Qo'shimcha", "min": 0, "max": 2, "options": []map[string]any{
			{"id": "o-egg", "name": "Tuxum", "price_tiyin": 200_000, "available": true},
			{"id": "o-bac", "name": "Bekon", "price_tiyin": 500_000, "available": true},
			{"id": "o-off", "name": "Qo'ziqorin", "price_tiyin": 100_000, "available": false}}},
	}
	product := func(m any) map[string]any {
		p := map[string]any{"id": "e2e-burger", "name": "Burger", "category": "Asosiy", "price_tiyin": base, "available": true}
		if m != nil {
			p["modifiers"] = m
		}
		return p
	}
	path := "/restaurants/" + RestA + "/products"
	bad := []any{
		[]map[string]any{{"name": "", "options": []map[string]any{{"name": "x"}}}},
		[]map[string]any{{"name": "G", "min": 2, "max": 1, "options": []map[string]any{{"name": "x"}, {"name": "y"}}}},
		[]map[string]any{{"name": "G", "max": 3, "options": []map[string]any{{"name": "x"}}}},
		[]map[string]any{{"name": "G", "options": []map[string]any{{"name": "x", "price_tiyin": -1}}}},
		[]map[string]any{{"name": "G", "options": []map[string]any{}}},
	}
	for _, b := range bad {
		w.Do(t, w.Owner, "POST", path, product(b)).Expect(t, 400)
	}
	w.Do(t, w.Owner, "POST", path, product(mods)).Expect(t, 201)
	w.ExpectDenied(t, w.OwnerB, "POST", "/restaurants/"+RestB+"/products", product(nil))

	menuMods := func() []any {
		var list []map[string]any
		w.Do(t, w.Owner, "GET", path, nil).Expect(t, 200).JSON(t, &list)
		for _, p := range list {
			if p["id"] == "e2e-burger" {
				m, _ := p["modifiers"].([]any)
				return m
			}
		}
		return nil
	}
	var menu any
	w.Do(t, w.Customer, "GET", "/restaurants/"+RestA+"/menu", nil).Expect(t, 200).JSON(t, &menu)
	if !contains(mustJSON(menu), "Pishloqli") {
		t.Fatalf("mijoz menyusida qo'shimchalar yo'q")
	}
	// Faol/nofaol kabi modifiers'siz saqlash - qo'shimchalar qoladi.
	w.Do(t, w.Owner, "POST", path, product(nil)).Expect(t, 201)
	if m := menuMods(); len(m) != 2 {
		t.Fatalf("modifiers'siz saqlash qo'shimchalarni o'chirmasligi kerak: %v", m)
	}

	order := func(sel []string, key string) *Resp {
		return w.Do(t, w.Customer, "POST", "/orders", map[string]any{
			"items":          []map[string]any{{"product_id": "e2e-burger", "qty": 2, "modifiers": sel}},
			"payment_method": "cash", "idempotency_key": key,
		})
	}
	order(nil, "e2e-mod-req").Expect(t, 400)                                        // majburiy sous
	order([]string{"o-ket", "o-chz"}, "e2e-mod-max").Expect(t, 400)                 // sous ko'pi bilan 1
	order([]string{"o-ket", "o-off"}, "e2e-mod-off").Expect(t, 400)                 // yo'q variant
	order([]string{"o-ket", "nope"}, "e2e-mod-unk").Expect(t, 400)                  // noma'lum
	order([]string{"o-ket", "o-egg", "o-bac", "o-off"}, "e2e-mod-3").Expect(t, 400) // chegaradan oshdi
	o := order([]string{"o-chz", "o-egg", "o-bac"}, "e2e-mod-ok").Expect(t, 201).Map(t)
	w.CheckOrder(t, o)
	unit := base + 300_000 + 200_000 + 500_000
	if num(o, "subtotal_tiyin") != 2*unit {
		t.Fatalf("jami (asosiy+qo'shimcha)x2 = %d kutilgan: %v", 2*unit, o["subtotal_tiyin"])
	}
	items, _ := o["items"].([]any)
	it, _ := items[0].(map[string]any)
	ms, _ := it["modifiers"].([]any)
	if num(it, "price_tiyin") != unit || len(ms) != 3 {
		t.Fatalf("qator surati: %v", it)
	}
	// Narx keyin o'zgarsa ham buyurtma surati o'zgarmaydi.
	mods[0]["options"].([]map[string]any)[1]["price_tiyin"] = 900_000
	w.Do(t, w.Owner, "POST", path, product(mods)).Expect(t, 201)
	got := w.Do(t, w.Customer, "GET", "/orders/"+o["id"].(string), nil).Expect(t, 200).Map(t)
	if num(got, "subtotal_tiyin") != 2*unit {
		t.Fatalf("buyurtma surati o'zgarmasligi kerak: %v", got["subtotal_tiyin"])
	}
}
