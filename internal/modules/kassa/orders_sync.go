package kassa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"chustapp/internal/modules/kassa/poster"
)

// ┌─ POSTER <-> ONDEX HOLAT SINXRONI (ONDEXECOSY-660) ───────────────────┐
// Egasi talabi: restoran xodimi FAQAT Poster'da ishlaydi, OnDex o'zi
// ergashadi (va aksincha, API imkon bergan joyda).
//
// Poster -> OnDex:
//   onlayn buyurtma qabul qilindi (1)   -> accepted (+ kuryer qidiruvi)
//   chek "tayyorlanmoqda" (20)          -> preparing
//   chek "tayyor" (30+) yoki to'landi   -> ready
//   bekor (7) / chek o'chirildi (3, 70) -> yangi buyurtma bo'lsa rad etiladi
//                                          (pul qaytadi); qabul qilingan bo'lsa
//                                          ogohlantirish (OnDex qoidasi
//                                          restoranga bekor qildirmaydi)
// OnDex -> Poster:
//   kuryer oldi (picked_up)  -> chek 40 "yo'lda"
//   yetkazildi (delivered)   -> chek 50 "yetkazildi"
//
// Poster API'da onlayn buyurtmani qabul/bekor qilish va chekka 20/30
// yozish metodi YO'Q (faqat 40/50) - shu sabab bu yo'nalishlar bir
// tomonlama. "Kuryer oldi"/"yetkazildi" esa kuryerning o'zi bosadigan
// OnDex holatlari - Poster'dagi 40/50 ularni o'zgartirmaydi.
// └──────────────────────────────────────────────────────────────────────┘

// tablets — restoran -> Poster kassa apparati ID'si (updateTransaction uchun).
var tablets sync.Map

func ondexTerminal(st string) bool {
	switch st {
	case "delivered", "served", "rejected", "cancelled", "not_picked_up":
		return true
	}
	return false
}

// pollStatuses — ochiq yuborishlar bo'yicha ikki tomonlama holat sinxroni.
func (s *Service) pollStatuses(ctx context.Context, cl *poster.Client, conn *Connection) error {
	now := s.d.Now()
	open, err := s.d.Store.OpenOrderPushes(ctx, conn.RestaurantID, ProviderPoster, now.Add(-statusWatch))
	if err != nil || len(open) == 0 {
		return err
	}
	incoming, err := s.incomingByID(ctx, cl, open, now)
	if err != nil {
		return err
	}
	lookups := 0
	for i := range open {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p := &open[i]
		before := *p
		s.syncOne(ctx, cl, conn, p, incoming, &lookups)
		if *p != before {
			p.UpdatedAt = s.d.Now()
			s.savePush(ctx, p)
		}
	}
	return nil
}

// incomingByID — hali qabul qilinmagan yuborishlar bo'lsa Poster ro'yxati.
func (s *Service) incomingByID(ctx context.Context, cl *poster.Client, open []OrderPush, now time.Time) (map[string]poster.IncomingOrder, error) {
	oldest, need := now, false
	for _, p := range open {
		if p.PosterStatus <= 0 || p.TransactionID == "" {
			need = true
			if p.CreatedAt.Before(oldest) {
				oldest = p.CreatedAt
			}
		}
	}
	if !need {
		return nil, nil
	}
	tz := s.tz()
	list, err := cl.IncomingOrders(ctx, oldest.Add(-15*time.Minute).In(tz), now.Add(time.Minute).In(tz))
	if err != nil {
		return nil, mapPosterErr(err)
	}
	byID := make(map[string]poster.IncomingOrder, len(list))
	for _, io := range list {
		byID[io.OrderID()] = io
	}
	return byID, nil
}

