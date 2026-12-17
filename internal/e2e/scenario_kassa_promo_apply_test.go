package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// kassaLineDiscountOrder (ONDEXECOSY-705): "Desert -10%" faqat Cheesecake'ga -
// Poster onlayn buyurtmasida Kapuchino TO'LIQ narxda, chegirma faqat
// Cheesecake qatorida (avval hamma qatorga mutanosib taqsimlanardi).
func kassaLineDiscountOrder(t *testing.T, w *World, kapuchino, cheesecake string) {
	t.Helper()
	before := len(w.Poster.IncomingOrders())
	o := w.PlaceOrder(t, w.Customer, []map[string]any{
		{"product_id": kapuchino, "qty": 1}, {"product_id": cheesecake, "qty": 1},
	}, "cash", "e2e-kassa-line-discount")
	if o["discount_tiyin"] != float64(320000) {
		t.Fatalf("buyurtma chegirmasi: %v", o["discount_tiyin"])
	}
	w.api.KassaSvc.SyncOrdersAll(context.Background())
	in := w.Poster.IncomingOrders()
	if len(in) != before+1 {
		t.Fatalf("buyurtma Poster'ga bir marta tushishi kerak: %d -> %d", before, len(in))
	}
	prods, _ := in[len(in)-1]["products"].([]any)
	price := map[string]float64{}
	for _, p := range prods {
		line, _ := p.(map[string]any)
		price[fmt.Sprint(line["product_id"])] += line["price"].(float64) * line["count"].(float64)
	}
	if len(prods) != 2 || price["101"] != 2500000 || price["102"] != 2880000 {
		t.Fatalf("Kapuchino to'liq (25 000), Cheesecake -10%% (28 800) kutilgan: %v", prods)
	}
}

