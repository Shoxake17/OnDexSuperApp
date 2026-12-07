package flags_test

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/kit/storage"
	"chustapp/internal/modules/flags"
)

func pgPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("CI'da TEST_DATABASE_URL BO'LISHI SHART")
		}
		t.Skip("TEST_DATABASE_URL berilmagan — Postgres testi o'tkazib yuborildi")
	}
	ctx := context.Background()
	pool, err := storage.NewPool(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return pool
}

// Haqiqiy bazada: saqlash, o'chirish, audit (oldin/keyin), CHECK cheklovlari.
func TestPGStoreRoundTripAndAudit(t *testing.T) {
	pool := pgPool(t)
	ctx := context.Background()
	key := fmt.Sprintf("e2e.pg%d", time.Now().UnixNano()%1_000_000)
	s := flags.New(flags.NewPGStore(pool))

	if _, err := s.Set(ctx, flags.Flag{Key: key, Enabled: true, RolloutPercent: 100,
		AllowBusinesses: []string{"b1"}, Public: true}, "admin-1", "pg: yoqish"); err != nil {
		t.Fatal(err)
	}
	if !s.Enabled(ctx, key, flags.Subject{UserID: "u"}) {
		t.Fatal("yoqiq bo'lishi kerak")
	}
	if _, err := s.Set(ctx, flags.Flag{Key: key, Enabled: false}, "admin-1", "pg: o'chirish"); err != nil {
		t.Fatal(err)
	}
	if s.Enabled(ctx, key, flags.Subject{BusinessID: "b1"}) {
		t.Fatal("o'chirish darhol va to'liq bo'lishi kerak")
	}
	log, err := s.Audit(ctx, key, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0].Before == nil || !log[0].Before.Enabled || log[0].After.Enabled ||
		log[0].Reason != "pg: o'chirish" || log[1].Before != nil {
		t.Fatalf("audit noto'g'ri: %+v", log)
	}

	// Baza CHECK: Go tekshiruvini chetlab o'tgan yozuv ham rad etiladi.
	if _, err := pool.Exec(ctx, `INSERT INTO flags.flag (key, rollout_percent) VALUES ('BAD KEY', 5)`); err == nil {
		t.Fatal("noto'g'ri kalit bazada rad etilishi kerak")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO flags.flag (key, rollout_percent) VALUES ($1, 101)`, key+"x"); err == nil {
		t.Fatal("101% bazada rad etilishi kerak")
	}
}

// Parallel o'zgarishlar: har biri audit'da, yo'qolgan yozuv yo'q.
func TestPGStoreConcurrentSetsAllAudited(t *testing.T) {
	pool := pgPool(t)
	ctx := context.Background()
	key := fmt.Sprintf("e2e.conc%d", time.Now().UnixNano()%1_000_000)
	st := flags.NewPGStore(pool)
	const n = 20
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			f := flags.Flag{Key: key, Enabled: i%2 == 0, RolloutPercent: i, UpdatedAt: time.Now(), UpdatedBy: "a",
				AllowBusinesses: []string{}, DenyBusinesses: []string{}, AllowUsers: []string{}}
			if _, err := st.Upsert(ctx, f, "a", "parallel"); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	log, err := st.Audit(ctx, key, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != n {
		t.Fatalf("audit %d ta, kutilgan %d", len(log), n)
	}
	withoutBefore := 0
	for _, e := range log {
		if e.Before == nil {
			withoutBefore++
		}
	}
	if withoutBefore != 1 {
		t.Fatalf("faqat birinchi yozuvda 'oldin' bo'sh bo'lishi kerak, %d ta", withoutBefore)
	}
}