// syncOne — bitta buyurtma: Poster holatini OnDex'ga va OnDex holatini Poster'ga.
func (s *Service) syncOne(ctx context.Context, cl *poster.Client, conn *Connection, p *OrderPush,
	incoming map[string]poster.IncomingOrder, lookups *int) {

	st, err := s.d.Orders.Status(ctx, p.OrderID)
	if err != nil {
		slog.Warn("kassa: OnDex buyurtma holati o'qilmadi", "order", p.OrderID, "err", err)
		return
	}
	var stop bool
	if st, stop = s.syncIncoming(ctx, cl, p, st, incoming, lookups); stop {
		return
	}
	// OnDex buyurtmasi Poster'dan tashqari yakunlangan (OnDex'da rad etildi va h.k.).
	if ondexTerminal(st) && st != "delivered" && (st != "served" || !p.DineIn) {
		switch {
		case p.PosterStatus <= 0 && p.TransactionID != "" &&
			p.CheckStatus != poster.CheckClosed && p.CheckStatus != poster.CheckRemoved:
			// ONDEXECOSY-706: Poster qabul qilinmagan onlayn buyurtmaga ham chek
			// ochib qo'yadi. Uni o'chirsak onlayn buyurtma "yangi" navbatdan
			// chiqadi (prod tajriba 2026-12-17: status 0->1, chek 3/70) - kassirga
			// qo'lda ish qolmaydi.
			if !s.removeCheck(ctx, cl, conn, p, st) {
				return // tarmoq xatosi - keyingi aylanishda qayta
			}
		case p.PosterStatus <= 0:
			// Chek raqami hali ma'lum emas: Poster API onlayn buyurtmani
			// bekor qila olmaydi (ONDEXECOSY-685) - kassir ko'radi, kuzatuv
			// davom etadi; chek paydo bo'lsa yuqoridagi holat o'chiradi.
			if !strings.Contains(p.Warning, "qo'lda bekor") {
				p.Warning = appendNote(p.Warning, "OnDex'da yakunlandi ("+st+") — Poster'dagi onlayn buyurtmani qo'lda bekor qiling")
			}
			return
		case p.TransactionID != "" && p.CheckStatus != poster.CheckClosed && p.CheckStatus != poster.CheckRemoved:
			// Qabul qilingan chek OnDex'da bekor bo'ldi - Poster'da ham o'chiriladi.
			if !s.removeCheck(ctx, cl, conn, p, st) {
				return // tarmoq xatosi - keyingi aylanishda qayta
			}
		}
		p.Done = true
		return
	}
	if st, stop = s.syncCheck(ctx, cl, p, st, lookups); stop {
		return
	}
	if p.DineIn {
		s.syncDineIn(ctx, cl, conn, p, st)
		return
	}
	s.syncDelivery(ctx, cl, conn, p, st)
}

// syncDineIn (ONDEXECOSY-679) — stol buyurtmasi berildi (served) va stol
// hisobi to'liq to'landi: chek naqd/naqdsiz ulush bo'yicha yopiladi.
func (s *Service) syncDineIn(ctx context.Context, cl *poster.Client, conn *Connection, p *OrderPush, st string) {
	checkOpen := p.CheckStatus != poster.CheckClosed && p.CheckStatus != poster.CheckRemoved
	if !checkOpen || p.TransactionID == "" {
		p.Done = st == "served"
		return
	}
	if st != "served" || p.TotalTiyin <= 0 {
		return
	}
	pay, err := s.d.Orders.DineInPayment(ctx, p.OrderID)
	if err != nil {
		slog.Warn("kassa: stol hisobi o'qilmadi", "order", p.OrderID, "err", err)
		return
	}
	if !pay.Paid {
		return // hisob hali to'lanmagan - keyingi aylanishda
	}
	if pay.CashTiyin > 0 && conn.CashByCashier {
		// ONDEXECOSY-704: naqd ulushli stol hisobini kassir yopadi (fiskal chek kassada).
		slog.Info("kassa: naqd stol cheki kassirga qoldirildi", "order", p.OrderID, "check", p.TransactionID)
		p.Done = true
		return
	}
	p.Done = s.closeCheck(ctx, cl, conn, p, func(sum int64) (int64, int64) {
		all := pay.CashTiyin + pay.CashlessTiyin
		if all <= 0 {
			return 0, sum
		}
		cash := sum * pay.CashTiyin / all
		return cash, sum - cash
	})
}