// kassaPromoApply (ONDEXECOSY-690): Poster aksiyasi OnDex buyurtmasiga.
//   - menyu sinxronidan keyin Poster aksiyalari OnDex aksiyasi bo'ladi;
//     mijoz guruhiga bog'liqlari o'tkazib yuboriladi;
//   - "2 Kapuchino - Cheesecake sovg'a": sovg'a savatga O'ZI qo'shiladi va
//     narxi 0; turkumga -10% faqat shart bajarilganda;
//   - Poster aksiyasini panelda o'zgartirib/o'chirib bo'lmaydi (409);
//   - Poster'da o'chirilsa OnDex'dan ham ketadi.
func kassaPromoApply(t *testing.T, w *World, base string) {
	t.Helper()
	kap := PosterProduct("101", "Kapuchino", "Ichimliklar", 2500000, true)
	kap["menu_category_id"] = "1"
	cake := PosterProduct("102", "Cheesecake", "Desertlar", 3200000, true)
	cake["menu_category_id"] = "2"
	w.Poster.SetProducts(kap, cake)
	w.Poster.mu.Lock()
	w.Poster.Promos = []map[string]any{
		{"promotion_id": "20", "name": "2 kapuchino - desert sovg'a", "date_start": "2018-01-01 00:00:00",
			"date_end": "0000-00-00 00:00:00", "auto_apply": "0", "params": map[string]any{
				"conditions":      []map[string]any{{"type": 2, "id": "101", "pcs": 2}},
				"conditions_rule": "or", "accumulation_type": 1, "clients_type": 1, "result_type": 1,
				"bonus_products": []map[string]any{{"type": 2, "id": "102"}}, "bonus_products_pcs": 1,
				"bonus_products_condition_type": 1, "bonus_products_condition_value": 100,
			}},
		{"promotion_id": "21", "name": "Doimiy mijozlarga", "date_start": "2018-01-01 00:00:00",
			"date_end": "0000-00-00 00:00:00", "auto_apply": "1", "params": map[string]any{
				"conditions": []map[string]any{{"type": 2, "id": "101", "pcs": 1}}, "clients_type": 3,
				"result_type": 3, "discount_value": 50,
			}},
		{"promotion_id": "22", "name": "Desert -10%", "date_start": "2018-01-01 00:00:00",
			"date_end": "0000-00-00 00:00:00", "auto_apply": "1", "params": map[string]any{
				"conditions": []map[string]any{{"type": 1, "id": "2", "pcs": 1}}, "result_type": 3, "discount_value": 10,
			}},
	}
	w.Poster.mu.Unlock()
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200)

	ids := map[string]string{}
	var menu []map[string]any
	w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/products", nil).Expect(t, 200).JSON(t, &menu)
	for _, p := range menu {
		ids[p["name"].(string)] = p["id"].(string)
	}
	var promos []map[string]any
	w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/promotions", nil).Expect(t, 200).JSON(t, &promos)
	var kassaIDs []string
	for _, p := range promos {
		if id := p["id"].(string); strings.HasPrefix(id, "kp-") {
			kassaIDs = append(kassaIDs, id)
		}
	}
	if len(kassaIDs) != 2 {
		t.Fatalf("2 ta Poster aksiyasi (guruhniki emas) kutilgan: %v", kassaIDs)
	}

	type quote struct {
		TotalTiyin    int64  `json:"total_tiyin"`
		DiscountTiyin int64  `json:"discount_tiyin"`
		PromotionName string `json:"promotion_name"`
		Lines         []struct {
			ProductID     string `json:"product_id"`
			Qty           int    `json:"qty"`
			DiscountTiyin int64  `json:"discount_tiyin"`
			Gift          bool   `json:"gift"`
		} `json:"lines"`
	}
	var q quote
	w.Do(t, w.Customer, "POST", "/restaurants/"+RestA+"/quote", map[string]any{
		"items": []map[string]any{{"product_id": ids["Kapuchino"], "qty": 2}},
	}).Expect(t, 200).JSON(t, &q)
	if len(q.Lines) != 2 || q.Lines[1].ProductID != ids["Cheesecake"] || q.Lines[1].DiscountTiyin != 3200000 ||
		!q.Lines[1].Gift || q.Lines[0].Gift || q.DiscountTiyin != 3200000 || q.PromotionName != "2 kapuchino - desert sovg'a" {
		t.Fatalf("sovg'a savatga o'zi qo'shilishi va bepul bo'lishi kerak: %+v", q)
	}

	q = quote{}
	w.Do(t, w.Customer, "POST", "/restaurants/"+RestA+"/quote", map[string]any{
		"items": []map[string]any{{"product_id": ids["Kapuchino"], "qty": 1}, {"product_id": ids["Cheesecake"], "qty": 1}},
	}).Expect(t, 200).JSON(t, &q)
	if len(q.Lines) != 2 || q.Lines[1].Gift || q.DiscountTiyin != 320000 || q.Lines[1].DiscountTiyin != 320000 || q.PromotionName != "Desert -10%" {
		t.Fatalf("1 kapuchino - sovg'a yo'q, desertga -10%%: %+v", q)
	}

	kassaLineDiscountOrder(t, w, ids["Kapuchino"], ids["Cheesecake"])

	w.Do(t, w.Owner, "DELETE", "/restaurants/"+RestA+"/promotions/"+kassaIDs[0], nil).Expect(t, 409)

	// ONDEXECOSY-694: sovg'a turkum bo'lsa ("istalgan desert") turkumdagi eng
	// arzon taom savatga o'zi qo'shiladi.
	tira := PosterProduct("103", "Tiramisu", "Desertlar", 2000000, true)
	tira["menu_category_id"] = "2"
	w.Poster.SetProducts(kap, cake, tira)
	w.Poster.mu.Lock()
	w.Poster.Promos[0]["params"].(map[string]any)["bonus_products"] = []map[string]any{{"type": 1, "id": "2"}}
	w.Poster.mu.Unlock()
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200)
	w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/products", nil).Expect(t, 200).JSON(t, &menu)
	for _, p := range menu {
		ids[p["name"].(string)] = p["id"].(string)
	}
	q = quote{}
	w.Do(t, w.Customer, "POST", "/restaurants/"+RestA+"/quote", map[string]any{
		"items": []map[string]any{{"product_id": ids["Kapuchino"], "qty": 2}},
	}).Expect(t, 200).JSON(t, &q)
	if len(q.Lines) != 2 || q.Lines[1].ProductID != ids["Tiramisu"] || !q.Lines[1].Gift || q.Lines[1].DiscountTiyin != 2000000 {
		t.Fatalf("turkum sovg'asi - eng arzon desert bepul qo'shilishi kerak: %+v", q)
	}

	w.Poster.mu.Lock()
	w.Poster.Promos = nil
	w.Poster.mu.Unlock()
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200)
	w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/promotions", nil).Expect(t, 200).JSON(t, &promos)
	for _, p := range promos {
		if strings.HasPrefix(p["id"].(string), "kp-") {
			t.Fatalf("Poster'da o'chirilgan aksiya OnDex'da qoldi: %v", p["id"])
		}
	}
}
