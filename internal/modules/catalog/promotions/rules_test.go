package promotions

import (
	"testing"
	"time"
)

// Dushanba 2026-12-14 12:00 (UTC+5).
var rulesNow = time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)

func posterPromo(r *Rules) *Promotion {
	r.UTCOffsetMin = 300
	return &Promotion{ID: "kp-1", Name: "Poster", Active: true, Indefinite: true, Rules: r}
}

func lines() []CartLine {
	return []CartLine{
		{ProductID: "burger", Category: "Burger", UnitPriceTiyin: 30_000_00, Qty: 2},
		{ProductID: "cola", Category: "Ichimlik", UnitPriceTiyin: 10_000_00, Qty: 1},
	}
}

func TestRulesPercentOnConditionProducts(t *testing.T) {
	p := posterPromo(&Rules{Conditions: []Condition{{Target: Target{ProductIDs: []string{"burger"}}, Pcs: 2}},
		Result: ResultPercent, Value: 10})
	res := Apply([]*Promotion{p}, lines(), nil, 0, rulesNow)
	if res.LineDiscounts[0] != 6_000_00 || res.LineDiscounts[1] != 0 {
		t.Fatalf("10%% faqat burgerga: %v", res.LineDiscounts)
	}
	if len(res.Promotions) != 1 || res.Promotions[0].Promotion.ID != "kp-1" {
		t.Fatalf("aksiya nomi chekka chiqishi kerak: %+v", res.Promotions)
	}
}

func TestRulesThresholdNotMet(t *testing.T) {
	p := posterPromo(&Rules{Conditions: []Condition{{Target: Target{ProductIDs: []string{"burger"}}, Pcs: 3}},
		Result: ResultAmount, Value: 5_000_00})
	if res := Apply([]*Promotion{p}, lines(), nil, 0, rulesNow); res.DiscountTiyin != 0 {
		t.Fatalf("3 dona sharti bajarilmagan: %d", res.DiscountTiyin)
	}
}

func TestRulesSumAndAllRule(t *testing.T) {
	r := &Rules{All: true, Conditions: []Condition{
		{Target: Target{Category: "burger"}, SumTiyin: 50_000_00},
		{Target: Target{ProductIDs: []string{"cola"}}, Pcs: 1},
	}, Result: ResultAmount, Value: 7_000_00}
	if res := Apply([]*Promotion{posterPromo(r)}, lines(), nil, 0, rulesNow); res.DiscountTiyin != 7_000_00 {
		t.Fatalf("ikkala shart bajarildi - 7000: %d", res.DiscountTiyin)
	}
	r.Conditions[1].Pcs = 2
	if res := Apply([]*Promotion{posterPromo(r)}, lines(), nil, 0, rulesNow); res.DiscountTiyin != 0 {
		t.Fatalf("\"hammasi\" - biri bajarilmasa yo'q: %d", res.DiscountTiyin)
	}
	r.All = false
	if res := Apply([]*Promotion{posterPromo(r)}, lines(), nil, 0, rulesNow); res.DiscountTiyin != 7_000_00 {
		t.Fatalf("\"istalgani\" - bittasi yetarli: %d", res.DiscountTiyin)
	}
}

func TestRulesGiftSecondFree(t *testing.T) {
	r := &Rules{Conditions: []Condition{{Target: Target{ProductIDs: []string{"burger"}}, Pcs: 1}},
		Result: ResultGift, Gifts: []Target{{ProductIDs: []string{"burger"}}}, GiftQty: 1, GiftMode: GiftPercent, GiftValue: 100}
	// 2 burger: biri shart, ikkinchisi sovg'a.
	res := Apply([]*Promotion{posterPromo(r)}, lines(), nil, 0, rulesNow)
	if res.LineDiscounts[0] != 30_000_00 {
		t.Fatalf("ikkinchi burger bepul: %v", res.LineDiscounts)
	}
	if g := MissingGifts([]*Promotion{posterPromo(r)}, lines(), rulesNow); len(g) != 0 {
		t.Fatalf("sovg'a savatda bor - qo'shilmaydi: %+v", g)
	}
}

