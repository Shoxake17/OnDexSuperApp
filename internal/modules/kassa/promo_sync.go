package kassa

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"
	"time"

	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/kassa/poster"
)

// ┌─ POSTER AKSIYALARI OnDex BUYURTMASIGA (ONDEXECOSY-690) ──────────────┐
// Egasi qarori: Poster aksiyasi OnDex buyurtmasiga ham qo'llanadi; faqat
// OnDex Wallet'dan to'langan qism Poster'ga bormaydi. Har menyu sinxronidan
// keyin Poster aksiyalari OnDex aksiyasi (catalog.PromotionRules bilan) bo'lib
// yoziladi: savat, checkout va Poster cheki tayyor narxlashdan foydalanadi.
//
// O'tkazib yuboriladi: mijoz/guruhga bog'liq aksiya (clients_type 3/4 -
// OnDex mijozi Poster bazasida yo'q), bir necha chekda to'planuvchi
// (accumulation_type 3) va OnDex'ga bog'lanmagan taomga tegishlisi.
// └──────────────────────────────────────────────────────────────────────┘

// promoIDPrefix — kassadan kelgan aksiya ID'si: kp-<restoran>-<poster id>.
const promoIDPrefix = "kp-"

func kassaPromoID(restaurantID, posterID string) string {
	return promoIDPrefix + restaurantID + "-" + posterID
}

// promoMapper — Poster ID'lari -> OnDex taom ID'lari / turkum nomlari.
type promoMapper struct {
	known map[string]string // tashqi ID -> OnDex taom
	cats  map[string]string // Poster turkum ID -> OnDex turkum nomi
}

func (m promoMapper) target(typ, id, productID string) catalog.PromotionTarget {
	switch typ {
	case "1":
		return catalog.PromotionTarget{Category: m.cats[id]}
	case "3":
		pid := productID
		if pid == "" {
			return catalog.PromotionTarget{}
		}
		if v, ok := m.known[pid+poster.VariantSep+id]; ok {
			return catalog.PromotionTarget{ProductIDs: []string{v}}
		}
		return catalog.PromotionTarget{}
	default: // 2 - taom (variantli bo'lsa hamma variantlari)
		if id == "" {
			id = productID
		}
		var ids []string
		for ext, pid := range m.known {
			if ext == id || strings.HasPrefix(ext, id+poster.VariantSep) {
				ids = append(ids, pid)
			}
		}
		sort.Strings(ids)
		return catalog.PromotionTarget{ProductIDs: ids}
	}
}

func emptyTarget(t catalog.PromotionTarget) bool { return len(t.ProductIDs) == 0 && t.Category == "" }

// toOnDexPromotion — Poster aksiyasi -> OnDex aksiyasi; qo'llab bo'lmasa false.
func (s *Service) toOnDexPromotion(restaurantID string, p poster.Promotion, m promoMapper) (*catalog.Promotion, bool) {
	pp, ok := p.ParseParams()
	name := strings.TrimSpace(p.Name)
	if !ok || name == "" || string(p.ID) == "" {
		return nil, false
	}
	if ct := poster.Int(pp.ClientsType); ct == 3 || ct == 4 {
		return nil, false
	}
	if poster.Int(pp.AccumulationType) == 3 {
		return nil, false
	}
	_, off := s.d.Now().In(s.tz()).Zone()
	r := &catalog.PromotionRules{
		All:          strings.EqualFold(strings.TrimSpace(pp.ConditionsRule), "and"),
		Repeat:       poster.Int(pp.AccumulationType) == 2,
		WeekDays:     pp.Days(),
		UTCOffsetMin: off / 60,
	}
	if !promoConditions(r, pp, m) {
		return nil, false
	}
	out := &catalog.Promotion{
		ID: kassaPromoID(restaurantID, string(p.ID)), RestaurantID: restaurantID,
		Name: name, Description: "Poster aksiyasi", Active: true, Rules: r,
	}
	if !promoResult(out, pp, m) {
		return nil, false
	}
	s.promoDates(out, p)
	return out, true
}

