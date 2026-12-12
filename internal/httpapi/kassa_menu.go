package httpapi

import (
	"context"
	"errors"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/kassa"
)

// kassaMenu — kassa modulining Menu porti katalog ustida (kompozitsiya
// ildizi). Kassa katalog modelini bilmaydi: faqat nom, turkum, narx, rasm
// va mavjudlikni o'zgartiradi, qolgan maydonlar (tavsif, og'irlik, 3D
// model...) mavjud yozuvdan saqlanadi.
type kassaMenu struct{ s *Server }

// KassaMenu — kassa.Deps.Menu uchun.
func (s *Server) KassaMenu() kassa.Menu { return kassaMenu{s: s} }

func (m kassaMenu) Product(ctx context.Context, restaurantID, productID string) (*kassa.CatalogProduct, error) {
	list, err := m.s.CatalogRepo.GetProductsByIDs(ctx, []string{productID})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 || list[0].RestaurantID != restaurantID {
		return nil, kassa.ErrNotFound
	}
	p := list[0]
	return &kassa.CatalogProduct{ID: p.ID, Name: p.Name, Category: p.Category, PriceTiyin: p.PriceTiyin,
		ImageURL: p.ImageURL, Available: p.Available}, nil
}

func (m kassaMenu) SaveProduct(ctx context.Context, restaurantID string, in kassa.CatalogProduct) (string, error) {
	var p *catalog.Product
	if in.ID != "" {
		list, err := m.s.CatalogRepo.GetProductsByIDs(ctx, []string{in.ID})
		if err != nil {
			return "", err
		}
		if len(list) == 0 || list[0].RestaurantID != restaurantID {
			return "", errors.New("kassa: taom bu restoranga tegishli emas")
		}
		p = list[0]
	} else {
		p = &catalog.Product{ID: httpx.NewID(), RestaurantID: restaurantID}
	}
	p.Name, p.Category, p.PriceTiyin, p.ImageURL, p.Available = in.Name, in.Category, in.PriceTiyin, in.ImageURL, in.Available
	if err := m.s.CatalogRepo.SaveProduct(ctx, p); err != nil {
		return "", err
	}
	m.s.dropMenuCache(ctx, restaurantID)
	m.s.sendPublicRestaurantEvent(restaurantID, map[string]any{"type": "menu_updated"})
	return p.ID, nil
}
