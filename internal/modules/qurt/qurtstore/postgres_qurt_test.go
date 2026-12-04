package qurtstore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"chustapp/internal/kit/storage/storagetest"
	"chustapp/internal/modules/qurt"
	"chustapp/internal/modules/qurt/qurtorders"
)

func uniq(p string) string { return fmt.Sprintf("%s-%d", p, time.Now().UnixNano()) }

func TestPgQurtProducts(t *testing.T) {
	pool := storagetest.Pool(t)
	n := 0
	repo := NewPgQurtRepo(pool, func() string { n++; return uniq(fmt.Sprintf("qp%d", n)) })
	ctx := context.Background()
	store := uniq("store")

	// Yangi: POS qoldiq yubormadi -> 0.
	p, err := repo.Upsert(ctx, &qurt.Product{StoreID: store, ExternalID: "4780001", Name: "Qurt 50% sho'r_",
		Category: "Qurt", PriceTiyin: 500000, Available: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == "" || p.Stock != 0 || p.Reserved != 0 {
		t.Fatalf("yangi mahsulot: %+v", p)
	}
	// Qoldiq yuborildi.
	p, _ = repo.Upsert(ctx, &qurt.Product{StoreID: store, ExternalID: "4780001", Name: "Qurt 50% sho'r_",
		Category: "Qurt", Available: true, Stock: 10, StockSet: true})
	if p.Stock != 10 {
		t.Fatalf("qoldiq yozilmadi: %d", p.Stock)
	}
	id := p.ID
	if err := repo.Reserve(ctx, []qurt.Reservation{{ProductID: id, Qty: 4}}); err != nil {
		t.Fatal(err)
	}
	// POS qoldiqsiz qayta yuboradi: qoldiq va band SAQLANADI, ID o'zgarmaydi.
	p, _ = repo.Upsert(ctx, &qurt.Product{StoreID: store, ExternalID: "4780001", Name: "Yangi nom", Available: true})
	if p.ID != id || p.Stock != 10 || p.Reserved != 4 || p.StockLeft != 6 || p.Name != "Yangi nom" {
		t.Fatalf("qayta yuborishda qoldiq/band buzildi: %+v", p)
	}

	// Hammasi yoki hech biri: ikkinchisi yetmasa birinchisi ham band qilinmaydi.
	p2, _ := repo.Upsert(ctx, &qurt.Product{StoreID: store, ExternalID: "4780002", Name: "Suzma", Category: "Sut",
		Available: true, Stock: 1, StockSet: true})
	err = repo.Reserve(ctx, []qurt.Reservation{{ProductID: id, Qty: 2}, {ProductID: p2.ID, Qty: 5}})
	if !errors.Is(err, qurt.ErrInsufficientStock) {
		t.Fatalf("ErrInsufficientStock kutilgan: %v", err)
	}
	got, _ := repo.GetMany(ctx, []string{id})
	if got[0].Reserved != 4 {
		t.Fatalf("muvaffaqiyatsiz band qilish qisman qoldi: %d", got[0].Reserved)
	}

	// Oxirgi donani ikki mijoz birga ololmaydi.
	var wg sync.WaitGroup
	var ok, fail int
	var mu sync.Mutex
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := repo.Reserve(ctx, []qurt.Reservation{{ProductID: p2.ID, Qty: 1}})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
			} else {
				fail++
			}
		}()
	}
	wg.Wait()
	if ok != 1 || fail != 4 {
		t.Fatalf("oxirgi dona: %d muvaffaqiyatli, %d rad (1/4 kutilgan)", ok, fail)
	}

	// Release 0 dan pastga tushmaydi.
	if err := repo.Release(ctx, []qurt.Reservation{{ProductID: id, Qty: 100}}); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.GetMany(ctx, []string{id})
	if got[0].Reserved != 0 {
		t.Fatalf("band manfiy yoki qoldi: %d", got[0].Reserved)
	}

	// Qidiruv: foydalanuvchi matnidagi % va _ naqsh emas, oddiy belgi.
	list, err := repo.List(ctx, qurt.Filter{StoreIDs: []string{store}, Query: "50%"})
	if err != nil || len(list) != 0 {
		t.Fatalf("'50%%' faqat shu matnni qidirishi kerak (nom o'zgargan): %d %v", len(list), err)
	}
	if list, _ := repo.List(ctx, qurt.Filter{StoreIDs: []string{store}, Query: "suz"}); len(list) != 1 {
		t.Fatalf("registrga sezgir emas qidiruv: %d", len(list))
	}
	if cats, _ := repo.Categories(ctx, []string{store}); len(cats) != 1 || cats[0] != "Sut" {
		t.Fatalf("kategoriyalar: %v", cats)
	}
	if err := repo.DeleteByStore(ctx, store); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.GetMany(ctx, []string{id, p2.ID}); len(got) != 0 {
		t.Fatalf("do'kon mahsulotlari qoldi: %d", len(got))
	}
}

