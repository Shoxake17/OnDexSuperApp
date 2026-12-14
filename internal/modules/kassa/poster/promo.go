package poster

import (
	"encoding/json"
	"strconv"
	"strings"
)

// PromoParams — clients.getPromotions "params" (ONDEXECOSY-690). Raqamlar
// Poster'da ba'zan matn, ba'zan son - hammasi flexString.
type PromoParams struct {
	Conditions []struct {
		Type      flexString `json:"type"` // 1 turkum, 2 taom, 3 taom varianti
		ID        flexString `json:"id"`
		Pcs       flexString `json:"pcs"`
		Sum       flexString `json:"sum"` // tiyin
		ProductID flexString `json:"product_id"`
	} `json:"conditions"`
	ConditionsRule   string          `json:"conditions_rule"` // "or" / "and"
	AccumulationType flexString      `json:"accumulation_type"`
	WeekDays         json.RawMessage `json:"week_days"`
	Periods          []struct {
		Start string `json:"start"`
		End   string `json:"end"`
	} `json:"periods"`
	ClientsType   flexString `json:"clients_type"`
	ResultType    flexString `json:"result_type"`
	BonusProducts []struct {
		Type      flexString `json:"type"`
		ID        flexString `json:"id"`
		ProductID flexString `json:"product_id"`
	} `json:"bonus_products"`
	BonusPcs       flexString `json:"bonus_products_pcs"`
	BonusCondType  flexString `json:"bonus_products_condition_type"`
	BonusCondValue flexString `json:"bonus_products_condition_value"`
	DiscountValue  flexString `json:"discount_value"`
	DiscountPrices []struct {
		Type  flexString `json:"type"` // 1 taom, 2 turkum
		ID    flexString `json:"id"`
		Price flexString `json:"price"` // tiyin
	} `json:"discount_prices"`
}

// ParseParams — xom params; buzuq bo'lsa false.
func (p Promotion) ParseParams() (PromoParams, bool) {
	var out PromoParams
	if len(p.Params) == 0 || json.Unmarshal(p.Params, &out) != nil {
		return out, false
	}
	return out, true
}

// Days — hafta kunlari (Dushanba..Yakshanba). Poster [1,0,...] yoki
// ["1","0",...] yoki {"0":1,...} beradi; tushunilmasa nil (har kuni).
func (pp PromoParams) Days() []bool {
	var arr []flexString
	if json.Unmarshal(pp.WeekDays, &arr) != nil {
		var obj map[string]flexString
		if json.Unmarshal(pp.WeekDays, &obj) != nil || len(obj) != 7 {
			return nil
		}
		arr = make([]flexString, 7)
		for k, v := range obj {
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i > 7 {
				return nil
			}
			arr[i%7] = v
		}
	}
	if len(arr) != 7 {
		return nil
	}
	out := make([]bool, 7)
	set := false
	for i, v := range arr {
		s := strings.ToLower(strings.TrimSpace(string(v)))
		out[i] = s == "1" || s == "true"
		set = set || out[i]
	}
	if !set {
		return nil // hech biri belgilanmagan - cheklov yo'q deb qaraladi
	}
	return out
}

// Int — flexString -> butun son (kasr bo'lsa butun qismi), xato - 0.
func Int(f FlexString) int64 {
	s := strings.TrimSpace(string(f))
	if s == "" {
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return int64(v)
	}
	return 0
}
