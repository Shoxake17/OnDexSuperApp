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

	w.Do(t, w.Owner, "PUT", base+"/stock-sync", map[string]any{"enabled": false}).Expect(t, 204)
}
