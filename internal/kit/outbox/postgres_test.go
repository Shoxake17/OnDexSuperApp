package outbox_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"chustapp/internal/kit/outbox"
	"chustapp/internal/kit/storage"
)

// Postgres: tranzaksiya rollback bo'lsa hodisa ham yo'q; kalit tartibi;
// lease; done/dead; purge.
func TestPgStore(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("CI'da TEST_DATABASE_URL BO'LISHI SHART")
		}
		t.Skip("TEST_DATABASE_URL berilmagan")
	}
	ctx := context.Background()
	pool, err := storage.NewPool(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := outbox.NewPgStore(pool)
	key := fmt.Sprintf("it-%d", time.Now().UnixNano())
	ev := func(i int) outbox.Event {
		e, err := outbox.New("it.topic", key, i)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}

	// rollback -> hodisa yo'q
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := outbox.Insert(ctx, tx, ev(0)); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback(ctx)

	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	e1, e2 := ev(1), ev(2)
	if err := outbox.Insert(ctx, tx, e1, e2); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	claimKey := func() []outbox.Delivery {
		got, err := st.Claim(ctx, 1000, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		var mine []outbox.Delivery
		for _, d := range got {
			if d.Key == key {
				mine = append(mine, d)
			} else {
				// boshqa testlarning hodisasi: qaytarib qo'yamiz
				_ = st.Retry(ctx, d.ID, time.Now(), "", false)
			}
		}
		return mine
	}

	got := claimKey()
	if len(got) != 1 || got[0].ID != e1.ID || got[0].Attempt != 1 {
		t.Fatalf("faqat birinchi hodisa olinishi kerak: %+v", got)
	}
	if again := claimKey(); len(again) != 0 {
		t.Fatalf("lease ichida va tartib bo'yicha hech narsa olinmasligi kerak: %+v", again)
	}
	if err := st.Done(ctx, e1.ID); err != nil {
		t.Fatal(err)
	}
	got = claimKey()
	if len(got) != 1 || got[0].ID != e2.ID {
		t.Fatalf("ikkinchi hodisa endi olinishi kerak: %+v", got)
	}
	if err := st.Retry(ctx, e2.ID, time.Now(), "doim", true); err != nil {
		t.Fatal(err)
	}
	if again := claimKey(); len(again) != 0 {
		t.Fatalf("dead hodisa olinmasligi kerak: %+v", again)
	}
	s, err := st.Stats(ctx)
	if err != nil || s.Dead < 1 {
		t.Fatalf("stats %+v %v", s, err)
	}
	if n, err := st.Purge(ctx, time.Now().Add(time.Minute)); err != nil || n < 1 {
		t.Fatalf("purge %d %v", n, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM outbox.events WHERE key = $1`, key); err != nil {
		t.Fatal(err)
	}
}