// promoConditions — shartlar va vaqt oraliqlari; bajarib bo'lmasa false.
func promoConditions(r *catalog.PromotionRules, pp poster.PromoParams, m promoMapper) bool {
	for _, c := range pp.Conditions {
		t := m.target(string(c.Type), string(c.ID), string(c.ProductID))
		if emptyTarget(t) {
			if r.All {
				return false // "hammasi" sharti bajarib bo'lmaydi
			}
			continue
		}
		cond := catalog.PromotionCondition{Target: t, Pcs: int(poster.Int(c.Pcs)), SumTiyin: poster.Int(c.Sum)}
		if cond.Pcs <= 0 && cond.SumTiyin <= 0 {
			cond.Pcs = 1
		}
		r.Conditions = append(r.Conditions, cond)
	}
	for _, pr := range pp.Periods {
		if strings.TrimSpace(pr.Start) != "" && strings.TrimSpace(pr.End) != "" {
			r.Periods = append(r.Periods, catalog.PromotionPeriod{Start: pr.Start, End: pr.End})
		}
	}
	return len(r.Conditions) > 0
}

// promoResult — natija (sovg'a / summa / foiz / aksiya narxi); noma'lum - false.
func promoResult(out *catalog.Promotion, pp poster.PromoParams, m promoMapper) bool {
	r := out.Rules
	switch poster.Int(pp.ResultType) {
	case 1:
		r.Result, out.Type, out.DiscountUnit = catalog.PromoResultGift, catalog.PromoTypeBOGO, catalog.PromoUnitPercent
		if !promoGifts(r, pp, m) {
			return false
		}
	case 2:
		r.Result, out.Type, out.DiscountUnit = catalog.PromoResultAmount, catalog.PromoTypeFixedAmount, catalog.PromoUnitAmount
		r.Value = poster.Int(pp.DiscountValue)
	case 3:
		r.Result, out.Type, out.DiscountUnit = catalog.PromoResultPercent, catalog.PromoTypePercent, catalog.PromoUnitPercent
		r.Value = poster.Int(pp.DiscountValue)
	case 4:
		r.Result, out.Type, out.DiscountUnit = catalog.PromoResultPrice, catalog.PromoTypeFixedAmount, catalog.PromoUnitAmount
		for _, dp := range pp.DiscountPrices {
			typ := "2"
			if string(dp.Type) == "2" {
				typ = "1" // narx ro'yxatida 2 = turkum
			}
			if t := m.target(typ, string(dp.ID), ""); !emptyTarget(t) {
				r.Prices = append(r.Prices, catalog.PromotionPriceRule{Target: t, PriceTiyin: poster.Int(dp.Price)})
			}
		}
		if len(r.Prices) == 0 {
			return false
		}
	default:
		return false
	}
	if r.Value < 0 || (r.Result != catalog.PromoResultGift && r.Result != catalog.PromoResultPrice && r.Value == 0) {
		return false
	}
	out.DiscountValue = r.Value
	return true
}

func promoGifts(r *catalog.PromotionRules, pp poster.PromoParams, m promoMapper) bool {
	for _, b := range pp.BonusProducts {
		if t := m.target(string(b.Type), string(b.ID), string(b.ProductID)); !emptyTarget(t) {
			r.Gifts = append(r.Gifts, t)
		}
	}
	r.GiftQty = int(max(poster.Int(pp.BonusPcs), 1))
	r.GiftValue = poster.Int(pp.BonusCondValue)
	switch poster.Int(pp.BonusCondType) {
	case 2:
		r.GiftMode = catalog.PromoGiftAmount
	case 3:
		r.GiftMode = catalog.PromoGiftPrice
	default:
		r.GiftMode = catalog.PromoGiftPercent
	}
	return len(r.Gifts) > 0
}

// promoDates — muddat; tugash sanasi (soatsiz) kun oxirigacha kiradi.
func (s *Service) promoDates(out *catalog.Promotion, p poster.Promotion) {
	start, end := posterDate(p.DateStart, s.tz()), posterDate(p.DateEnd, s.tz())
	out.StartAt = start
	if end.IsZero() {
		out.Indefinite = true
		out.EndAt = start
		return
	}
	if end.Hour() == 0 && end.Minute() == 0 && end.Second() == 0 {
		end = end.Add(24*time.Hour - time.Second)
	}
	out.EndAt = end
}

