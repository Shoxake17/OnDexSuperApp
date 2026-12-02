package ordersstore

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"chustapp/internal/kit/outbox"
	"chustapp/internal/kit/storage/storagetest"
	"chustapp/internal/modules/orders"
)

// SaveWithEvents: buyurtma va hodisa birga yoziladi; versiya ziddiyatida
// (ErrConflict) hodisa ham YOZILMAYDI va `o` versiyasi o'zgarmaydi.
func TestPgSaveWithEventsAtomic(t *testing.T) {
	pool := storagetest.Pool(t)
	ctx := context.Background()
	repo := NewPgOrderRepo(pool)
	now := time.Now()
	o := &orders.Order{
		ID: fmt.Sprintf("o-ob-%d", now.UnixNano()), CustomerID: "c1", RestaurantID: "r1",
		Status: orders.StatusCreated, SubtotalTiyin: 1000, TotalTiyin: 1000,
		Items: []orders.Item{}, History: []orders.StatusChange{},
		CreatedAt: now, UpdatedAt: now, Version: 1,
	}
	if err := repo.Save(ctx, o); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM outbox.events WHERE key = $1`, o.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	ev := func() []outbox.Event {
		e, err := outbox.New(orders.TopicStatusChanged, o.ID, orders.StatusChangedEvent{OrderID: o.ID, To: orders.StatusAccepted})
		if err != nil {
			t.Fatal(err)
		}
		return []outbox.Event{e}
	}

	o.Status = orders.StatusAccepted
	if err := repo.SaveWithEvents(ctx, o, ev()); err != nil {
		t.Fatal(err)
	}
	if count() != 1 {
		t.Fatalf("hodisa yozilmadi: %d", count())
	}

	stale := *o
	stale.Version-- // eskirgan nusxa
	ver := stale.Version
	err := repo.SaveWithEvents(ctx, &stale, ev())
	if !errors.Is(err, orders.ErrConflict) {
		t.Fatalf("ErrConflict kutilgan, keldi: %v", err)
	}
	if stale.Version != ver {
		t.Fatalf("xatoda versiya tiklanmadi: %d -> %d", ver, stale.Version)
	}
	if count() != 1 {
		t.Fatalf("ziddiyatda hodisa yozilmasligi kerak: %d", count())
	}
	_, _ = pool.Exec(ctx, `DELETE FROM outbox.events WHERE key = $1`, o.ID)
}
