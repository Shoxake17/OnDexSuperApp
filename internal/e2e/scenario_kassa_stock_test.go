package e2e

import (
	"context"
	"testing"
	"time"
)

// kassaStock (ONDEXECOSY-687): tovar ombor qoldig'i.
//   - sozlama restoranniki, standart o'chiq: qoldiq 0 bo'lsa ham taom sotuvda;
//   - yoqilgach sinxron tovarni "mavjud emas" qiladi (out_of_stock), tex.karta
//     (taom) qoldiqqa qaramaydi;
//   - qoldiq qaytgach Poster "stock" webhook'i bilan darhol sotuvga qaytadi.
func kassaStock(t *testing.T, w *World, base string) {
	t.Helper()
	w.Do(t, w.Customer, "PUT", base+"/stock-sync", map[string]any{"enabled": true}).Expect(t, 403)
	w.Do(t, w.Owner, "PUT", base+"/stock-sync", map[string]any{}).Expect(t, 400)
	w.Do(t, w.Owner, "PUT", base+"/stock-sync", map[string]any{"enabled": "ha"}).Expect(t, 400)

	cola := PosterProduct("170", "Coca-Cola 0.5", "Ichimliklar", 800000, true)
	cola["type"], cola["ingredient_id"] = "3", "501"
	w.Poster.AddProduct(cola)
	w.Poster.SetLeftover("501", "0.00000")
	w.Poster.SetLeftover("999", "-40.00000") // boshqa tovar - menyuda yo'q

	available := func() any {
		var menu []map[string]any
		w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/products", nil).Expect(t, 200).JSON(t, &menu)
		for _, p := range menu {
			if p["name"] == "Coca-Cola 0.5" {
				return p["available"]
			}
		}
		return nil
	}
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200)
	if a := available(); a != true {
		t.Fatalf("sozlama o'chiq - qoldiqqa qaralmaydi: %v", a)
	}

	w.Do(t, w.Owner, "PUT", base+"/stock-sync", map[string]any{"enabled": true}).Expect(t, 204)
	var st struct {
		Connection struct {
			StockSync bool `json:"stock_sync"`
		} `json:"connection"`
	}
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if !st.Connection.StockSync {
		t.Fatal("stock_sync holatda ko'rinmadi")
	}
	var sr struct {
		OutOfStock int `json:"out_of_stock"`
	}
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &sr)
	if a := available(); a != false || sr.OutOfStock != 1 {
		t.Fatalf("omborda tugagan tovar mavjud emas bo'lishi kerak: %v, natija %+v", a, sr)
	}

	// Qoldiq keldi - Poster stock webhook'i.
	w.Poster.SetLeftover("501", "24.00000")
	w.Advance(20 * time.Second) // webhook menyu sinxronlari oralig'i
	w.Do(t, nil, "POST", base+"/webhook", posterWebhook("stock", "501", "changed", w.now().Unix(), PosterAppSecret)).Expect(t, 200)
	w.api.KassaSvc.ProcessWebhooks(context.Background())
	if a := available(); a != true {
		t.Fatalf("qoldiq qaytgach webhook bilan sotuvga qaytishi kerak: %v", a)
	}

	// Darhol yana sotildi (oraliq ichida): voqea yo'qolmaydi, kechiktiriladi.
	w.Poster.SetLeftover("501", "0")
	w.Do(t, nil, "POST", base+"/webhook", posterWebhook("stock", "501", "changed", w.now().Unix()+1, PosterAppSecret)).Expect(t, 200)
	w.api.KassaSvc.ProcessWebhooks(context.Background())
	if a := available(); a != true {
		t.Fatalf("oraliq ichida sinxron bo'lmasligi kerak edi: %v", a)
	}
	w.Advance(20 * time.Second)
	w.api.KassaSvc.ProcessWebhooks(context.Background()) // yangi voqea yo'q - kechiktirilgani bajariladi
	if a := available(); a != false {
		t.Fatalf("kechiktirilgan ombor o'zgarishi yo'qoldi: %v", a)
	}

	kassaStockTechCards(t, w, base)
	w.Do(t, w.Owner, "PUT", base+"/stock-sync", map[string]any{"enabled": false}).Expect(t, 204)
}

// kassaStockTechCards (ONDEXECOSY-693): tex.karta ingredienti tugasa taom ham
// "mavjud emas" - faqat restoran alohida yoqqanda (minusdagi qoldiq xavfi).
// Polufabrikat (structure_type 2) qoldig'iga qaralmaydi; ingredient va tovar
// ID'lari bir xil bo'lsa ham adashmaydi (kalit "tur:id").
func kassaStockTechCards(t *testing.T, w *World, base string) {
	t.Helper()
	plov := PosterProduct("180", "Kassa palovi", "Taomlar", 3500000, true)
	plov["type"], plov["ingredient_id"] = "2", "0"
	plov["ingredients"] = []map[string]any{
		{"ingredient_id": "601", "structure_type": "1"}, // guruch
		{"ingredient_id": "602", "structure_type": "2"}, // polufabrikat
	}
	w.Poster.AddProduct(plov)
	w.Poster.SetIngredientLeftover("601", "-3.50000")
	w.Poster.SetIngredientLeftover("602", "0")
	w.Poster.SetLeftover("601", "12.00000") // tovar 601 - boshqa narsa
	available := func() any {
		var menu []map[string]any
		w.Do(t, w.Owner, "GET", "/restaurants/"+RestA+"/products", nil).Expect(t, 200).JSON(t, &menu)
		for _, p := range menu {
			if p["name"] == "Kassa palovi" {
				return p["available"]
			}
		}
		return nil
	}
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200)
	if a := available(); a != true {
		t.Fatalf("tex.karta sozlamasi o'chiq - ingredientga qaralmaydi: %v", a)
	}
	w.Do(t, w.Owner, "PUT", base+"/stock-sync", map[string]any{"enabled": true, "tech_cards": true}).Expect(t, 204)
	var st struct {
		Connection struct {
			StockTechCards bool `json:"stock_tech_cards"`
		} `json:"connection"`
	}
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if !st.Connection.StockTechCards {
		t.Fatal("stock_tech_cards holatda ko'rinmadi")
	}
	var sr map[string]any
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200).JSON(t, &sr)
	if a := available(); a != false {
		t.Fatalf("ingredienti tugagan tex.karta mavjud emas bo'lishi kerak: %v, natija %v", a, sr)
	}
	w.Poster.SetIngredientLeftover("601", "8.00000")
	w.Do(t, w.Owner, "POST", base+"/sync", nil).Expect(t, 200)
	if a := available(); a != true {
		t.Fatalf("ingredient keldi, polufabrikat 0 - sotuvda bo'lishi kerak: %v", a)
	}
	// Ombor sinxroni o'chsa tex.karta sozlamasi ham o'chadi.
	w.Do(t, w.Owner, "PUT", base+"/stock-sync", map[string]any{"enabled": false, "tech_cards": true}).Expect(t, 204)
	w.Do(t, w.Owner, "GET", base, nil).Expect(t, 200).JSON(t, &st)
	if st.Connection.StockTechCards {
		t.Fatal("stock_sync o'chiq - tech_cards ham o'chishi kerak")
	}
}
