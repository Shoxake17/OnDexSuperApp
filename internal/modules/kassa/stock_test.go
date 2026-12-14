package kassa

import (
	"encoding/json"
	"testing"

	"chustapp/internal/modules/kassa/poster"
)

// ONDEXECOSY-693: tex.karta ingredientlari va g'alati "ingredients" maydoni.
func TestTechCardStock(t *testing.T) {
	var ps []poster.Product
	raw := `[
	 {"product_id":"1","product_name":"Osh","type":"2","ingredient_id":"0",
	  "ingredients":[{"ingredient_id":"7","structure_type":"1"},{"ingredient_id":"8","structure_type":"2"},{"ingredient_id":"0","structure_type":"1"}]},
	 {"product_id":"2","product_name":"Cola","type":"3","ingredient_id":"7","ingredients":{}},
	 {"product_id":"3","product_name":"Choy","type":"2","ingredients":null}]`
	if err := json.Unmarshal([]byte(raw), &ps); err != nil {
		t.Fatalf("g'alati ingredients butun menyuni yiqitmasligi kerak: %v", err)
	}
	if got := ps[0].TechStockIDs(); len(got) != 1 || got[0] != "1:7" {
		t.Fatalf("faqat ingredient (polufabrikat va 0 emas): %v", got)
	}
	if ps[1].StockID() != "2:7" || ps[1].TechStockIDs() != nil || ps[2].TechStockIDs() != nil {
		t.Fatalf("tovar kaliti: %q %v", ps[1].StockID(), ps[1].TechStockIDs())
	}

	osh := MenuItem{TechStock: ps[0].TechStockIDs()}
	cola := MenuItem{StockID: ps[1].StockID()}
	stock := map[string]float64{"1:7": -2, "2:7": 5}
	if outOfStock(osh, stock, false) {
		t.Fatal("sozlama o'chiq - tex.karta ingredientiga qaralmaydi")
	}
	if !outOfStock(osh, stock, true) {
		t.Fatal("ingredient minusda - tex.karta mavjud emas")
	}
	if outOfStock(cola, stock, true) {
		t.Fatal("tovar 7 qoldig'i 5 - ingredient 7 bilan adashmasligi kerak")
	}
	if outOfStock(osh, map[string]float64{}, true) {
		t.Fatal("qoldig'i noma'lum ingredient taomni yashirmaydi")
	}
}
