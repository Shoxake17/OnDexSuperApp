package promotions

import (
	"strconv"
	"strings"
	"time"
)

// ┌─ POSTER AKSIYA QOIDALARI (ONDEXECOSY-690) ───────────────────────────┐
// Poster aksiyasi OnDex'ning oddiy turlariga (foiz/summa/1+1) to'liq
// sig'maydi: shart "N dona / N so'mdan", "hammasi yoki istalgani", hafta
// kunlari, soat oralig'i, natija sovg'a taom yoki aksiya narxi. Shu sabab
// kassa sinxroni aksiyani `Rules` bilan saqlaydi va narxlash shu qoidalar
// bo'yicha hisoblaydi (Rules == nil - oddiy OnDex aksiyasi, o'zgarishsiz).
//
// Egasi qarorlari: hamma faol aksiyalar qo'llanadi (Poster "avtomatik"
// belgisidan qat'iy nazar); sovg'a taom savatga o'zi qo'shiladi.
// Mijoz guruhi va bir necha chekda to'planuvchi aksiyalar sinxronda
// o'tkazib yuboriladi (OnDex mijozlari Poster bazasida yo'q).
// └──────────────────────────────────────────────────────────────────────┘

// Natija turlari.
const (
	ResultGift    = "gift"    // sovg'a / chegirmali qo'shimcha taom
	ResultAmount  = "amount"  // shart taomlariga qat'iy chegirma (tiyin)
	ResultPercent = "percent" // shart taomlariga foiz chegirma
	ResultPrice   = "price"   // ko'rsatilgan taomlar aksiya narxida
)

// Sovg'a taom narxi turlari.
const (
	GiftPercent = "percent" // GiftValue foiz chegirma (100 = bepul)
	GiftAmount  = "amount"  // GiftValue tiyin chegirma
	GiftPrice   = "price"   // GiftValue - sovg'aning yakuniy narxi (tiyin)
)

// Target — taom(lar) yoki turkum. ProductIDs - OnDex mahsulot ID'lari
// (bitta Poster taomi variantlari bilan bir nechta bo'lishi mumkin).
type Target struct {
	ProductIDs []string `json:"product_ids,omitempty"`
	Category   string   `json:"category,omitempty"`
}

func (t Target) matches(l CartLine) bool {
	for _, id := range t.ProductIDs {
		if id == l.ProductID {
			return true
		}
	}
	return t.Category != "" && strings.EqualFold(t.Category, l.Category)
}

// Condition — "shuni olsa": kamida Pcs dona va/yoki SumTiyin summa.
type Condition struct {
	Target
	Pcs      int   `json:"pcs,omitempty"`
	SumTiyin int64 `json:"sum_tiyin,omitempty"`
}

// PriceRule — aksiya narxi (ResultPrice).
type PriceRule struct {
	Target
	PriceTiyin int64 `json:"price_tiyin"`
}

// Period — kun ichidagi oraliq "HH:MM" (End < Start - tun o'tadi).
type Period struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// Rules — Poster aksiyasi qoidalari.
type Rules struct {
	Conditions []Condition `json:"conditions"`
	// All - hamma shart bajarilishi kerak; aks holda istalgan biri.
	All bool `json:"all,omitempty"`
	// Repeat - bitta chekda bir necha marta (shart necha marta bajarilsa).
	Repeat bool `json:"repeat,omitempty"`
	// WeekDays - Dushanba..Yakshanba (7 ta); bo'sh - har kuni.
	WeekDays []bool   `json:"week_days,omitempty"`
	Periods  []Period `json:"periods,omitempty"`
	// UTCOffsetMin - restoran vaqt mintaqasi (hafta kuni va soat uchun).
	UTCOffsetMin int `json:"utc_offset_min"`

	Result string `json:"result"`
	// Value - ResultAmount: tiyin; ResultPercent: 1..100.
	Value int64 `json:"value,omitempty"`

	Gifts     []Target `json:"gifts,omitempty"`
	GiftQty   int      `json:"gift_qty,omitempty"`
	GiftMode  string   `json:"gift_mode,omitempty"`
	GiftValue int64    `json:"gift_value,omitempty"`

	Prices []PriceRule `json:"prices,omitempty"`
}

