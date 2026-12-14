package kassa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"chustapp/internal/modules/catalog"
	"chustapp/internal/modules/kassa/poster"
)

// maxNameLen — katalog taom nomi chegarasi (undan uzuni qisqartiriladi).
const maxNameLen = 200

// AutoSyncInterval — avtomatik sinxron davri (panelda ham ko'rsatiladi).
// Poster shaxsiy tokenida webhook yo'q, shuning uchun so'rab turiladi.
const AutoSyncInterval = 5 * time.Minute

// badTokenRetry — token rad etilgan ulanish kamroq so'raladi (Poster'ni
// bekorga band qilmaslik uchun); restoran yangi token kiritsa darhol ishlaydi.
const badTokenRetry = time.Hour

// autoSyncTimeout — bitta restoran sinxroni uchun vaqt chegarasi.
const autoSyncTimeout = 2 * time.Minute

// Deps — Service bog'liqliklari.
type Deps struct {
	Store Store
	Menu  Menu
	// Secrets — nil bo'lsa ulanish imkoni yo'q (ErrUnavailable).
	Secrets Sealer
	// PosterBaseURL — bo'sh = haqiqiy Poster. Testlarda soxta server.
	PosterBaseURL string
	// Images — nil bo'lsa rasmlar ko'chirilmaydi (Poster havolasi ham qo'yilmaydi).
	Images Images
	// Allowed — avtomatik sinxron uchun biznesda flag yoqilganmi. nil = hammasi.
	Allowed func(ctx context.Context, businessID string) bool
	// Orders — buyurtmalar porti (nil = buyurtmalar Poster'ga yuborilmaydi).
	Orders Orders
	// OrdersAllowed — biznesda OrdersFlagKey yoqilganmi (nil = hech kimda).
	OrdersAllowed func(ctx context.Context, businessID string) bool
	// TZ — Poster akkaunti vaqt zonasi (sana filtrlari uchun). nil = UTC+5.
	TZ  *time.Location
	Now func() time.Time
	// App — OnDex'ning Poster ilovasi (OAuth + webhook). nil = o'chiq.
	App *PosterApp
	// Promotions — OnDex aksiyalari ombori: Poster aksiyalari shu yerga
	// sinxronlanadi (ONDEXECOSY-690). nil = aksiyalar ko'chirilmaydi.
	Promotions catalog.PromotionRepository
}

// Service — kassa integratsiyasi mantiqi.
type Service struct {
	d Deps
	// syncMu — bitta restoranda bir vaqtda faqat bitta import (ikki marta
	// bosilsa taomlar ikki nusxada yaratilmasin).
	syncMu sync.Map // restaurantID -> *sync.Mutex
	// wake — yangi webhook voqeasi keldi (RunWebhooks'ni uyg'otadi).
	wake chan struct{}
	// webhookMenu — restaurantID -> webhook sababli oxirgi menyu sinxroni.
	webhookMenu sync.Map
	menuPending sync.Map // restoran -> kechiktirilgan menyu sinxroni (webhook)
}

func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{d: d, wake: make(chan struct{}, 1)}
}

// Available — restoran ulana oladimi (shifrlash kaliti sozlanganmi).
func (s *Service) Available() bool { return s.d.Secrets != nil }

// Status — ulanish holati (ulanmagan bo'lsa nil, nil). businessID eski
// ulanishda bo'sh bo'lsa shu yerda yoziladi (avtomatik sinxron unga tayanadi).
func (s *Service) Status(ctx context.Context, restaurantID, businessID string) (*Connection, error) {
	if restaurantID == "" {
		return nil, ErrInvalid
	}
	c, err := s.d.Store.GetConnection(ctx, restaurantID, ProviderPoster)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if businessID != "" && c.BusinessID != businessID {
		c.BusinessID = businessID
		if err := s.d.Store.SaveConnection(ctx, *c); err != nil {
			slog.Warn("kassa: business_id yozilmadi", "restaurant", restaurantID, "err", err)
		}
	}
	return c, nil
}

