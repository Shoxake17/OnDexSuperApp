package ordersstore

import (
	"context"
	"errors"

	"chustapp/internal/kit/outbox"
	"chustapp/internal/modules/orders"
)

// WithOutbox — xotira rejimida (Postgres'siz) outbox hodisalari shu
// xotira navbatiga yoziladi.
func (r *MemoryOrderRepo) WithOutbox(st *outbox.MemoryStore) *MemoryOrderRepo {
	r.ob = st
	return r
}

// SaveWithEvents — Save + hodisalar. Xotirada tranzaksiya yo'q, lekin
// hodisa faqat Save muvaffaqiyatli bo'lsa qo'shiladi (jarayon o'lsa ikkalasi
// ham yo'qoladi - semantika bir xil).
func (r *MemoryOrderRepo) SaveWithEvents(ctx context.Context, o *orders.Order, evs []outbox.Event) error {
	if r.ob == nil {
		return errors.New("ordersstore: xotira outbox'i ulanmagan (WithOutbox)")
	}
	if err := r.Save(ctx, o); err != nil {
		return err
	}
	r.ob.Add(evs...)
	return nil
}