// syncIncoming — onlayn buyurtma: qabul (chek ID'si bilan) yoki bekor.
func (s *Service) syncIncoming(ctx context.Context, cl *poster.Client, p *OrderPush, st string,
	incoming map[string]poster.IncomingOrder, lookups *int) (string, bool) {

	if p.PosterStatus > 0 && p.TransactionID != "" {
		return st, false
	}
	io, ok := incoming[p.ExternalID]
	if !ok && *lookups < maxStatusLookups {
		// Ro'yxat faqat yangi buyurtmalarni qaytarishi mumkin - bittalab so'raymiz.
		*lookups++
		if one, err := cl.IncomingOrder(ctx, p.ExternalID); err == nil {
			io, ok = *one, true
		}
	}
	if !ok {
		return st, false
	}
	if tx := string(io.TransactionID); tx != "" && tx != "0" {
		p.TransactionID = tx
	}
	switch code := io.StatusCode(); {
	case code == poster.IncomingAccepted && p.PosterStatus != code:
		p.PosterStatus = code
		if st != "created" {
			return st, false
		}
		if err := s.d.Orders.Accept(ctx, p.OrderID); err != nil {
			slog.Warn("kassa: Poster'da qabul qilingan buyurtma OnDex'da qabul qilinmadi", "order", p.OrderID, "err", err)
			return st, false
		}
		return "accepted", false
	case code == poster.IncomingCanceled:
		p.PosterStatus = code
		s.posterCancelled(ctx, p, st)
		return st, true
	}
	return st, false
}

// syncCheck — chek: tayyorlanmoqda / tayyor / to'landi / o'chirildi.
func (s *Service) syncCheck(ctx context.Context, cl *poster.Client, p *OrderPush, st string, lookups *int) (string, bool) {
	// Yetkazilgan buyurtmada ham chek o'qiladi: yopilgan (to'langan) chekka
	// Poster bosqich yozdirmaydi ("processing_status is undefined", prod
	// 2026-12-13) - yozishdan oldin holat ma'lum bo'lishi shart.
	if p.TransactionID == "" || (ondexTerminal(st) && st != "delivered") || *lookups >= maxStatusLookups {
		return st, false
	}
	*lookups++
	tx, err := cl.Transaction(ctx, p.TransactionID)
	if err != nil {
		slog.Warn("kassa: Poster cheki o'qilmadi", "order", p.OrderID, "err", err)
		return st, false
	}
	p.CheckStatus, p.PosterStage = tx.StatusCode(), tx.Stage()
	if ondexTerminal(st) {
		return st, false // faqat holat yangilanadi, OnDex buyurtmasi o'zgarmaydi
	}
	switch {
	case p.CheckStatus == poster.CheckRemoved || p.PosterStage == poster.StageDeleted:
		s.posterCancelled(ctx, p, st)
		return st, true
	case p.PosterStage >= poster.StageReady || p.CheckStatus == poster.CheckClosed:
		return s.advance(ctx, p, st, "ready"), false
	case p.PosterStage == poster.StagePreparing:
		return s.advance(ctx, p, st, "preparing"), false
	}
	return st, false
}

