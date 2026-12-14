package orders

import (
	"context"
	"log/slog"

	"chustapp/internal/modules/catalog/promotions"
)

// GiftPricer — aksiya sovg'asi taomini katalog bo'yicha narxlaydi
// (catalog.Service amalga oshiradi; orders katalogni import qilmaydi).
type GiftPricer interface {
	GiftItem(ctx context.Context, restaurantID, productID string, qty int) (Item, error)
	// CategoryGiftItem — turkumdagi eng arzon sotuvdagi taom (ONDEXECOSY-694).
	CategoryGiftItem(ctx context.Context, restaurantID, category string, qty int) (Item, error)
}

// WithGifts — sovg'a taomlarni savatga avtomatik qo'shishni ulaydi
// (ONDEXECOSY-690, egasi qarori: "savatga o'zi qo'shilsin").
func (s *Service) WithGifts(g GiftPricer) *Service {
	s.gifts = g
	return s
}

// maxGiftLines — bitta savatga qo'shiladigan sovg'a qatorlari chegarasi.
const maxGiftLines = 5

// addGifts — aksiya sharti bajarilgan, lekin sovg'asi savatda yetishmasa uni
// qo'shadi. Quote va Create ikkalasi chaqiradi - ko'rsatilgan narx va yozilgan
// buyurtma bir xil. Savatda allaqachon bor sovg'a qayta qo'shilmaydi. Sovg'ani
// narxlab bo'lmasa (taom o'chirilgan, mavjud emas) savat o'zgarmaydi.
func (s *Service) addGifts(ctx context.Context, restaurantID string, items []Item) []Item {
	if s.gifts == nil || s.promotionsRepo == nil || len(items) == 0 {
		return items
	}
	promos, err := s.promotionsRepo.ListByRestaurant(ctx, restaurantID)
	if err != nil {
		return items
	}
	lines := make([]promotions.CartLine, len(items))
	for i, it := range items {
		lines[i] = promotions.CartLine{ProductID: it.ProductID, Category: it.Category, UnitPriceTiyin: it.PriceTiyin, Qty: it.Qty}
	}
	adds := promotions.MissingGifts(promos, lines, s.now())
	if len(adds) == 0 {
		return items
	}
	out := append([]Item(nil), items...)
	for i, g := range adds {
		if i >= maxGiftLines {
			break
		}
		var it Item
		var err error
		if g.ProductID != "" {
			it, err = s.gifts.GiftItem(ctx, restaurantID, g.ProductID, g.Qty)
		} else {
			it, err = s.gifts.CategoryGiftItem(ctx, restaurantID, g.Category, g.Qty)
		}
		if err != nil {
			slog.Info("orders: aksiya sovg'asi qo'shilmadi", "promotion", g.PromotionID, "product", g.ProductID,
				"category", g.Category, "err", err)
			continue
		}
		out = append(out, it)
	}
	return out
}
