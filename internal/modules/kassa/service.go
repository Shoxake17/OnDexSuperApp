package kassa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"chustapp/internal/modules/kassa/poster"
)

// maxNameLen — katalog taom nomi chegarasi (undan uzuni qisqartiriladi).
const maxNameLen = 200

// Deps — Service bog'liqliklari.
type Deps struct {
	Store Store
	Menu  Menu
	// Secrets — nil bo'lsa ulanish imkoni yo'q (ErrUnavailable).
	Secrets Sealer
	// PosterBaseURL — bo'sh = haqiqiy Poster. Testlarda soxta server.
	PosterBaseURL string
	Now           func() time.Time
}

// Service — kassa integratsiyasi mantiqi.
type Service struct {
	d Deps
	// syncMu — bitta restoranda bir vaqtda faqat bitta import (ikki marta
	// bosilsa taomlar ikki nusxada yaratilmasin).
	syncMu sync.Map // restaurantID -> *sync.Mutex
}

func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{d: d}
}

// Available — restoran ulana oladimi (shifrlash kaliti sozlanganmi).
func (s *Service) Available() bool { return s.d.Secrets != nil }

// Status — ulanish holati (ulanmagan bo'lsa nil, nil).
func (s *Service) Status(ctx context.Context, restaurantID string) (*Connection, error) {
	if restaurantID == "" {
		return nil, ErrInvalid
	}
	c, err := s.d.Store.GetConnection(ctx, restaurantID, ProviderPoster)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return c, err
}

// Connect — Poster tokenini tekshiradi va shifrlab saqlaydi. spotID bo'sh
// bo'lsa akkauntning birinchi filiali olinadi.
func (s *Service) Connect(ctx context.Context, restaurantID, token, spotID string) (*Connection, []poster.Spot, error) {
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
	c.Account = poster.Account(token)
	c.TokenEnc = enc
	c.TokenMasked = mask(token)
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
	return s.d.Store.DeleteConnection(ctx, restaurantID, ProviderPoster)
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
	products, err := poster.New(s.d.PosterBaseURL, token).Products(ctx)
	if err != nil {
		perr := mapPosterErr(err)
		s.recordSync(ctx, conn, nil, perr)
		return nil, perr
	}
	res, err := s.apply(ctx, restaurantID, conn.SpotID, products)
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
		Visible:    visible && string(p.Hidden) != "1",
	}, true
}

func (s *Service) apply(ctx context.Context, restaurantID, spotID string, products []poster.Product) (*SyncResult, error) {
	known, err := s.d.Store.ProductMap(ctx, restaurantID, ProviderPoster)
	if err != nil {
		return nil, err
	}
	res := &SyncResult{}
	seen := map[string]bool{}
	for _, p := range products {
		it, ok := ToMenuItem(p, spotID)
		if !ok {
			res.Skipped++
			continue
		}
		if seen[it.ExternalID] {
			continue
		}
		seen[it.ExternalID] = true
		if err := s.upsert(ctx, restaurantID, it, known, res); err != nil {
			return nil, err
		}
	}
	if err := s.markMissing(ctx, restaurantID, known, seen, res); err != nil {
		return nil, err
	}
	return res, nil
}

// upsert — bitta taom: mavjud bo'lsa yangilanadi, yo'q bo'lsa yaratiladi.
func (s *Service) upsert(ctx context.Context, restaurantID string, it MenuItem, known map[string]string, res *SyncResult) error {
	if pid, has := known[it.ExternalID]; has {
		cur, err := s.d.Menu.Product(ctx, restaurantID, pid)
		switch {
		case err == nil:
			next := *cur
			next.Name, next.Category, next.PriceTiyin, next.Available = it.Name, it.Category, it.PriceTiyin, it.Visible
			if next.ImageURL == "" {
				next.ImageURL = it.ImageURL // restoran o'z rasmini qo'ygan bo'lsa tegilmaydi
			}
			if next == *cur {
				res.Unchanged++
				return nil
			}
			if _, err := s.d.Menu.SaveProduct(ctx, restaurantID, next); err != nil {
				return err
			}
			res.Updated++
			return nil
		case !errors.Is(err, ErrNotFound):
			return err
		}
		// Restoran taomni OnDex'da o'chirgan - qaytadan yaratiladi.
	}
	pid, err := s.d.Menu.SaveProduct(ctx, restaurantID, CatalogProduct{
		Name: it.Name, Category: it.Category, PriceTiyin: it.PriceTiyin,
		ImageURL: it.ImageURL, Available: it.Visible,
	})
	if err != nil {
		return err
	}
	if err := s.d.Store.SaveProductMap(ctx, restaurantID, ProviderPoster, it.ExternalID, pid); err != nil {
		return err
	}
	res.Created++
	return nil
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
