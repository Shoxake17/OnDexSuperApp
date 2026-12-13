package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/kassa"
	"chustapp/internal/modules/media/images"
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

// kassaImages — kassa.Images porti media/images ustida: Poster rasmini
// yuklab oladi, odatiy taom rasmi kabi qayta ishlaydi (kvadrat WebP) va o'z
// omborimizga (R2/cdn.ondex.uz) joylaydi.
//
// ┌─ XAVFSIZLIK (SSRF) ───────────────────────────────────────────────────┐
// URL Poster API javobidan keladi - unga ko'r-ko'rona ishonilmaydi: faqat
// https va faqat ruxsat etilgan hostlar (joinposter.com va uning
// subdomenlari). Qayta yo'naltirish ham shu qoidadan o'tadi. Hajm 5 MB,
// vaqt 20 soniya bilan cheklangan; rasm "decompression bomb" tekshiruvidan
// o'tadi (ProcessProductImage).
// └───────────────────────────────────────────────────────────────────────┘
type kassaImages struct {
	store  images.Store
	client *http.Client
	hosts  []string
}

// kassaImageMaxBytes — Poster rasmi uchun hajm chegarasi.
const kassaImageMaxBytes = 5 << 20

// KassaImages — kassa.Deps.Images uchun. client nil = standart (testlarda
// soxta server transporti beriladi). ImageStore yo'q bo'lsa nil.
func (s *Server) KassaImages(client *http.Client, hosts ...string) kassa.Images {
	if s.ImageStore == nil {
		return nil
	}
	if len(hosts) == 0 {
		hosts = []string{"joinposter.com"}
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	c := *client
	allowed := hosts
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || !allowedImageURL(req.URL, allowed) {
			return errors.New("kassa: rasm yo'naltirishi rad etildi")
		}
		return nil
	}
	return kassaImages{store: s.ImageStore, client: &c, hosts: hosts}
}

func allowedImageURL(u *url.URL, hosts []string) bool {
	if u == nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	for _, a := range hosts {
		if h == a || strings.HasSuffix(h, "."+a) {
			return true
		}
	}
	return false
}

func (k kassaImages) Mirror(ctx context.Context, restaurantID, src string) (string, error) {
	u, err := url.Parse(src)
	if err != nil || !allowedImageURL(u, k.hosts) {
		return "", errors.New("kassa: rasm manzili ruxsat etilmagan")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("kassa: rasm yuklanmadi: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("kassa: rasm yuklanmadi: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, kassaImageMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("kassa: rasm o'qilmadi: %w", err)
	}
	if len(body) > kassaImageMaxBytes {
		return "", errors.New("kassa: rasm juda katta (5 MB dan ortiq)")
	}
	webp, err := images.ProcessProductImage(bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("kassa: rasm yaroqsiz: %w", err)
	}
	key := "products/" + httpx.NewID() + ".webp"
	return images.UploadImmutable(ctx, k.store, key, webp, "image/webp")
}
