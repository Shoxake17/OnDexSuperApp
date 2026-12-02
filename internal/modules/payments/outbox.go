package payments

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"chustapp/internal/kit/outbox"
)

// TopicStatusChanged — to'lov yakuniy holatga keldi; bog'langan obyektga
// (buyurtma / zaklad / stol hisobi ulushi) xabar berish kerak.
//
// ┌─ NEGA OUTBOX ───────────────────────────────────────────────────────┐
// Avval to'lov holati saqlanib, keyin buyurtmaga xabar berilardi. Xabar
// xato bersa (ErrConflict, baza uzilishi) yoki jarayon shu oraliqda
// o'lsa, provayderning KEYINGI callback'i `p.Status == status` ni ko'rib
// jim qaytardi - buyurtma abadiy "to'lov kutilmoqda" da qolardi, pul esa
// mijozdan bloklangan. Endi xabar holat bilan BIR tranzaksiyada yoziladi
// va bajarilguncha qayta uriniladi.
// └────────────────────────────────────────────────────────────────────┘
const TopicStatusChanged = "payments.status_changed"

// StatusChangedEvent — payload.
type StatusChangedEvent struct {
	PaymentID string `json:"payment_id"`
	Status    Status `json:"status"`
}

// EventUpdater — to'lov va outbox hodisasini BIR tranzaksiyada yangilaydi.
type EventUpdater interface {
	UpdateWithEvents(ctx context.Context, p *Payment, evs []outbox.Event) error
}

// Waker — dispatcher'ni uyg'otadi.
type Waker interface{ Wake() }

// WithOutbox — yakuniy holat xabarlarini outbox orqali yuboradi.
func (s *Service) WithOutbox(w Waker) *Service {
	eu, ok := s.repo.(EventUpdater)
	if !ok {
		slog.Warn("payments: repo outbox'ni qo'llamaydi - xabarlar sinxron qoladi")
		return s
	}
	s.events, s.wake = eu, w
	return s
}

// RegisterOutbox — handlerlarni ulaydi.
func (s *Service) RegisterOutbox(d interface {
	Handle(topic string, h outbox.Handler)
}) {
	d.Handle(TopicStatusChanged, s.handleStatusChanged)
}

func notifiable(st Status) bool {
	switch st {
	case StatusHeld, StatusPaid, StatusCanceled, StatusFailed:
		return true
	}
	return false
}

// eventKey — tartib kaliti. Buyurtma to'lovi buyurtma ID'si bilan: orders
// hodisalari ham shu kalitda, ya'ni "to'lov bloklandi" va "restoran qabul
// qildi -> capture" aynan sodir bo'lgan tartibda bajariladi.
func eventKey(p *Payment) string {
	switch {
	case p.OrderID != "":
		return p.OrderID
	case p.ReservationID != "":
		return "reservation:" + p.ReservationID
	case p.BillShareID != "":
		return "billshare:" + p.BillShareID
	}
	return "payment:" + p.ID
}

// commitStatus — holatni saqlaydi va (yakuniy holatda) bog'langan obyektga
// xabar beradi. `notifyErr` - faqat sinxron yo'lda: holat saqlangan, xabar
// esa yiqildi (chaqiruvchi o'zi hal qiladi). Outbox yo'lida xabar hodisa
// sifatida yozilgan - xato faqat saqlashda bo'lishi mumkin.
func (s *Service) commitStatus(ctx context.Context, p *Payment) (notifyErr, err error) {
	if !notifiable(p.Status) {
		return nil, s.repo.Update(ctx, p)
	}
	if s.events != nil {
		ev, err := outbox.New(TopicStatusChanged, eventKey(p), StatusChangedEvent{PaymentID: p.ID, Status: p.Status})
		if err != nil {
			return nil, err
		}
		if err := s.events.UpdateWithEvents(ctx, p, []outbox.Event{ev}); err != nil {
			return nil, err
		}
		if s.wake != nil {
			s.wake.Wake()
		}
		return nil, nil
	}
	if err := s.repo.Update(ctx, p); err != nil {
		return nil, err
	}
	return s.notifyStatus(ctx, p, p.Status), nil
}

func (s *Service) notifyStatus(ctx context.Context, p *Payment, st Status) error {
	switch st {
	case StatusHeld, StatusPaid:
		return s.notifyPaid(ctx, p)
	case StatusCanceled, StatusFailed:
		return s.notifyFailed(ctx, p)
	}
	return nil
}

// handleStatusChanged — outbox handler'i. Bog'liq modullarning xabar
// qabul qiluvchilari idempotent (buyurtma: `PaymentState.Settled()`,
// zaklad/ulush: holat tekshiruvi).
func (s *Service) handleStatusChanged(ctx context.Context, d outbox.Delivery) error {
	var ev StatusChangedEvent
	if err := d.Decode(&ev); err != nil {
		return err
	}
	p, err := s.repo.GetByID(ctx, ev.PaymentID)
	if errors.Is(err, ErrNotFound) {
		return outbox.Permanent(fmt.Errorf("to'lov %s topilmadi", ev.PaymentID))
	}
	if err != nil {
		return err
	}
	err = s.notifyStatus(ctx, p, ev.Status)
	if errors.Is(err, ErrBillsDisabled) || errors.Is(err, ErrDepositsDisabled) {
		return outbox.Permanent(err)
	}
	return err
}