// Connect — Poster tokenini tekshiradi va shifrlab saqlaydi. spotID bo'sh
// bo'lsa akkauntning birinchi filiali olinadi.
func (s *Service) Connect(ctx context.Context, restaurantID, businessID, token, spotID string) (*Connection, []poster.Spot, error) {
	token = strings.TrimSpace(token)
	spotID = strings.TrimSpace(spotID)
	if restaurantID == "" || !poster.ValidToken(token) {
		return nil, nil, ErrInvalid
	}
	if s.d.Secrets == nil {
		return nil, nil, ErrUnavailable
	}
	spots, err := poster.New(s.d.PosterBaseURL, token).Spots(ctx)
	if err != nil {
		return nil, nil, mapPosterErr(err)
	}
	if len(spots) == 0 {
		return nil, nil, ErrSpot
	}
	spot := spots[0]
	if spotID != "" {
		found := false
		for _, sp := range spots {
			if sp.ID == spotID {
				spot, found = sp, true
				break
			}
		}
		if !found {
			return nil, spots, ErrSpot
		}
	}
	enc, err := s.d.Secrets.Seal(token)
	if err != nil {
		return nil, nil, fmt.Errorf("kassa: shifrlab bo'lmadi: %w", err)
	}
	now := s.d.Now()
	c := Connection{RestaurantID: restaurantID, Provider: ProviderPoster, CreatedAt: now}
	if old, err := s.d.Store.GetConnection(ctx, restaurantID, ProviderPoster); err == nil {
		c = *old // import tarixi saqlanadi
	}
	c.BusinessID = businessID
	c.Account = poster.Account(token)
	c.TokenEnc = enc
	c.TokenMasked = mask(token)
	c.AppLinked = false // shaxsiy token; OAuth bo'lsa OAuthComplete qayta yoqadi
	c.SpotID, c.SpotName = spot.ID, spot.Name
	c.LastError = ""
	c.UpdatedAt = now
	if err := s.d.Store.SaveConnection(ctx, c); err != nil {
		return nil, nil, err
	}
	return &c, spots, nil
}

// Disconnect — tokenni o'chiradi. Import qilingan taomlar katalogda qoladi.
func (s *Service) Disconnect(ctx context.Context, restaurantID string) error {
	if restaurantID == "" {
		return ErrInvalid
	}
	if err := s.d.Store.DeleteConnection(ctx, restaurantID, ProviderPoster); err != nil {
		return err
	}
	s.dropPromotions(ctx, restaurantID)
	return nil
}

// SyncMenu — Poster menyusini OnDex katalogiga ko'chiradi.
func (s *Service) SyncMenu(ctx context.Context, restaurantID string) (*SyncResult, error) {
	if restaurantID == "" {
		return nil, ErrInvalid
	}
	mu, _ := s.syncMu.LoadOrStore(restaurantID, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()

	conn, err := s.d.Store.GetConnection(ctx, restaurantID, ProviderPoster)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotConnected
	}
	if err != nil {
		return nil, err
	}
	if s.d.Secrets == nil {
		return nil, ErrUnavailable
	}
	token, err := s.d.Secrets.Open(conn.TokenEnc)
	if err != nil {
		slog.Error("kassa: tokenni ochib bo'lmadi", "restaurant", restaurantID, "err", err)
		return nil, ErrUnavailable
	}
	cl := poster.New(s.d.PosterBaseURL, token)
	products, err := cl.Products(ctx)
	if err != nil {
		perr := mapPosterErr(err)
		s.recordSync(ctx, conn, nil, perr)
		return nil, perr
	}
	var res *SyncResult
	if conn.MenuMaster == MenuMasterOnDex {
		res, err = s.applyOnDexMaster(ctx, cl, conn, products)
	} else {
		var stock map[string]float64
		if conn.StockSync {
			// Qoldiq olinmasa menyu baribir yangilanadi (mavjudlik Poster ko'rinishidan).
			if stock, err = cl.Leftovers(ctx); err != nil {
				slog.Warn("kassa: Poster ombor qoldig'i olinmadi", "restaurant", restaurantID, "err", err)
				stock = nil
			}
		}
		res, err = s.apply(ctx, restaurantID, conn.SpotID, products, stock, conn.StockTechCards)
	}
	if err == nil {
		s.markUnlinked(ctx, restaurantID, res)
		s.syncPromotions(ctx, cl, restaurantID, products)
	}
	s.recordSync(ctx, conn, res, err)
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Service) recordSync(ctx context.Context, conn *Connection, res *SyncResult, err error) {
	now := s.d.Now()
	conn.UpdatedAt = now
	if err != nil {
		conn.LastError = err.Error()
	} else {
		conn.LastError = ""
		conn.LastSyncAt = now
		conn.LastSync = *res
	}
	if serr := s.d.Store.SaveConnection(ctx, *conn); serr != nil {
		slog.Error("kassa: import natijasini yozib bo'lmadi", "restaurant", conn.RestaurantID, "err", serr)
	}
}