func TestRulesGiftAutoAddAndRepeat(t *testing.T) {
	r := &Rules{Repeat: true, Conditions: []Condition{{Target: Target{ProductIDs: []string{"burger"}}, Pcs: 1}},
		Result: ResultGift, Gifts: []Target{{ProductIDs: []string{"cola"}}}, GiftQty: 1, GiftMode: GiftPrice, GiftValue: 1_000_00}
	g := MissingGifts([]*Promotion{posterPromo(r)}, lines(), rulesNow)
	if len(g) != 1 || g[0].ProductID != "cola" || g[0].Qty != 1 {
		t.Fatalf("2 burger x 1 cola, bittasi bor - yana 1: %+v", g)
	}
	full := append(lines(), CartLine{ProductID: "cola", UnitPriceTiyin: 10_000_00, Qty: 1})
	res := Apply([]*Promotion{posterPromo(r)}, full, nil, 0, rulesNow)
	if res.DiscountTiyin != 2*9_000_00 {
		t.Fatalf("ikkala cola 1000 so'mdan: %d", res.DiscountTiyin)
	}
	r.Repeat = false
	if g := MissingGifts([]*Promotion{posterPromo(r)}, lines(), rulesNow); len(g) != 0 {
		t.Fatalf("bir marta - 1 cola yetarli: %+v", g)
	}
}

// ONDEXECOSY-694: turkum sovg'asi - katalog turkumdan eng arzonini tanlaydi.
func TestRulesCategoryGiftAutoAdd(t *testing.T) {
	r := &Rules{Conditions: []Condition{{Target: Target{ProductIDs: []string{"burger"}}, Pcs: 2}},
		Result: ResultGift, Gifts: []Target{{Category: "Desert"}}, GiftQty: 1, GiftMode: GiftPercent, GiftValue: 100}
	g := MissingGifts([]*Promotion{posterPromo(r)}, lines(), rulesNow)
	if len(g) != 1 || g[0].ProductID != "" || g[0].Category != "Desert" || g[0].Qty != 1 {
		t.Fatalf("turkum sovg'asi so'ralishi kerak: %+v", g)
	}
	withCake := append(lines(), CartLine{ProductID: "cake", Category: "desert", UnitPriceTiyin: 15_000_00, Qty: 1})
	if g := MissingGifts([]*Promotion{posterPromo(r)}, withCake, rulesNow); len(g) != 0 {
		t.Fatalf("turkumdan sovg'a savatda bor - qo'shilmaydi: %+v", g)
	}
	if res := Apply([]*Promotion{posterPromo(r)}, withCake, nil, 0, rulesNow); res.LineDiscounts[len(withCake)-1] != 15_000_00 {
		t.Fatalf("turkum sovg'asi bepul: %v", res.LineDiscounts)
	}
}

func TestRulesFixedPrice(t *testing.T) {
	r := &Rules{Conditions: []Condition{{Target: Target{ProductIDs: []string{"cola"}}, Pcs: 1}},
		Result: ResultPrice, Prices: []PriceRule{{Target: Target{Category: "Ichimlik"}, PriceTiyin: 8_000_00}}}
	if res := Apply([]*Promotion{posterPromo(r)}, lines(), nil, 0, rulesNow); res.LineDiscounts[1] != 2_000_00 {
		t.Fatalf("cola 8000 so'm: %v", res.LineDiscounts)
	}
}

func TestRulesWeekDaysAndPeriods(t *testing.T) {
	base := func() *Rules {
		return &Rules{Conditions: []Condition{{Target: Target{ProductIDs: []string{"cola"}}, Pcs: 1}},
			Result: ResultAmount, Value: 1_000_00}
	}
	r := base()
	r.WeekDays = []bool{false, true, true, true, true, true, true} // dushanbasiz
	if Apply([]*Promotion{posterPromo(r)}, lines(), nil, 0, rulesNow).DiscountTiyin != 0 {
		t.Fatal("dushanba yopiq")
	}
	r = base()
	r.Periods = []Period{{Start: "13:00", End: "15:00"}}
	if Apply([]*Promotion{posterPromo(r)}, lines(), nil, 0, rulesNow).DiscountTiyin != 0 {
		t.Fatal("12:00 oraliqdan tashqari")
	}
	r.Periods = append(r.Periods, Period{Start: "22:00", End: "12:30"}) // tun o'tadi
	if Apply([]*Promotion{posterPromo(r)}, lines(), nil, 0, rulesNow).DiscountTiyin != 1_000_00 {
		t.Fatal("tun o'tuvchi oraliq 12:00 ni o'z ichiga oladi")
	}
}
