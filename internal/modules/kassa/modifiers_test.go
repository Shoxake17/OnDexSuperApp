package kassa

import (
	"encoding/json"
	"testing"

	"chustapp/internal/modules/kassa/poster"
)

// ONDEXECOSY-683: Poster qo'shimchalari OnDex'ga, buyurtmada Poster'ga.
func TestPosterModifiersImportAndOrderLine(t *testing.T) {
	var p poster.Product
	raw := `{"product_id":"7","product_name":"Burger","spots":[{"spot_id":"1","price":"2000000","visible":"1"}],
	 "group_modifications":[
	  {"dish_modification_group_id":29,"name":"Sous","num_min":1,"num_max":1,"is_deleted":0,
	   "modifications":[{"dish_modification_id":142,"name":"Ketchup","price":0},{"dish_modification_id":143,"name":"Pishloqli","price":3000.5}]},
	  {"dish_modification_group_id":30,"name":"Eski","is_deleted":1,"modifications":[{"dish_modification_id":1,"name":"x","price":1}]},
	  {"dish_modification_group_id":31,"name":"Qo'shimcha","num_min":0,"num_max":0,
	   "modifications":[{"dish_modification_id":150,"name":"Tuxum","price":2000},{"dish_modification_id":151,"name":"Bekon","price":5000}]}]}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	it, ok := ToMenuItem(p, "1")
	if !ok || len(it.Modifiers) != 2 {
		t.Fatalf("2 guruh kutilgan (o'chirilgani tashlanadi): %+v", it.Modifiers)
	}
	g := it.Modifiers[0]
	if g.ID != "pg-29" || g.Min != 1 || g.Max != 1 || g.Options[1].ID != "pm-143" || g.Options[1].PriceTiyin != 300050 {
		t.Fatalf("guruh: %+v", g)
	}
	if it.Modifiers[1].Max != 2 || it.Modifiers[1].Min != 0 {
		t.Fatalf("num_max 0 - hammasi: %+v", it.Modifiers[1])
	}
	own := ModGroup{ID: "abc", Name: "Restoranniki"}
	merged := mergePosterMods([]ModGroup{own, {ID: "pg-29", Name: "eski"}}, it.Modifiers)
	if len(merged) != 3 || merged[0].ID != "abc" || merged[1].Name != "Sous" {
		t.Fatalf("OnDex guruhi saqlanib, Poster'niki yangilanishi kerak: %+v", merged)
	}
	if mergePosterMods(nil, nil) != nil {
		t.Fatal("bo'sh - nil")
	}

	// Qator: 20 000 + Pishloqli 3 000.50 + OnDex "Achchiq" 1 000 = 24 000.50.
	l := OrderLine{Name: "Burger", Qty: 2, PriceTiyin: 2400050, Mods: []LineMod{
		{OptionID: "pm-143", Name: "Pishloqli", PriceTiyin: 300050}, {OptionID: "own1", Name: "Achchiq", PriceTiyin: 100000}}}
	pp, other := posterLine("7", l)
	if pp.ProductID != "7" || pp.Price != 2100000 || len(pp.DishMods) != 1 || pp.DishMods[0] != 143 ||
		pp.Modification != `[{"m":143,"a":1}]` || len(other) != 1 || other[0] != "Achchiq" {
		t.Fatalf("Poster qatori: %+v %v", pp, other)
	}
	req := BuildOrder(&OrderInfo{Number: "1", Type: "pickup"}, "1", "", []poster.IncomingProduct{pp})
	if len(req.Products[0].Modification) != 1 || req.Products[0].Modification[0].ID != 143 || req.Products[0].Price != 21000 {
		t.Fatalf("chek qatori: %+v", req.Products[0])
	}
}