// ActiveAt — hafta kuni va soat oralig'i (sana/Active - ComputeStatus'da).
func (r *Rules) ActiveAt(now time.Time) bool {
	local := now.In(time.FixedZone("rules", r.UTCOffsetMin*60))
	if len(r.WeekDays) == 7 {
		idx := (int(local.Weekday()) + 6) % 7 // Dushanba = 0
		if !r.WeekDays[idx] {
			return false
		}
	}
	if len(r.Periods) == 0 {
		return true
	}
	cur := local.Hour()*60 + local.Minute()
	for _, p := range r.Periods {
		s, okS := hhmm(p.Start)
		e, okE := hhmm(p.End)
		if !okS || !okE {
			continue
		}
		if (s <= e && cur >= s && cur <= e) || (s > e && (cur >= s || cur <= e)) {
			return true
		}
	}
	return false
}

func hhmm(v string) (int, bool) {
	h, m, ok := strings.Cut(strings.TrimSpace(v), ":")
	if !ok {
		return 0, false
	}
	hi, err1 := strconv.Atoi(h)
	mi, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hi < 0 || hi > 24 || mi < 0 || mi > 59 {
		return 0, false
	}
	return hi*60 + mi, true
}

// times — shart necha marta bajarildi (0 - bajarilmadi).
func (r *Rules) times(lines []CartLine) int {
	if len(r.Conditions) == 0 {
		return 0
	}
	best, worst := 0, -1
	for _, c := range r.Conditions {
		qty, sum := 0, int64(0)
		for _, l := range lines {
			if c.matches(l) {
				qty += l.Qty
				sum += l.subtotal()
			}
		}
		n := condTimes(c, qty, sum)
		if !r.Repeat && n > 1 {
			n = 1
		}
		if n > best {
			best = n
		}
		if worst == -1 || n < worst {
			worst = n
		}
	}
	if r.All {
		return worst
	}
	return best
}

func condTimes(c Condition, qty int, sum int64) int {
	if qty <= 0 {
		return 0
	}
	n := qty
	if c.Pcs > 0 {
		n = qty / c.Pcs
	}
	if c.SumTiyin > 0 {
		if byS := int(sum / c.SumTiyin); byS < n {
			n = byS
		}
	}
	return n
}

// condLines — shartga tushgan qatorlar.
func (r *Rules) condLines(lines []CartLine) []int {
	var out []int
	for i, l := range lines {
		for _, c := range r.Conditions {
			if c.matches(l) {
				out = append(out, i)
				break
			}
		}
	}
	return out
}

// consumed — shart uchun "band" bo'lgan donalar (qator bo'yicha). Sovg'a
// shu donalardan berilmaydi: "1+1" da birinchi dona pulli, ikkinchisi sovg'a.
func (r *Rules) consumed(lines []CartLine, times int) []int {
	used := make([]int, len(lines))
	for _, c := range r.Conditions {
		need := c.Pcs * times
		if need <= 0 {
			need = times
		}
		for i, l := range lines {
			if need <= 0 {
				break
			}
			if !c.matches(l) {
				continue
			}
			free := l.Qty - used[i]
			if free <= 0 {
				continue
			}
			take := min(free, need)
			used[i] += take
			need -= take
		}
		if !r.All {
			break // "istalgani" - birinchi shart yetarli (taxminiy, bashorat qilinadigan)
		}
	}
	return used
}

func (r *Rules) isGift(l CartLine) bool {
	for _, g := range r.Gifts {
		if g.matches(l) {
			return true
		}
	}
	return false
}

