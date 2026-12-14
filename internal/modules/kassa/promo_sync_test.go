package kassa

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"chustapp/internal/modules/catalog/promotions"
	"chustapp/internal/modules/kassa/poster"
)

func promoFrom(t *testing.T, raw string) poster.Promotion {
	t.Helper()
	var p poster.Promotion
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestToOnDexPromotionMapping(t *testing.T) {
	s := New(Deps{Now: func() time.Time { return time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC) }})
	m := promoMapper{
		known: map[string]string{"5": "p5", "7" + poster.VariantSep + "1": "p7a", "7" + poster.VariantSep + "2": "p7b"},
		cats:  map[string]string{"3": "Desertlar"},
	}
	p := promoFrom(t, `{"promotion_id":"11","name":" Kechki ","date_start":"2026-12-01 00:00:00","date_end":"2026-12-31 00:00:00",
		"params":{"conditions":[{"type":"2","id":"7","pcs":"2"},{"type":3,"id":"1","product_id":"7"},{"type":1,"id":"3","sum":"5000000"}],
		"conditions_rule":"and","accumulation_type":"2","week_days":["1","1","1","1","1","0","0"],
		"periods":[{"start":"18:00","end":"23:00"}],"clients_type":"1","result_type":"2","discount_value":"500000"}}`)
	op, ok := s.toOnDexPromotion("r1", p, m)
	if !ok {
		t.Fatal("aksiya qo'llanishi kerak")
	}
	r := op.Rules
	if op.ID != "kp-r1-11" || op.Name != "Kechki" || !r.All || !r.Repeat || r.Result != promotions.ResultAmount || r.Value != 500000 {
		t.Fatalf("asosiy maydonlar: %+v %+v", op, r)
	}
	if len(r.Conditions) != 3 || strings.Join(r.Conditions[0].ProductIDs, ",") != "p7a,p7b" ||
		r.Conditions[1].ProductIDs[0] != "p7a" || r.Conditions[1].Pcs != 1 || r.Conditions[2].Category != "Desertlar" ||
		r.Conditions[2].SumTiyin != 5000000 {
		t.Fatalf("shartlar: %+v", r.Conditions)
	}
	if len(r.WeekDays) != 7 || r.WeekDays[5] || len(r.Periods) != 1 || r.UTCOffsetMin != 300 {
		t.Fatalf("vaqt: %+v", r)
	}
	if op.Indefinite || op.EndAt.Day() != 31 || op.EndAt.Hour() != 23 {
		t.Fatalf("oxirgi kun to'liq kiradi: %v", op.EndAt)
	}

	for name, raw := range map[string]string{
		"mijoz guruhi":    `{"promotion_id":"1","name":"a","params":{"conditions":[{"type":2,"id":"5"}],"clients_type":4,"result_type":3,"discount_value":5}}`,
		"to'planuvchi":    `{"promotion_id":"1","name":"a","params":{"conditions":[{"type":2,"id":"5"}],"accumulation_type":3,"result_type":3,"discount_value":5}}`,
		"bog'lanmagan":    `{"promotion_id":"1","name":"a","params":{"conditions":[{"type":2,"id":"404"}],"result_type":3,"discount_value":5}}`,
		"sovg'asi yo'q":   `{"promotion_id":"1","name":"a","params":{"conditions":[{"type":2,"id":"5"}],"result_type":1,"bonus_products":[{"type":2,"id":"404"}]}}`,
		"buzuq params":    `{"promotion_id":"1","name":"a","params":"x"}`,
		"noma'lum natija": `{"promotion_id":"1","name":"a","params":{"conditions":[{"type":2,"id":"5"}],"result_type":9}}`,
	} {
		if _, ok := s.toOnDexPromotion("r1", promoFrom(t, raw), m); ok {
			t.Errorf("%s: qo'llanmasligi kerak", name)
		}
	}
}

func TestDiscountNoteNamesPromotion(t *testing.T) {
	note := discountNote(&OrderInfo{Promotion: "1 + 1"}, 1500000)
	if note != "Aksiya: 1 + 1 - OnDex chegirmasi 15000 so'm narxlarga taqsimlangan" {
		t.Fatalf("izoh: %q", note)
	}
	if note := discountNote(&OrderInfo{}, 100); strings.Contains(note, "Aksiya") {
		t.Fatalf("aksiyasiz: %q", note)
	}
}
