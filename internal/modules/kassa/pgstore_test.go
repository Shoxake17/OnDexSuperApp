package kassa_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/kit/storage"
	"chustapp/internal/modules/kassa"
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

// Haqiqiy bazada: ulanish (business_id, oxirgi natija), ro'yxat, taom
// xaritasi va rasm nusxasi holati (0090 + 0091 migratsiyalari).
func TestPGStoreRoundTrip(t *testing.T) {
	pool := pgPool(t)
	ctx := context.Background()
	st := kassa.NewPGStore(pool)
	rid := fmt.Sprintf("r-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM kassa.product_map WHERE restaurant_id = $1`, rid)
		_, _ = pool.Exec(ctx, `DELETE FROM kassa.connection WHERE restaurant_id = $1`, rid)
		_, _ = pool.Exec(ctx, `DELETE FROM kassa.order_push WHERE restaurant_id = $1`, rid)
	})

	now := time.Now().UTC().Truncate(time.Second)
	c := kassa.Connection{RestaurantID: rid, BusinessID: "biz1", Provider: kassa.ProviderPoster, Account: "1",
		TokenEnc: "enc", TokenMasked: "••••abcd", SpotID: "1", SpotName: "Markaz", CreatedAt: now, UpdatedAt: now}
	if err := st.SaveConnection(ctx, c); err != nil {
		t.Fatal(err)
	}
	c.LastSyncAt = now
	c.LastSync = kassa.SyncResult{Created: 2, ImageErrors: 1}
	if err := st.SaveConnection(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetConnection(ctx, rid, kassa.ProviderPoster)
	if err != nil {
		t.Fatal(err)
	}
	if got.BusinessID != "biz1" || got.LastSync.Created != 2 || got.LastSync.ImageErrors != 1 || !got.LastSyncAt.Equal(now) {
		t.Fatalf("ulanish: %+v", got)
	}
	all, err := st.Connections(ctx, kassa.ProviderPoster)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range all {
		found = found || x.RestaurantID == rid
	}
	if !found {
		t.Fatal("Connections ro'yxatida yo'q")
	}

	if err := st.SaveProductMap(ctx, rid, kassa.ProviderPoster, "101", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePhoto(ctx, rid, kassa.ProviderPoster, "101", kassa.Photo{Src: "https://joinposter.com/upload/a.png", URL: "https://cdn/x.webp"}); err != nil {
		t.Fatal(err)
	}
	ph, err := st.Photos(ctx, rid, kassa.ProviderPoster)
	if err != nil {
		t.Fatal(err)
	}
	if ph["101"].URL != "https://cdn/x.webp" {
		t.Fatalf("rasm holati: %+v", ph)
	}
	m, err := st.ProductMap(ctx, rid, kassa.ProviderPoster)
	if err != nil || m["101"] != "p1" {
		t.Fatalf("xarita: %v %v", m, err)
	}

	// 0092: orders_from bir marta yoziladi - eski nusxa bilan saqlash uni o'chirmaydi.
	c.OrdersFrom = now
	if err := st.SaveConnection(ctx, c); err != nil {
		t.Fatal(err)
	}
	c.OrdersFrom = time.Time{}
	if err := st.SaveConnection(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetConnection(ctx, rid, kassa.ProviderPoster); !got.OrdersFrom.Equal(now) {
		t.Fatalf("orders_from: %v", got.OrdersFrom)
	}

	oid := "o-" + rid
	op := kassa.OrderPush{RestaurantID: rid, Provider: kassa.ProviderPoster, OrderID: oid, OrderNumber: "1",
		State: kassa.PushSending, PosterStatus: -1, CreatedAt: now, UpdatedAt: now}
	if ok, err := st.ClaimOrderPush(ctx, op); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if ok, _ := st.ClaimOrderPush(ctx, op); ok {
		t.Fatal("ikkinchi claim o'tdi")
	}
	op.State, op.ExternalID, op.PosterStatus, op.Attempts, op.Warning = kassa.PushSent, "55", 0, 1, "ogoh"
	op.TransactionID, op.PosterStage, op.CheckStatus, op.PushedStage = "777", 20, 1, 40
	op.NextAttemptAt = now.Add(time.Minute)
	if err := st.SaveOrderPush(ctx, op); err != nil {
		t.Fatal(err)
	}
	gp, err := st.GetOrderPush(ctx, kassa.ProviderPoster, oid)
	if err != nil || gp.ExternalID != "55" || gp.Warning != "ogoh" || !gp.NextAttemptAt.Equal(now.Add(time.Minute)) ||
		gp.TransactionID != "777" || gp.PosterStage != 20 || gp.CheckStatus != 1 || gp.PushedStage != 40 || gp.Done {
		t.Fatalf("push: %+v %v", gp, err)
	}
	open, err := st.OpenOrderPushes(ctx, rid, kassa.ProviderPoster, now.Add(-time.Hour))
	if err != nil || len(open) != 1 {
		t.Fatalf("ochiq: %v %v", open, err)
	}
	gp.Done = true
	if err := st.SaveOrderPush(ctx, *gp); err != nil {
		t.Fatal(err)
	}
	if open, _ := st.OpenOrderPushes(ctx, rid, kassa.ProviderPoster, now.Add(-time.Hour)); len(open) != 0 {
		t.Fatalf("tugagan yuborish ochiq ro'yxatda: %v", open)
	}
	list, err := st.OrderPushes(ctx, rid, kassa.ProviderPoster, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("ro'yxat: %v %v", list, err)
	}
	if _, err := st.GetOrderPush(ctx, kassa.ProviderPoster, "yo'q"); err != kassa.ErrNotFound {
		t.Fatalf("yo'q: %v", err)
	}
}