// ToMenuItem — Poster mahsuloti -> provayderdan mustaqil taom.
// ok=false: bu filialda narxi yo'q yoki nomi bo'sh (import qilinmaydi).
// ToMenuItems — Poster mahsuloti -> OnDex taomlari (ONDEXECOSY-681): variantli
// mahsulot (o'lcham/hajm) har varianti alohida taom bo'ladi - "Nom (Variant)",
// tashqi ID "mahsulot:variant", o'z narxi bilan. Variantsiz - bitta taom.
func ToMenuItems(p poster.Product, spotID string) []MenuItem {
	if len(p.Modifications) == 0 {
		if it, ok := ToMenuItem(p, spotID); ok {
			return []MenuItem{it}
		}
		return nil
	}
	var out []MenuItem
	for _, m := range p.Modifications {
		price, visible, ok := m.PriceAt(spotID)
		mn := strings.TrimSpace(m.Name)
		if !ok || price < 0 || string(m.ID) == "" || mn == "" {
			continue
		}
		v := p
		v.Modifications, v.Spots, v.Price = nil, []poster.SpotPrice{{SpotID: poster.FlexString(spotID),
			Price: poster.FlexString(strconv.FormatInt(price, 10)), Visible: boolFlag(visible)}}, nil
		v.Name = strings.TrimSpace(p.Name) + " (" + mn + ")"
		it, ok := ToMenuItem(v, spotID)
		if !ok {
			continue
		}
		it.ExternalID = string(p.ID) + poster.VariantSep + string(m.ID)
		it.StockID = "" // variant qoldig'i alohida - umumiy qoldiq qo'llanmaydi
		it.TechStock = nil
		out = append(out, it)
	}
	return out
}

// flattenItems — barcha mahsulotlar (variantlar yoyilgan) va o'tkazib
// yuborilganlar soni.
func flattenItems(products []poster.Product, spotID string) ([]MenuItem, int) {
	var out []MenuItem
	skipped := 0
	for _, p := range products {
		items := ToMenuItems(p, spotID)
		if len(items) == 0 {
			skipped++
		}
		out = append(out, items...)
	}
	return out, skipped
}

func boolFlag(b bool) poster.FlexString {
	if b {
		return "1"
	}
	return "0"
}

func ToMenuItem(p poster.Product, spotID string) (MenuItem, bool) {
	name := strings.TrimSpace(p.Name)
	price, visible, ok := p.PriceAt(spotID)
	if name == "" || string(p.ID) == "" || !ok || price < 0 {
		return MenuItem{}, false
	}
	if utf8.RuneCountInString(name) > maxNameLen {
		name = string([]rune(name)[:maxNameLen])
	}
	cat := strings.TrimSpace(p.CategoryName)
	if cat == "" {
		cat = "Boshqa"
	}
	return MenuItem{
		ExternalID: string(p.ID),
		Name:       name,
		Category:   cat,
		PriceTiyin: price,
		ImageURL:   p.PhotoURL(),
		StockID:    p.StockID(),
		TechStock:  p.TechStockIDs(),
		Visible:    visible && string(p.Hidden) != "1",
		Modifiers:  posterModGroups(p.GroupModifications),
	}, true
}

func (s *Service) apply(ctx context.Context, restaurantID, spotID string, products []poster.Product,
	stock map[string]float64, techCards bool) (*SyncResult, error) {
	known, err := s.d.Store.ProductMap(ctx, restaurantID, ProviderPoster)
	if err != nil {
		return nil, err
	}
	photos, err := s.d.Store.Photos(ctx, restaurantID, ProviderPoster)
	if err != nil {
		return nil, err
	}
	res := &SyncResult{}
	seen := map[string]bool{}
	items, skipped := flattenItems(products, spotID)
	res.Skipped += skipped
	for _, it := range items {
		if seen[it.ExternalID] {
			continue
		}
		seen[it.ExternalID] = true
		if it.Visible && outOfStock(it, stock, techCards) {
			it.Visible = false // ONDEXECOSY-687/693: omborda tugadi
			res.OutOfStock++
		}
		if err := s.upsert(ctx, restaurantID, it, known, photos[it.ExternalID], res); err != nil {
			return nil, err
		}
	}
	if err := s.markMissing(ctx, restaurantID, known, seen, res); err != nil {
		return nil, err
	}
	return res, nil
}

