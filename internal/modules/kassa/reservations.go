package kassa

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"chustapp/internal/modules/kassa/poster"
)

// ┌─ STOL BRONI <-> POSTER (ONDEXECOSY-695) ──────────────────────────────┐
// 1) OnDex bron yaratishda Poster'da shu vaqtga band stol tanlanmaydi
//    (getTablesForReservation). Poster javob bermasa bron OnDex bo'yicha
//    davom etadi - kassa nosozligi mijoz bronini to'xtatmaydi.
// 2) OnDex bron tasdiqlanganda (zakladsiz yoki to'langan) Poster'da ham
//    bron ochiladi - kassir zalni Poster'da to'liq ko'radi. Mijoz ismi /
//    telefoni ketmaydi (ONDEXECOSY-691) - umumiy "OnDex mijozi".
// Poster bronni bekor qilish API'sini bermaydi: OnDex'da bekor qilingan
// bron Poster'da qo'lda bekor qilinadi (panel xabari buni aytadi).
// Ikkalasi ham buyurtma flag'i (kassa.orders) yoqilgan biznesda ishlaydi.
// └──────────────────────────────────────────────────────────────────────┘

// ReservationInfo — Poster'ga yuboriladigan bron (provayderdan mustaqil).
type ReservationInfo struct {
	ID           string
	RestaurantID string
	TableLabel   string
	PartySize    int
	StartsAt     time.Time
	EndsAt       time.Time
	DepositTiyin int64
	Comment      string
}

// reservationTimeout — bron yaratish yo'lidagi Poster so'rovi chegarasi.
const reservationTimeout = 4 * time.Second

// reservationClient — bron uchun Poster klienti (ulanmagan / flag o'chiq: nil).
func (s *Service) reservationClient(ctx context.Context, restaurantID string) (*poster.Client, *Connection) {
	cl, conn, err := s.clientFor(ctx, restaurantID)
	if err != nil || !s.ordersAllowed(ctx, conn) {
		return nil, nil
	}
	return cl, conn
}

// BusyTables — OnDex stol nomlaridan [start, end) da Poster'da band
// bo'lganlari. Kassa ulanmagan yoki javob bermasa bo'sh (hech biri band emas).
func (s *Service) BusyTables(ctx context.Context, restaurantID string, labels []string, start, end time.Time) map[string]bool {
	cl, conn := s.reservationClient(ctx, restaurantID)
	if cl == nil || len(labels) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, reservationTimeout)
	defer cancel()
	tables, err := cl.HallTables(ctx, conn.SpotID)
	if err != nil {
		slog.Warn("kassa: Poster stollari olinmadi (bron OnDex bo'yicha)", "restaurant", restaurantID, "err", err)
		return nil
	}
	free, err := cl.FreeTables(ctx, conn.SpotID, start.In(s.tz()).Format("2006-01-02 15:04:05"), int(end.Sub(start)/time.Second))
	if err != nil {
		slog.Warn("kassa: Poster bo'sh stollari olinmadi (bron OnDex bo'yicha)", "restaurant", restaurantID, "err", err)
		return nil
	}
	busy := map[string]bool{}
	for _, l := range labels {
		for _, t := range tables {
			if poster.TableMatches(t, l) {
				if !free[string(t.ID)] {
					busy[l] = true
				}
				break
			}
		}
	}
	return busy
}

// PushReservation — tasdiqlangan OnDex bronini Poster'da ochadi.
func (s *Service) PushReservation(ctx context.Context, r ReservationInfo) {
	cl, conn := s.reservationClient(ctx, r.RestaurantID)
	if cl == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tables, err := cl.HallTables(ctx, conn.SpotID)
	if err != nil {
		slog.Warn("kassa: bron Poster'ga yuborilmadi", "reservation", r.ID, "err", err)
		return
	}
	tableID := 0
	for _, t := range tables {
		if poster.TableMatches(t, r.TableLabel) {
			tableID, _ = strconv.Atoi(string(t.ID))
			break
		}
	}
	if tableID == 0 {
		slog.Warn("kassa: bron stoli Poster'da topilmadi", "reservation", r.ID, "table", r.TableLabel)
		return
	}
	cid, err := s.onDexClientID(ctx, cl, conn)
	if err != nil {
		slog.Warn("kassa: bron Poster'ga yuborilmadi (mijoz)", "reservation", r.ID, "err", err)
		return
	}
	clientID, _ := strconv.Atoi(cid)
	req := poster.ReservationRequest{
		SpotID: conn.SpotID, TableID: tableID, GuestsCount: max(r.PartySize, 1),
		Date:     r.StartsAt.In(s.tz()).Format("2006-01-02 15:04:05"),
		Duration: max(int(r.EndsAt.Sub(r.StartsAt)/time.Second), poster.MinReservationSeconds),
		ClientID: clientID, Comment: reservationNote(r),
	}
	id, err := cl.CreateReservation(ctx, req)
	if err != nil {
		slog.Warn("kassa: bron Poster'ga yuborilmadi", "reservation", r.ID, "err", err)
		return
	}
	slog.Info("kassa: bron Poster'ga yuborildi", "reservation", r.ID, "poster_reservation", id)
}

func reservationNote(r ReservationInfo) string {
	n := "OnDex bron #" + r.ID
	if r.DepositTiyin > 0 {
		n += ", zaklad " + strconv.FormatInt(r.DepositTiyin/100, 10) + " so'm to'langan"
	}
	if r.Comment != "" {
		n += ". " + r.Comment
	}
	return n
}
