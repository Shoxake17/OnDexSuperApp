package kassa

import "testing"

// ONDEXECOSY-675: OnDex yozuvi faqat ulangan filialni o'zgartiradi.
func TestProductWriteForKeepsOtherSpots(t *testing.T) {
	p := CatalogProduct{Name: " Osh ", PriceTiyin: 3500000, Available: false}
	w := ProductWriteFor(p, "1", []string{"1", "2", "3"}, map[string]int64{"1": 100, "2": 4000000}, map[string]bool{"1": true, "2": true})
	if w.Name != "Osh" || w.Price["1"] != 3500000 || w.Visible["1"] {
		t.Fatalf("ulangan filial OnDex bo'yicha: %+v", w)
	}
	if w.Price["2"] != 4000000 || !w.Visible["2"] {
		t.Fatalf("boshqa filial o'zgarmasligi kerak: %+v", w)
	}
	if w.Price["3"] != 3500000 || w.Visible["3"] {
		t.Fatalf("narxi yo'q filial - shu narx, yashirin: %+v", w)
	}
}
