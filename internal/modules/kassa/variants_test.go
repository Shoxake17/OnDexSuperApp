package kassa

import (
	"encoding/json"
	"testing"

	"chustapp/internal/modules/kassa/poster"
)

// ONDEXECOSY-681: variantli Poster mahsuloti - har varianti alohida taom.
func TestToMenuItemsVariants(t *testing.T) {
	var p poster.Product
	raw := `{"product_id":"9","product_name":"Choy","category_name":"Ichimliklar","hidden":"0",
		"modifications":[
		 {"modificator_id":"147","modificator_name":"Kichik","spots":[{"spot_id":"1","price":"500000","visible":"1"}]},
		 {"modificator_id":"148","modificator_name":"Katta","spots":[{"spot_id":"1","price":"800000","visible":"0"}]},
		 {"modificator_id":"149","modificator_name":"Boshqa filial","spots":[{"spot_id":"2","price":"1","visible":"1"}]}]}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	items := ToMenuItems(p, "1")
	if len(items) != 2 {
		t.Fatalf("2 variant kutilgan: %+v", items)
	}
	if items[0].ExternalID != "9:147" || items[0].Name != "Choy (Kichik)" || items[0].PriceTiyin != 500000 || !items[0].Visible ||
		items[0].Category != "Ichimliklar" {
		t.Fatalf("1-variant: %+v", items[0])
	}
	if items[1].ExternalID != "9:148" || items[1].PriceTiyin != 800000 || items[1].Visible {
		t.Fatalf("2-variant (kassada yashirin): %+v", items[1])
	}
	plain := poster.Product{ID: "6", Name: "Osh", Spots: []poster.SpotPrice{{SpotID: "1", Price: "3500000", Visible: "1"}}}
	if it := ToMenuItems(plain, "1"); len(it) != 1 || it[0].ExternalID != "6" {
		t.Fatalf("variantsiz: %+v", it)
	}
}

func TestSplitExternalAndOrderVariant(t *testing.T) {
	for in, want := range map[string]struct {
		base string
		mod  int
	}{"6": {"6", 0}, "9:147": {"9", 147}, "9:x": {"9", 0}} {
		if b, m := poster.SplitExternal(in); b != want.base || m != want.mod {
			t.Fatalf("%s -> %s %d", in, b, m)
		}
	}
	prods := SpreadDiscount([]poster.IncomingProduct{{ProductID: "9", ModificatorID: 147, Count: 3, Price: 1000}}, 1)
	for _, p := range prods {
		if p.ModificatorID != 147 || p.ProductID != "9" {
			t.Fatalf("chegirmada variant yo'qolmasligi kerak: %+v", prods)
		}
	}
	req := BuildOrder(&OrderInfo{Number: "1", Type: "pickup"}, "1", "", prods)
	if req.Products[0].ModificatorID != 147 || req.Products[0].ID != "9" {
		t.Fatalf("chekka variant: %+v", req.Products)
	}
}