func (r *Rules) giftUnitDiscount(unit int64) int64 {
	var d int64
	switch r.GiftMode {
	case GiftAmount:
		d = r.GiftValue
	case GiftPrice:
		d = unit - r.GiftValue
	default: // GiftPercent
		v := r.GiftValue
		if v <= 0 || v > 100 {
			v = 100
		}
		d = unit * v / 100
	}
	return max(0, min(d, unit))
}

// lineDiscounts — qoidalar bo'yicha qator chegirmalari.
func (r *Rules) lineDiscounts(lines []CartLine) []int64 {
	out := make([]int64, len(lines))
	times := r.times(lines)
	if times <= 0 {
		return out
	}
	switch r.Result {
	case ResultPercent, ResultAmount:
		idx := r.condLines(lines)
		weights := make([]int64, len(lines))
		var sum int64
		for _, i := range idx {
			weights[i] = lines[i].subtotal()
			sum += weights[i]
		}
		total := r.Value * int64(times)
		if r.Result == ResultPercent {
			v := min(max(r.Value, 0), 100)
			total = sum * v / 100
		}
		return Spread(total, weights)
	case ResultPrice:
		for i, l := range lines {
			for _, p := range r.Prices {
				if p.matches(l) {
					if d := (l.UnitPriceTiyin - p.PriceTiyin) * int64(l.Qty); d > 0 {
						out[i] = min(d, l.subtotal())
					}
					break
				}
			}
		}
		return out
	case ResultGift:
		units := max(r.GiftQty, 1) * times
		used := r.consumed(lines, times)
		for i, l := range lines {
			if units <= 0 {
				break
			}
			if !r.isGift(l) {
				continue
			}
			free := l.Qty - used[i]
			if free <= 0 {
				continue
			}
			n := min(free, units)
			units -= n
			out[i] = r.giftUnitDiscount(l.UnitPriceTiyin) * int64(n)
		}
		return out
	}
	return out
}

// missingGifts — savatga qo'shilishi kerak bo'lgan sovg'a: aniq taom yoki
// (ONDEXECOSY-694) turkum - turkumdan eng arzonini katalog tanlaydi.
func (r *Rules) missingGifts(lines []CartLine) (Target, int) {
	if r.Result != ResultGift || len(r.Gifts) == 0 {
		return Target{}, 0
	}
	g := r.Gifts[0]
	if len(g.ProductIDs) > 0 {
		g = Target{ProductIDs: g.ProductIDs[:1]}
	} else if g.Category == "" {
		return Target{}, 0
	}
	times := r.times(lines)
	if times <= 0 {
		return Target{}, 0
	}
	units := max(r.GiftQty, 1) * times
	used := r.consumed(lines, times)
	for i, l := range lines {
		if r.isGift(l) {
			units -= max(l.Qty-used[i], 0)
		}
	}
	if units <= 0 {
		return Target{}, 0
	}
	return g, units
}

// GiftAdd — savatga avtomatik qo'shiladigan sovg'a.
type GiftAdd struct {
	PromotionID string
	// ProductID — aniq sovg'a taomi; bo'sh bo'lsa Category'dan eng arzoni.
	ProductID string
	Category  string
	Qty       int
}

// MissingGifts — faol aksiyalar bo'yicha savatda yetishmayotgan sovg'alar.
func MissingGifts(promos []*Promotion, lines []CartLine, now time.Time) []GiftAdd {
	var out []GiftAdd
	subtotal := cartSubtotal(lines)
	for _, p := range promos {
		if p.Rules == nil || !isEligible(p, subtotal, 0, now) {
			continue
		}
		if g, n := p.Rules.missingGifts(lines); n > 0 {
			ga := GiftAdd{PromotionID: p.ID, Category: g.Category, Qty: n}
			if len(g.ProductIDs) > 0 {
				ga.ProductID, ga.Category = g.ProductIDs[0], ""
			}
			out = append(out, ga)
		}
	}
	return out
}
