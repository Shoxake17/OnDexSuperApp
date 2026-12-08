package httpapi

import (
	"context"
	"errors"

	"chustapp/internal/modules/listings"
	"chustapp/internal/modules/notify"
)

// ListingsPorts — e'lonlar moduli (IJ-0, ONDEXECOSY-623) portlari:
// muallif telefoni (identity) va bildirishnoma (notify). Modul bu
// modullarning jadvallariga to'g'ridan-to'g'ri tegmaydi (ADR-003, R6).
func (s *Server) ListingsPorts() (listings.Phones, listings.Notifier) {
	var ph listings.Phones
	if s.UserRepo != nil {
		ph = listingsPhones{s}
	}
	return ph, listingsNotifier{s}
}

type listingsPhones struct{ s *Server }

func (a listingsPhones) PhoneOf(ctx context.Context, userID string) (string, error) {
	u, err := a.s.UserRepo.GetByID(ctx, userID)
	if err != nil {
		return "", err
	}
	if u == nil || u.Phone == "" {
		return "", errors.New("telefon yo'q")
	}
	return u.Phone, nil
}

type listingsNotifier struct{ s *Server }

func (a listingsNotifier) Notify(ctx context.Context, n listings.Notification) {
	if a.s.Notifier == nil || n.UserID == "" {
		return
	}
	a.s.Notifier.Notify(ctx, n.UserID, notify.Event{
		Module: "listings", Kind: n.Kind, Title: n.Title, Body: n.Body, Data: n.Data,
	})
}