// syncPromotions — Poster aksiyalarini OnDex'ga yozadi (menyu sinxronidan keyin).
// Xato menyu sinxronini buzmaydi - faqat log.
func (s *Service) syncPromotions(ctx context.Context, cl *poster.Client, restaurantID string, products []poster.Product) {
	if s.d.Promotions == nil {
		return
	}
	list, err := cl.Promotions(ctx)
	if err != nil {
		slog.Warn("kassa: Poster aksiyalari olinmadi", "restaurant", restaurantID, "err", err)
		return
	}
	known, err := s.d.Store.ProductMap(ctx, restaurantID, ProviderPoster)
	if err != nil {
		slog.Warn("kassa: aksiya uchun taomlar xaritasi o'qilmadi", "restaurant", restaurantID, "err", err)
		return
	}
	m := promoMapper{known: known, cats: map[string]string{}}
	for _, p := range products {
		if id := string(p.CategoryID); id != "" {
			cat := strings.TrimSpace(p.CategoryName)
			if cat == "" {
				cat = "Boshqa"
			}
			m.cats[id] = cat
		}
	}
	want := map[string]*catalog.Promotion{}
	for _, p := range list {
		if len(want) >= maxPromotions {
			break
		}
		if op, ok := s.toOnDexPromotion(restaurantID, p, m); ok {
			want[op.ID] = op
		}
	}
	s.writePromotions(ctx, restaurantID, want)
}

// writePromotions — farqni yozadi: yangi/o'zgarganlari saqlanadi, Poster'da
// yo'qolganlari o'chiriladi. Statistika (foydalanish soni) saqlanib qoladi.
func (s *Service) writePromotions(ctx context.Context, restaurantID string, want map[string]*catalog.Promotion) {
	cur, err := s.d.Promotions.ListByRestaurant(ctx, restaurantID)
	if err != nil {
		slog.Warn("kassa: OnDex aksiyalari o'qilmadi", "restaurant", restaurantID, "err", err)
		return
	}
	have := map[string]*catalog.Promotion{}
	for _, p := range cur {
		if !p.FromKassa() || !strings.HasPrefix(p.ID, promoIDPrefix) {
			continue
		}
		have[p.ID] = p
		if _, keep := want[p.ID]; !keep {
			if err := s.d.Promotions.Delete(ctx, p.ID); err != nil {
				slog.Warn("kassa: eski Poster aksiyasi o'chirilmadi", "promotion", p.ID, "err", err)
			}
		}
	}
	for id, p := range want {
		p.CreatedAt = s.d.Now()
		if old, ok := have[id]; ok {
			p.CreatedAt, p.UsageCount, p.SalesTotalTiyin = old.CreatedAt, old.UsageCount, old.SalesTotalTiyin
			if samePromotion(old, p) {
				continue
			}
		}
		if err := s.d.Promotions.Save(ctx, p); err != nil {
			slog.Warn("kassa: Poster aksiyasi yozilmadi", "promotion", id, "err", err)
		}
	}
}

func samePromotion(a, b *catalog.Promotion) bool {
	norm := func(p catalog.Promotion) catalog.Promotion {
		p.StartAt, p.EndAt = p.StartAt.UTC().Truncate(time.Second), p.EndAt.UTC().Truncate(time.Second)
		p.CreatedAt = time.Time{}
		return p
	}
	ja, err1 := json.Marshal(norm(*a))
	jb, err2 := json.Marshal(norm(*b))
	return err1 == nil && err2 == nil && string(ja) == string(jb)
}

// dropPromotions — ulanish uzilganda kassadan kelgan aksiyalar o'chiriladi.
func (s *Service) dropPromotions(ctx context.Context, restaurantID string) {
	if s.d.Promotions != nil {
		s.writePromotions(ctx, restaurantID, nil)
	}
}