// outOfStock — tovar qoldig'i 0 yoki (techCards yoqilgan bo'lsa) tex.kartaning
// biror ingredienti 0/minus. Qoldig'i ma'lum bo'lmagan kalit hisobga olinmaydi.
func outOfStock(it MenuItem, stock map[string]float64, techCards bool) bool {
	if left, ok := stock[it.StockID]; ok && it.StockID != "" && left <= 0 {
		return true
	}
	if !techCards {
		return false
	}
	for _, k := range it.TechStock {
		if left, ok := stock[k]; ok && left <= 0 {
			return true
		}
	}
	return false
}

// upsert — bitta taom: mavjud bo'lsa yangilanadi, yo'q bo'lsa yaratiladi.
func (s *Service) upsert(ctx context.Context, restaurantID string, it MenuItem, known map[string]string, old Photo, res *SyncResult) error {
	if pid, has := known[it.ExternalID]; has {
		cur, err := s.d.Menu.Product(ctx, restaurantID, pid)
		switch {
		case err == nil:
			next := *cur
			next.Name, next.Category, next.PriceTiyin, next.Available = it.Name, it.Category, it.PriceTiyin, it.Visible
			next.Modifiers = mergePosterMods(cur.Modifiers, it.Modifiers)
			ph := s.applyPhoto(ctx, restaurantID, it, &next, old, res)
			if reflect.DeepEqual(next, *cur) {
				res.Unchanged++
				return nil
			}
			if _, err := s.d.Menu.SaveProduct(ctx, restaurantID, next); err != nil {
				return err
			}
			s.savePhoto(ctx, restaurantID, it.ExternalID, ph)
			res.Updated++
			return nil
		case !errors.Is(err, ErrNotFound):
			return err
		}
		// Restoran taomni OnDex'da o'chirgan - qaytadan yaratiladi.
		old = Photo{}
	} else if linked, err := s.linkExisting(ctx, restaurantID, it, known); err != nil {
		return err
	} else if linked != "" {
		// Birinchi import: OnDex'da shu nomli taom bor edi - dublikat
		// yaratilmaydi, o'sha bog'lanadi (tarix, tavsif, rasm saqlanadi).
		known[it.ExternalID] = linked
		return s.upsert(ctx, restaurantID, it, known, old, res)
	}
	p := CatalogProduct{Name: it.Name, Category: it.Category, PriceTiyin: it.PriceTiyin, Available: it.Visible,
		Modifiers: mergePosterMods(nil, it.Modifiers)}
	ph := s.applyPhoto(ctx, restaurantID, it, &p, old, res)
	pid, err := s.d.Menu.SaveProduct(ctx, restaurantID, p)
	if err != nil {
		return err
	}
	if err := s.d.Store.SaveProductMap(ctx, restaurantID, ProviderPoster, it.ExternalID, pid); err != nil {
		return err
	}
	s.savePhoto(ctx, restaurantID, it.ExternalID, ph)
	res.Created++
	return nil
}

// linkExisting — Poster taomi bilan nomi bir xil, hali hech qaysi Poster
// taomiga bog'lanmagan OnDex taomini topib bog'laydi. Topilmasa "".
func (s *Service) linkExisting(ctx context.Context, restaurantID string, it MenuItem, known map[string]string) (string, error) {
	cur, err := s.d.Menu.FindByName(ctx, restaurantID, it.Name)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for _, pid := range known {
		if pid == cur.ID {
			return "", nil // boshqa Poster taomiga bog'langan
		}
	}
	if err := s.d.Store.SaveProductMap(ctx, restaurantID, ProviderPoster, it.ExternalID, cur.ID); err != nil {
		return "", err
	}
	return cur.ID, nil
}

