package kassa

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"chustapp/internal/modules/kassa/poster"
)

// ┌─ KASSA SOTUVLARI OnDex STATISTIKASIGA (ONDEXECOSY-680) ──────────────┐
// Restoran zalda/kassada Poster'da urgan cheklar ham OnDex statistikasida
// ko'rinsin (1:1). Har avtomatik sinxronda ulangan filialning YOPILGAN
// cheklari olinadi; OnDex buyurtmasidan ochilgan cheklar ("OnDex #" izohi)
// tashlab ketiladi - ular OnDex buyurtmalari sifatida allaqachon sanalgan.
// Birinchi marta 31 kun orqaga; keyin oxirgi yozuvdan 2 kun ustma-ust
// (kech yopilgan/tahrirlangan cheklar ham yangilanadi).
// └──────────────────────────────────────────────────────────────────────┘

const (
	posBackfill = 31 * 24 * time.Hour
	posOverlap  = 48 * time.Hour
)

// ImportPOS — restoranning kassa sotuvlarini yangilaydi (yozilganlar soni).
func (s *Service) ImportPOS(ctx context.Context, restaurantID string) (int, error) {
	conn, err := s.d.Store.GetConnection(ctx, restaurantID, ProviderPoster)
	if errors.Is(err, ErrNotFound) {
		return 0, ErrNotConnected
	}
	if err != nil {
		return 0, err
	}
	if s.d.Secrets == nil {
		return 0, ErrUnavailable
	}
	token, err := s.d.Secrets.Open(conn.TokenEnc)
	if err != nil {
		return 0, ErrUnavailable
	}
	now := s.d.Now()
	from := now.Add(-posBackfill)
	last, err := s.d.Store.LatestPOSSale(ctx, restaurantID, ProviderPoster)
	if err != nil {
		return 0, err
	}
	if !last.IsZero() && last.Add(-posOverlap).After(from) {
		from = last.Add(-posOverlap)
	}
	list, err := poster.New(s.d.PosterBaseURL, token).ClosedTransactions(ctx, from.In(s.tz()), now.In(s.tz()))
	if err != nil {
		return 0, mapPosterErr(err)
	}
	sales := POSSalesFrom(restaurantID, conn.SpotID, list)
	if err := s.d.Store.SavePOSSales(ctx, sales); err != nil {
		return 0, err
	}
	return len(sales), nil
}

// POSSalesFrom — Poster cheklaridan kassa sotuvlari: faqat shu filial,
// yopilgan vaqti bor va OnDex buyurtmasidan ochilmagan.
func POSSalesFrom(restaurantID, spotID string, list []poster.ClosedTx) []POSSale {
	var out []POSSale
	for _, t := range list {
		at := t.Closed()
		if string(t.SpotID) != spotID || at.IsZero() || string(t.ID) == "" || strings.Contains(t.Comment, orderMarker) {
			continue
		}
		cash, card, other := t.Money()
		mode, _ := strconv.Atoi(string(t.ServiceMode))
		out = append(out, POSSale{RestaurantID: restaurantID, Provider: ProviderPoster, TransactionID: string(t.ID),
			ClosedAt: at, ServiceMode: mode, CashTiyin: cash, CardTiyin: card, OtherTiyin: other})
	}
	return out
}

// POSDay — bir kunlik kassa sotuvi.
type POSDay struct {
	Date         string `json:"date"` // YYYY-MM-DD, restoran vaqt zonasida
	Checks       int    `json:"checks"`
	RevenueTiyin int64  `json:"revenue_tiyin"`
}

// POSStats — davrdagi kassa sotuvlari jami va kunlar bo'yicha.
type POSStats struct {
	Provider     string   `json:"provider"`
	Checks       int      `json:"checks"`
	RevenueTiyin int64    `json:"revenue_tiyin"`
	CashTiyin    int64    `json:"cash_tiyin"`
	CardTiyin    int64    `json:"card_tiyin"`
	OtherTiyin   int64    `json:"other_tiyin"`
	Days         []POSDay `json:"days"`
}

// POSStatsFor — [from, to) davr; ulanmagan restoran - (nil, nil).
func (s *Service) POSStatsFor(ctx context.Context, restaurantID string, from, to time.Time) (*POSStats, error) {
	if _, err := s.d.Store.GetConnection(ctx, restaurantID, ProviderPoster); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	sales, err := s.d.Store.POSSales(ctx, restaurantID, ProviderPoster, from, to)
	if err != nil {
		return nil, err
	}
	out := &POSStats{Provider: ProviderPoster, Days: []POSDay{}}
	idx := map[string]int{}
	for _, sl := range sales {
		sum := sl.CashTiyin + sl.CardTiyin + sl.OtherTiyin
		out.Checks++
		out.RevenueTiyin += sum
		out.CashTiyin += sl.CashTiyin
		out.CardTiyin += sl.CardTiyin
		out.OtherTiyin += sl.OtherTiyin
		day := sl.ClosedAt.In(s.tz()).Format("2006-01-02")
		i, ok := idx[day]
		if !ok {
			i = len(out.Days)
			idx[day] = i
			out.Days = append(out.Days, POSDay{Date: day})
		}
		out.Days[i].Checks++
		out.Days[i].RevenueTiyin += sum
	}
	return out, nil
}

func (s *Service) importPOSLogged(ctx context.Context, restaurantID string) {
	if n, err := s.ImportPOS(ctx, restaurantID); err != nil {
		slog.Warn("kassa: kassa sotuvlari olinmadi", "restaurant", restaurantID, "err", err)
	} else if n > 0 {
		slog.Debug("kassa: kassa sotuvlari yangilandi", "restaurant", restaurantID, "n", n)
	}
}
