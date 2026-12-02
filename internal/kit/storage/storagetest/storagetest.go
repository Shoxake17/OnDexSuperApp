// Package storagetest — modul store testlari uchun haqiqiy Postgres.
//
// MM-1.2: domen implementatsiyalari internal/storage dan modullarga
// (modules/<m>/<m>store) ko'chgach, ularning testlari bitta umumiy
// yordamchidan foydalanadi. Faqat testlar import qiladi.
package storagetest

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/kit/storage"
)

// Pool — TEST_DATABASE_URL dagi baza, migratsiyalar qo'llangan. CI'da baza
// bo'lmasa test YIQILADI (jim o'tkazib yuborish taqiqlangan, bug.md 102-band).
func Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("CI'da TEST_DATABASE_URL BO'LISHI SHART")
		}
		t.Skip("TEST_DATABASE_URL berilmagan — Postgres testi o'tkazib yuborildi")
	}
	ctx := context.Background()
	// Ilova bilan bir xil ulanish (MM-2.1 search_path) - testlar prod yo'lini sinaydi.
	pool, err := storage.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("pgxpool: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return pool
}
