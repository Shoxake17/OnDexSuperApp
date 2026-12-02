package orders

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"chustapp/internal/kit/outbox"
)

// TopicStatusChanged — buyurtma holati o'zgardi (outbox hodisasi, kalit =
// buyurtma ID: bitta buyurtma hodisalari ketma-ket bajariladi).
const TopicStatusChanged = "orders.status_changed"

// StatusChangedEvent — `orders.status_changed` payload'i.
type StatusChangedEvent struct {
	OrderID string    `json:"order_id"`
	From    Status    `json:"from"`
	To      Status    `json:"to"`
	At      time.Time `json:"at"`
}

// EventSaver — buyurtma va outbox hodisalarini BIR tranzaksiyada saqlaydi.
// `Repository` ga qo'shimcha (ixtiyoriy) imkoniyat: testlardagi soxta
// repolar uni bajarmasa ham ishlaydi (ta'sirlar sinxron bajariladi).
type EventSaver interface {
	SaveWithEvents(ctx context.Context, o *Order, evs []outbox.Event) error
}

// Waker — yangi hodisa yozilganini dispatcher'ga bildiradi.
type Waker interface{ Wake() }

// WithOutbox — holat o'zgarishidagi pul ta'sirlarini (karta capture/release,
// wallet qaytarish, keshbek) outbox orqali bajaradi. Repo `EventSaver`
// bo'lmasa o'zgarish yo'q (sinxron yo'l qoladi) - xato yashirinmasin deb log.
func (s *Service) WithOutbox(w Waker) *Service {
	es, ok := s.repo.(EventSaver)
	if !ok {
		slog.Warn("orders: repo outbox'ni qo'llamaydi - ta'sirlar sinxron qoladi")
		return s
	}
	s.events, s.wake = es, w
	return s
}

// RegisterOutbox — orders hodisalari handlerlarini dispatcher'ga ulaydi.
func (s *Service) RegisterOutbox(d interface {
	Handle(topic string, h outbox.Handler)
}) {
	d.Handle(TopicStatusChanged, s.handleStatusChanged)
}

// saveTransition — holatni (outbox yoqilgan bo'lsa hodisa bilan birga) saqlaydi.
func (s *Service) saveTransition(ctx context.Context, o *Order, from, to Status) error {
	if s.events == nil {
		return s.repo.Save(ctx, o)
	}
	ev, err := outbox.New(TopicStatusChanged, o.ID, StatusChangedEvent{
		OrderID: o.ID, From: from, To: to, At: o.UpdatedAt,
	})
	if err != nil {
		return err
	}
	return s.events.SaveWithEvents(ctx, o, []outbox.Event{ev})
}

// afterTransition — saqlangandan keyin: outbox rejimida dispatcher'ni
// uyg'otadi, aks holda ta'sirlarni shu yerda (eski, sinxron yo'l) bajaradi.
func (s *Service) afterTransition(ctx context.Context, o *Order, to Status) {
	if s.events != nil {
		if s.wake != nil {
			s.wake.Wake()
		}
		return
	}
	if err := s.transitionEffects(ctx, o, to); err != nil {
		slog.Error("holat o'zgarishi ta'siri bajarilmadi", "order", o.ID, "to", to, "error", err)
	}
}

// transitionEffects — holat o'zgarishining boshqa modullarga ta'siri.
// Hammasi IDEMPOTENT (outbox qayta urinadi).
func (s *Service) transitionEffects(ctx context.Context, o *Order, to Status) error {
	return errors.Join(s.settlePayment(ctx, o, to), s.creditCashback(ctx, o, to))
}

// handleStatusChanged — outbox handler'i: buyurtma YANGIDAN o'qiladi
// (to'lov holati avvalgi urinishda o'zgargan bo'lishi mumkin), ta'sir
// payload'dagi `To` bo'yicha.
func (s *Service) handleStatusChanged(ctx context.Context, d outbox.Delivery) error {
	var ev StatusChangedEvent
	if err := d.Decode(&ev); err != nil {
		return err
	}
	o, err := s.repo.GetByID(ctx, ev.OrderID)
	if errors.Is(err, ErrNotFound) {
		return outbox.Permanent(fmt.Errorf("buyurtma %s topilmadi", ev.OrderID))
	}
	if err != nil {
		return err
	}
	return s.transitionEffects(ctx, o, ev.To)
}