// syncDelivery — OnDex -> Poster: kuryer oldi (40) / yetkazildi (50).
func (s *Service) syncDelivery(ctx context.Context, cl *poster.Client, conn *Connection, p *OrderPush, st string) {
	want := 0
	switch st {
	case "picked_up":
		want = poster.StageEnRoute
	case "delivered":
		want = poster.StageDelivered
	}
	// Yopilgan/o'chirilgan chekka bosqich yozilmaydi (Poster uni o'zgartirmaydi).
	checkOpen := p.CheckStatus != poster.CheckClosed && p.CheckStatus != poster.CheckRemoved
	// Poster bosqichni sakratmasin: yetkazildi (50) dan oldin yo'lda (40).
	if want == poster.StageDelivered && p.PushedStage < poster.StageEnRoute && p.PosterStage < poster.StageEnRoute {
		want = poster.StageEnRoute
	}
	if want > p.PushedStage && p.TransactionID != "" && checkOpen {
		err := s.pushStage(ctx, cl, conn, p, want)
		var apiErr *poster.APIError
		switch {
		case err == nil:
			p.PushedStage = want
		case errors.As(err, &apiErr):
			// Poster so'rovni rad etdi - har 5 soniyada qayta urinmaymiz.
			p.PushedStage = want
			p.Warning = appendNote(p.Warning, "Poster chekiga holat yozilmadi: "+apiErr.Message)
			slog.Warn("kassa: Poster chekiga holat yozilmadi (qayta urinilmaydi)", "order", p.OrderID, "stage", want, "err", err)
		default:
			slog.Warn("kassa: Poster chekiga holat yozilmadi", "order", p.OrderID, "stage", want, "err", err)
		}
	}
	if st != "delivered" {
		return
	}
	switch {
	case !checkOpen || p.TransactionID == "":
		p.Done = true
	case p.PushedStage >= poster.StageDelivered && !p.Prepaid && conn.CashByCashier:
		// ONDEXECOSY-704: naqd chekni kassir terminalda yopadi (fiskal chek
		// kassada chiqadi) - OnDex uni yopmaydi, kuzatish tugaydi.
		slog.Info("kassa: naqd chek kassirga qoldirildi", "order", p.OrderID, "check", p.TransactionID)
		p.Done = true
	case p.PushedStage >= poster.StageDelivered:
		// ONDEXECOSY-677: yetkazildi - chek to'lov bilan yopiladi (eski yozuvda
		// summa yo'q - avvalgidek ochiq qoladi, kassir yopadi).
		p.Done = p.TotalTiyin <= 0 || s.closeCheck(ctx, cl, conn, p, func(sum int64) (int64, int64) {
			if p.Prepaid {
				return 0, sum
			}
			return sum, 0
		})
	}
}

// closeCheck — yetkazilgan buyurtma chekini yopadi: onlayn to'langan -
// karta, aks holda naqd (kuryer olgan). Summa Poster chekining O'Z summasi
// (chek muvozanatda qoladi); OnDex jamidan farq qilsa ogohlantirish.
// false - tarmoq xatosi (keyingi aylanishda qayta).
func (s *Service) closeCheck(ctx context.Context, cl *poster.Client, conn *Connection, p *OrderPush,
	split func(sum int64) (cash, card int64)) bool {
	tx, err := cl.Transaction(ctx, p.TransactionID)
	if err == nil && tx.StatusCode() != poster.CheckOpen {
		p.CheckStatus, p.PosterStage = tx.StatusCode(), tx.Stage() // kassir o'zi yopgan/o'chirgan
		return true
	}
	var tabletID string
	if err == nil {
		tabletID, err = tabletOf(ctx, cl, conn)
	}
	sum := p.TotalTiyin
	if err == nil {
		if ps := tx.SumTiyin(); ps > 0 {
			if diff := ps - p.TotalTiyin; diff >= 100 || diff <= -100 {
				p.Warning = appendNote(p.Warning, fmt.Sprintf("Poster chek summasi %d so'm, OnDex'da %d so'm - farqni tekshiring",
					ps/100, p.TotalTiyin/100))
			}
			sum = ps
		}
		req := poster.CloseRequest{SpotID: conn.SpotID, TabletID: tabletID, TransactionID: p.TransactionID}
		req.CashTiyin, req.CardTiyin = split(sum)
		err = cl.CloseTransaction(ctx, req)
	}
	var apiErr *poster.APIError
	switch {
	case err == nil:
		p.CheckStatus, p.PosterStage = poster.CheckClosed, poster.StageClosed
		slog.Info("kassa: yetkazilgan buyurtma cheki Poster'da yopildi", "order", p.OrderID, "check", p.TransactionID,
			"prepaid", p.Prepaid, "dine_in", p.DineIn, "sum", sum)
		return true
	case errors.As(err, &apiErr):
		p.Warning = appendNote(p.Warning, "Poster cheki yopilmadi: "+apiErr.Message+" - kassada yoping")
		slog.Warn("kassa: Poster cheki yopilmadi (qayta urinilmaydi)", "order", p.OrderID, "err", err)
		return true
	default:
		slog.Warn("kassa: Poster cheki yopilmadi (qayta urinadi)", "order", p.OrderID, "err", err)
		return false
	}
}

