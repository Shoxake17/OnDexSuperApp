package kassa

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"chustapp/internal/modules/kassa/poster"
)

// ┌─ POSTER AKSIYALARI VA TUZILMA O'ZGARISHLARI (ONDEXECOSY-688/689) ────┐
// Aksiyalar (P5): FAQAT o'qiladi va panelda ko'rsatiladi. Egasi qarori:
// mijoz ma'lumoti Poster'ga yuborilmaydi, bonus/keshbek OnDex Wallet'da.
// Poster aksiyasi Poster kassasida qo'llanadi; OnDex buyurtmasi narxi OnDex
// menyusidan (chegirma OnDex'da qo'yiladi) - ikki tizim narxi aralashmaydi.
//
// Tuzilma (P6): spot / register / waiter webhooklari keshlarni yangilaydi:
// kassa apparati (tablets) va Poster kuryer xodimi (couriers) keyingi
// so'rovda qayta o'qiladi; ulangan filial nomi yangilanadi, o'chirilsa
// panelda aniq xato.
// └──────────────────────────────────────────────────────────────────────┘

// Promotion — panel uchun Poster aksiyasi.
type Promotion struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Active    bool   `json:"active"`
	AutoApply bool   `json:"auto_apply"`
	DateStart string `json:"date_start,omitempty"`
	DateEnd   string `json:"date_end,omitempty"`
}

// maxPromotions — panelda ko'rsatiladigan aksiyalar chegarasi.
const maxPromotions = 200

// Promotions — restoran Poster akkauntidagi aksiyalar (jonli o'qiladi).
func (s *Service) Promotions(ctx context.Context, restaurantID string) ([]Promotion, error) {
	cl, _, err := s.clientFor(ctx, restaurantID)
	if err != nil {
		return nil, err
	}
	list, err := cl.Promotions(ctx)
	if err != nil {
		return nil, mapPosterErr(err)
	}
	now := s.d.Now().In(s.tz())
	out := make([]Promotion, 0, len(list))
	for _, p := range list {
		if len(out) >= maxPromotions {
			break
		}
		start, end := posterDate(p.DateStart, s.tz()), posterDate(p.DateEnd, s.tz())
		out = append(out, Promotion{
			ID: string(p.ID), Name: strings.TrimSpace(p.Name), AutoApply: string(p.AutoApply) == "1",
			Active:    (start.IsZero() || !now.Before(start)) && (end.IsZero() || now.Before(end)),
			DateStart: dateText(start), DateEnd: dateText(end),
		})
	}
	return out, nil
}

// posterDate — "2018-04-29 00:00:00"; "0000-00-00 ..." yoki bo'sh - nol vaqt.
func posterDate(v string, tz *time.Location) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(v), tz)
	if err != nil || t.Year() < 2000 {
		return time.Time{}
	}
	return t
}

func dateText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

// clientFor — restoran ulanishi bo'yicha Poster klienti.
func (s *Service) clientFor(ctx context.Context, restaurantID string) (*poster.Client, *Connection, error) {
	conn, err := s.d.Store.GetConnection(ctx, restaurantID, ProviderPoster)
	if errors.Is(err, ErrNotFound) {
		return nil, nil, ErrNotConnected
	}
	if err != nil {
		return nil, nil, err
	}
	if s.d.Secrets == nil {
		return nil, nil, ErrUnavailable
	}
	token, err := s.d.Secrets.Open(conn.TokenEnc)
	if err != nil {
		slog.Error("kassa: tokenni ochib bo'lmadi", "restaurant", restaurantID, "err", err)
		return nil, nil, ErrUnavailable
	}
	return poster.New(s.d.PosterBaseURL, token), conn, nil
}

// Webhook obyektlari (P6).
const (
	ObjSpot     = "spot"
	ObjRegister = "register"
	ObjWaiter   = "waiter"
)

// ErrSpotRemoved — ulangan filial Poster'da o'chirildi.
var ErrSpotRemoved = errors.New("Poster'da ulangan filial o'chirildi - panelda qayta ulab, boshqa filialni tanlang")

// applyStructure — filial / kassa apparati / xodim o'zgardi.
func (s *Service) applyStructure(ctx context.Context, c *Connection, w *webhookWork) {
	if w.devices {
		tablets.Delete(c.RestaurantID)
	}
	if w.staff {
		couriers.Delete(c.RestaurantID)
	}
	if !w.spotChanged && !w.spotRemoved {
		return
	}
	if w.spotRemoved {
		c.LastError = ErrSpotRemoved.Error()
	} else if cl, _, err := s.clientFor(ctx, c.RestaurantID); err == nil {
		if spots, err := cl.Spots(ctx); err == nil {
			for _, sp := range spots {
				if sp.ID == c.SpotID {
					c.SpotName = strings.TrimSpace(sp.Name)
				}
			}
		}
	}
	c.UpdatedAt = s.d.Now()
	if err := s.d.Store.SaveConnection(ctx, *c); err != nil {
		slog.Warn("kassa: filial o'zgarishi yozilmadi", "restaurant", c.RestaurantID, "err", err)
	}
}