func TestPgQurtOrders(t *testing.T) {
	repo := NewPgQurtOrderRepo(storagetest.Pool(t))
	ctx := context.Background()
	cust, store := uniq("cust"), uniq("store")
	now := time.Now().UTC().Truncate(time.Microsecond)
	mk := func(id string) *qurtorders.Order {
		return &qurtorders.Order{ID: id, Number: "Q-1", GroupID: "g1", CustomerID: cust, StoreID: store,
			Items:  []qurtorders.Item{{ProductID: "p1", Name: "Qurt", Qty: 2, PriceTiyin: 500000, ExternalID: "4780001"}},
			Status: qurtorders.Status("new"), DeliveryDate: "2026-12-10", IdempotencyKey: "k1",
			Address:   qurtorders.Address{Text: "Chust", Lat: 41, Lng: 71},
			History:   []qurtorders.StatusChange{{To: "new", By: "customer", At: now}},
			CreatedAt: now, UpdatedAt: now, Version: 1}
	}
	a, b := mk(uniq("qo")), mk(uniq("qo"))
	if err := repo.CreateMany(ctx, []*qurtorders.Order{a, b}); err != nil {
		t.Fatal(err)
	}
	// Ikkinchi marta - ID takrori: hech biri yozilmaydi (tranzaksiya).
	c := mk(uniq("qo"))
	if err := repo.CreateMany(ctx, []*qurtorders.Order{c, a}); err == nil {
		t.Fatal("takroriy ID xato berishi kerak edi")
	}
	if _, err := repo.Get(ctx, c.ID); !errors.Is(err, qurtorders.ErrNotFound) {
		t.Fatal("yarim yozilgan buyurtma qoldi")
	}

	got, err := repo.Get(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Items[0].ExternalID != "4780001" || got.Address.Text != "Chust" || len(got.History) != 1 ||
		!got.CreatedAt.Equal(now) {
		t.Fatalf("buyurtma noto'g'ri qaytdi: %+v", got)
	}
	if l, _ := repo.List(ctx, qurtorders.Filter{StoreID: store, Statuses: []qurtorders.Status{"new"}}); len(l) != 2 {
		t.Fatalf("ro'yxat: %d", len(l))
	}
	if l, _ := repo.ByIdempotency(ctx, cust, "k1"); len(l) != 2 {
		t.Fatalf("idempotency: %d", len(l))
	}

	// Optimistik qulf: to'g'ri versiya o'tadi, eskisi ErrConflict.
	got.Status, got.Version = "confirmed", got.Version+1
	if err := repo.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	stale := *got
	if err := repo.Update(ctx, &stale); !errors.Is(err, qurtorders.ErrConflict) {
		t.Fatalf("ErrConflict kutilgan: %v", err)
	}
	ghost := mk(uniq("yoq"))
	ghost.Version = 2
	if err := repo.Update(ctx, ghost); !errors.Is(err, qurtorders.ErrNotFound) {
		t.Fatalf("ErrNotFound kutilgan: %v", err)
	}
}
