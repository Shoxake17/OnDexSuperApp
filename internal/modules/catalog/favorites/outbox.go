package favorites

import (
	"context"

	"chustapp/internal/kit/outbox"
	"chustapp/internal/modules/identity/users"
)

// RegisterOutbox — catalog o'z sevimlilarini akkaunt o'chirilganda o'zi
// tozalaydi (`identity.user_deleted`). Avval buni identity moduli bu
// jadvalga to'g'ridan-to'g'ri SQL bilan qilardi (ADR-003 buzilishi).
func RegisterOutbox(d interface {
	Handle(topic string, h outbox.Handler)
}, repo Repository) {
	d.Handle(users.TopicUserDeleted, func(ctx context.Context, dl outbox.Delivery) error {
		var ev users.UserDeletedEvent
		if err := dl.Decode(&ev); err != nil {
			return err
		}
		return repo.RemoveAll(ctx, ev.UserID)
	})
}
