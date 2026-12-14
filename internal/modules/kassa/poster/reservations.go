package poster

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ┌─ STOL BRONI (ONDEXECOSY-695) ─────────────────────────────────────────┐
// Poster API'da bronni BEKOR QILISH yoki O'ZGARTIRISH yo'q (faqat create va
// get). getReservations javobida table_id ham yo'q - stol bandligi faqat
// getTablesForReservation (bo'sh stollar) orqali bilinadi.
// └──────────────────────────────────────────────────────────────────────┘

// MinReservationSeconds — Poster: davomiylik kamida 30 daqiqa.
const MinReservationSeconds = 1800

// ReservationRequest — incomingOrders.createReservation.
type ReservationRequest struct {
	SpotID      string `json:"spot_id"`
	TableID     int    `json:"table_id"`
	GuestsCount int    `json:"guests_count"`
	// Date — "Y-m-d H:i:s", Poster akkaunti vaqtida.
	Date     string `json:"date_reservation"`
	Duration int    `json:"duration"`
	ClientID int    `json:"client_id,omitempty"`
	Comment  string `json:"comment,omitempty"`
}

// CreateReservation — Poster'da stol broni, bron ID'si.
func (c *Client) CreateReservation(ctx context.Context, req ReservationRequest) (string, error) {
	var out struct {
		ID flexString `json:"incoming_order_id"`
	}
	if err := c.post(ctx, "incomingOrders.createReservation", req, &out); err != nil {
		return "", err
	}
	if !validID(string(out.ID)) {
		return "", fmt.Errorf("%w: incomingOrders.createReservation: ID yo'q", ErrUpstream)
	}
	return string(out.ID), nil
}

// HallTables — filialdagi stollar (o'chirilganlarsiz).
func (c *Client) HallTables(ctx context.Context, spotID string) ([]Table, error) {
	q := url.Values{}
	q.Set("spot_id", spotID)
	q.Set("without_deleted", "1")
	var out []Table
	if err := c.get(ctx, "spots.getTableHallTables", q, &out); err != nil {
		return nil, err
	}
	live := out[:0]
	for _, t := range out {
		if string(t.Deleted) != "1" {
			live = append(live, t)
		}
	}
	return live, nil
}

// FreeTables — [date, date+duration) da bronga bo'sh stollar ID'lari.
func (c *Client) FreeTables(ctx context.Context, spotID, date string, durationSec int) (map[string]bool, error) {
	q := url.Values{}
	q.Set("spot_id", spotID)
	q.Set("date_reservation", date)
	q.Set("duration", strconv.Itoa(max(durationSec, MinReservationSeconds)))
	var out struct {
		Free []struct {
			ID     flexString `json:"table_id"`
			SpotID flexString `json:"spot_id"`
		} `json:"freeTables"`
	}
	if err := c.get(ctx, "incomingOrders.getTablesForReservation", q, &out); err != nil {
		return nil, err
	}
	free := make(map[string]bool, len(out.Free))
	for _, t := range out.Free {
		if s := string(t.SpotID); s == "" || s == spotID {
			free[string(t.ID)] = true
		}
	}
	return free, nil
}

// TableMatches — OnDex stol nomi ("Zal · 4" yoki "4") Poster stoliga mosmi
// (TableFor bilan bir xil qoida).
func TableMatches(t Table, label string) bool {
	wants := []string{strings.ToLower(strings.TrimSpace(label))}
	if i := strings.LastIndex(label, "·"); i >= 0 {
		wants = append(wants, strings.ToLower(strings.TrimSpace(label[i+len("·"):])))
	}
	for _, want := range wants {
		if want != "" && (strings.ToLower(strings.TrimSpace(string(t.Num))) == want ||
			strings.ToLower(strings.TrimSpace(t.Title)) == want) {
			return true
		}
	}
	return false
}