// advance — OnDex buyurtmasini restoran nomidan oldinga suradi.
func (s *Service) advance(ctx context.Context, p *OrderPush, st, to string) string {
	rank := map[string]int{"created": 0, "accepted": 1, "preparing": 2, "ready": 3}
	cur, ok := rank[st]
	if !ok || cur >= rank[to] {
		return st
	}
	if err := s.d.Orders.Advance(ctx, p.OrderID, to); err != nil {
		slog.Warn("kassa: Poster holati OnDex'ga o'tmadi", "order", p.OrderID, "to", to, "err", err)
		return st
	}
	slog.Info("kassa: Poster holati OnDex'ga o'tdi", "order", p.OrderID, "to", to)
	return to
}

// posterCancelled — Poster'da bekor/o'chirildi.
func (s *Service) posterCancelled(ctx context.Context, p *OrderPush, st string) {
	p.Done = true
	if ondexTerminal(st) {
		return
	}
	err := s.d.Orders.Reject(ctx, p.OrderID)
	switch {
	case err == nil:
		slog.Info("kassa: Poster'da bekor qilingan buyurtma OnDex'da rad etildi", "order", p.OrderID)
	case errors.Is(err, ErrNotAllowed):
		p.Warning = appendNote(p.Warning,
			"Poster'da bekor qilindi, lekin OnDex'da buyurtma allaqachon qabul qilingan — OnDex qo'llab-quvvatlashiga murojaat qiling")
		slog.Warn("kassa: Poster'da bekor qilindi, OnDex'da bekor qilib bo'lmaydi", "order", p.OrderID, "status", st)
	default:
		p.Done = false // keyingi aylanishda qayta urinadi
		slog.Warn("kassa: Poster'da bekor qilingan buyurtma OnDex'da rad etilmadi", "order", p.OrderID, "err", err)
	}
}

// pushStage — chekka 40/50 yozadi.
func (s *Service) pushStage(ctx context.Context, cl *poster.Client, conn *Connection, p *OrderPush, stage int) error {
	tabletID, err := tabletOf(ctx, cl, conn)
	if err != nil {
		return err
	}
	return cl.SetDeliveryStage(ctx, conn.SpotID, tabletID, p.TransactionID, stage)
}

// tabletOf — filialning kassa apparati ID'si (keshlanadi).
func tabletOf(ctx context.Context, cl *poster.Client, conn *Connection) (string, error) {
	if tab, ok := tablets.Load(conn.RestaurantID); ok {
		if id, _ := tab.(string); id != "" {
			return id, nil
		}
	}
	id, err := cl.TabletFor(ctx, conn.SpotID)
	if err != nil {
		return "", err
	}
	if id == "" {
		return "", &poster.APIError{Method: "access.getTablets", Message: "filialda kassa apparati topilmadi"}
	}
	tablets.Store(conn.RestaurantID, id)
	return id, nil
}

// removeCheck — OnDex'da bekor bo'lgan buyurtmaning Poster chekini o'chiradi.
// false - tarmoq xatosi (keyingi aylanishda qayta urinish kerak).
func (s *Service) removeCheck(ctx context.Context, cl *poster.Client, conn *Connection, p *OrderPush, st string) bool {
	tabletID, err := tabletOf(ctx, cl, conn)
	if err == nil {
		err = cl.RemoveTransaction(ctx, tabletID, p.TransactionID)
	}
	var apiErr *poster.APIError
	switch {
	case err == nil:
		p.CheckStatus, p.PosterStage = poster.CheckRemoved, poster.StageDeleted
		slog.Info("kassa: OnDex'da bekor bo'lgan buyurtma cheki Poster'da o'chirildi", "order", p.OrderID, "status", st)
		return true
	case errors.As(err, &apiErr):
		p.Warning = appendNote(p.Warning, "OnDex'da yakunlandi ("+st+"), Poster cheki o'chirilmadi: "+apiErr.Message+" — qo'lda o'chiring")
		slog.Warn("kassa: Poster cheki o'chirilmadi", "order", p.OrderID, "err", err)
		return true
	default:
		slog.Warn("kassa: Poster cheki o'chirilmadi (qayta urinadi)", "order", p.OrderID, "err", err)
		return false
	}
}
