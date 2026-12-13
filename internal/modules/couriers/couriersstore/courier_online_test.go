package couriersstore

import (
	"context"
	"os"
	"testing"

	"chustapp/internal/kit/storage"
	"chustapp/internal/modules/couriers"
)

// ONDEXECOSY-659: "liniyada" (Available) va "band" (Busy) alohida. Buyurtma
// olish kuryerni liniyadan chiqarmaydi; bo'shatish liniya holatini
// o'zgartirmaydi; taklif faqat liniyada VA bo'sh kuryerga.
func runOnlineBusySuite(t *testing.T, repo couriers.Repository, id string) {
	t.Helper()
	ctx := context.Background()
	inPool := func() bool {
		list, err := repo.ListAvailable(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range list {
			if c.ID == id {
				return true
			}
		}
		return false
	}
	get := func() *couriers.Courier {
		c, err := repo.GetByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	if err := repo.SetAvailable(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if !inPool() {
		t.Fatal("liniyadagi bo'sh kuryer havuzda yo'q")
	}
	if ok, err := repo.ClaimIfAvailable(ctx, id); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if c := get(); !c.Available || !c.Busy {
		t.Fatalf("buyurtma olgan kuryer liniyada qolishi kerak: %+v", c)
	}
	if inPool() {
		t.Fatal("band kuryer havuzda")
	}
	if ok, _ := repo.ClaimIfAvailable(ctx, id); ok {
		t.Fatal("band kuryer ikkinchi marta band qilindi")
	}
	if err := repo.Release(ctx, id); err != nil {
		t.Fatal(err)
	}
	if c := get(); !c.Available || c.Busy || !inPool() {
		t.Fatalf("bo'shagan kuryer liniyada va havuzda bo'lishi kerak: %+v", c)
	}

	// Kuryer o'zi oflayn bo'ldi -> bo'shatish uni liniyaga qaytarmaydi.
	if ok, _ := repo.ClaimIfAvailable(ctx, id); !ok {
		t.Fatal("claim")
	}
	if err := repo.SetAvailable(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if err := repo.Release(ctx, id); err != nil {
		t.Fatal(err)
	}
	if c := get(); c.Available || c.Busy || inPool() {
		t.Fatalf("oflayn kuryer bo'shatilgach ham oflayn qolishi kerak: %+v", c)
	}
}

func TestOnlineBusyMemory(t *testing.T) {
	repo := NewMemoryCourierRepo()
	if err := repo.Create(context.Background(), &couriers.Courier{ID: "k1", Name: "K", Approved: true}); err != nil {
		t.Fatal(err)
	}
	runOnlineBusySuite(t, repo, "k1")
}

func TestOnlineBusyPostgres(t *testing.T) {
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
	defer pool.Close()
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	const id = "onlinetest_k1"
	_, _ = pool.Exec(ctx, `DELETE FROM couriers WHERE id = $1`, id)
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM couriers WHERE id = $1`, id) })
	repo := NewPgCourierRepo(pool)
	if err := repo.Create(ctx, &couriers.Courier{ID: id, Name: "K", Approved: true}); err != nil {
		t.Fatal(err)
	}
	runOnlineBusySuite(t, repo, id)
}