// applyPhoto — taom rasmini Poster bilan moslaydi va saqlanadigan yangi
// nusxa holatini qaytaradi (o'zgarmasa nil).
//
// Restoran OnDex'da o'zi qo'ygan rasmga TEGILMAYDI: rasm "bizniki" faqat
// bo'sh bo'lsa, oxirgi ko'chirilgan nusxaga teng bo'lsa yoki eski Poster
// havolasi bo'lsa (P1 shunday saqlagan - u brauzerda ko'rinmaydi).
// Ko'chirish xatosi importni to'xtatmaydi: keyingi sinxronda qayta uriniladi.
func (s *Service) applyPhoto(ctx context.Context, restaurantID string, it MenuItem, p *CatalogProduct, old Photo, res *SyncResult) *Photo {
	hotlink := isPosterHotlink(p.ImageURL)
	ours := p.ImageURL == "" || hotlink || (old.URL != "" && p.ImageURL == old.URL)
	if !ours {
		return nil
	}
	if it.ImageURL == "" || s.d.Images == nil {
		if hotlink {
			p.ImageURL = "" // ishlamaydigan havola qoldirilmaydi
		}
		return nil
	}
	if it.ImageURL == old.Src && old.URL != "" && p.ImageURL == old.URL {
		return nil // rasm o'zgarmagan
	}
	url, err := s.d.Images.Mirror(ctx, restaurantID, it.ImageURL)
	if err != nil {
		slog.Warn("kassa: rasm ko'chirilmadi", "restaurant", restaurantID, "external", it.ExternalID, "err", err)
		res.ImageErrors++
		if hotlink {
			p.ImageURL = ""
		}
		return nil
	}
	p.ImageURL = url
	return &Photo{Src: it.ImageURL, URL: url}
}

func (s *Service) savePhoto(ctx context.Context, restaurantID, externalID string, ph *Photo) {
	if ph == nil {
		return
	}
	if err := s.d.Store.SavePhoto(ctx, restaurantID, ProviderPoster, externalID, *ph); err != nil {
		slog.Warn("kassa: rasm holati yozilmadi", "restaurant", restaurantID, "err", err)
	}
}

func isPosterHotlink(u string) bool { return strings.HasPrefix(u, poster.PhotoBaseURL+"/") }

// SyncAll — avtomatik sinxron: barcha ulanishlarni ketma-ket o'tadi.
// Flag o'chiq biznes, business_id hali yozilmagan ulanish va yaqinda token
// rad etilgan ulanish o'tkazib yuboriladi. Xatolar ulanishga yoziladi
// (panelda "Oxirgi xato"), jarayon to'xtamaydi.
func (s *Service) SyncAll(ctx context.Context) int {
	conns, err := s.d.Store.Connections(ctx, ProviderPoster)
	if err != nil {
		slog.Warn("kassa: ulanishlar ro'yxati olinmadi", "err", err)
		return 0
	}
	n := 0
	for _, c := range conns {
		if ctx.Err() != nil {
			break
		}
		if c.BusinessID == "" {
			continue
		}
		if s.d.Allowed != nil && !s.d.Allowed(ctx, c.BusinessID) {
			continue
		}
		if c.LastError == ErrBadToken.Error() && s.d.Now().Sub(c.UpdatedAt) < badTokenRetry {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, autoSyncTimeout)
		if _, err := s.SyncMenu(cctx, c.RestaurantID); err != nil {
			slog.Warn("kassa: avtomatik sinxron xato", "restaurant", c.RestaurantID, "err", err)
		} else {
			n++
			s.importPOSLogged(cctx, c.RestaurantID)
		}
		cancel()
	}
	return n
}

// markMissing — Poster'dan yo'qolgan taomlar "mavjud emas" bo'ladi (o'chirilmaydi).
func (s *Service) markMissing(ctx context.Context, restaurantID string, known map[string]string, seen map[string]bool, res *SyncResult) error {
	for ext, pid := range known {
		if seen[ext] {
			continue
		}
		cur, err := s.d.Menu.Product(ctx, restaurantID, pid)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if !cur.Available {
			continue
		}
		cur.Available = false
		if _, err := s.d.Menu.SaveProduct(ctx, restaurantID, *cur); err != nil {
			return err
		}
		res.Unavailable++
	}
	return nil
}

func mapPosterErr(err error) error {
	var apiErr *poster.APIError
	switch {
	case errors.Is(err, poster.ErrAuth):
		return ErrBadToken
	case errors.As(err, &apiErr):
		slog.Warn("kassa: Poster xato qaytardi", "method", apiErr.Method, "code", apiErr.Code, "msg", apiErr.Message)
		return ErrUpstream
	default:
		slog.Warn("kassa: Poster bilan bog'lanib bo'lmadi", "err", err)
		return ErrUpstream
	}
}

// mask — oxirgi to'rt belgi.
func mask(s string) string {
	if len(s) <= 4 {
		return strings.Repeat("•", len(s))
	}
	return "••••" + s[len(s)-4:]
}
