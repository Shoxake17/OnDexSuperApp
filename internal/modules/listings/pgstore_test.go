package listings_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/kit/storage"
	"chustapp/internal/modules/listings"
)

func pgPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("CI'da TEST_DATABASE_URL BO'LISHI SHART")
		}
		t.Skip("TEST_DATABASE_URL berilmagan - Postgres testi o'tkazib yuborildi")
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

// Haqiqiy bazada: saqlash/o'qish, optimistik qulf, CHECK, tarix, muddat.
func TestPGStoreListing(t *testing.T) {
	pool := pgPool(t)
	ctx := context.Background()
	st := listings.NewPGStore(pool)
	now := time.Now().UTC().Truncate(time.Microsecond)
	id := fmt.Sprintf("ls_t%d", now.UnixNano())
	author := "u_" + id
	lat, lng, smin := 40.99, 71.23, int64(3_000_000)
	l := listings.Listing{ID: id, Category: listings.CatJobVacancy, AuthorID: author, Title: "Oshpaz kerak",
		City: "Chust", Lat: &lat, Lng: &lng, SalaryMin: &smin, Attrs: json.RawMessage(`{"employment":"full"}`),
		Status: listings.StatusPending, CreatedAt: now, UpdatedAt: now}
	if err := st.Insert(ctx, l); err != nil {
		t.Fatal(err)
	}
	if err := st.Insert(ctx, l); !errors.Is(err, listings.ErrConflict) {
		t.Fatalf("takror ID: %v", err)
	}
	got, err := st.Get(ctx, id)
	if err != nil || got.Title != l.Title || *got.Lat != lat || *got.SalaryMin != smin || !got.UpdatedAt.Equal(now) {
		t.Fatalf("%v %+v", err, got)
	}
	var attrs map[string]string
	if json.Unmarshal(got.Attrs, &attrs) != nil || attrs["employment"] != "full" {
		t.Fatal(string(got.Attrs))
	}

	// Optimistik qulf.
	got.Title, got.UpdatedAt = "Bosh oshpaz kerak", now.Add(time.Second)
	if err := st.Update(ctx, *got, now); err != nil {
		t.Fatal(err)
	}
	if err := st.Update(ctx, *got, now); !errors.Is(err, listings.ErrConflict) {
		t.Fatalf("eski versiya: %v", err)
	}
	if err := st.Update(ctx, listings.Listing{ID: "yoq", Title: "abc", City: "Chust", Status: listings.StatusDraft, Attrs: json.RawMessage(`{}`)}, now); !errors.Is(err, listings.ErrNotFound) {
		t.Fatalf("yo'q e'lon: %v", err)
	}

	// Baza CHECK'lari (Go validatsiyasidan o'tib ketgan taqdirda ham).
	bad := l
	bad.ID, bad.Title = id+"b", "ab"
	if err := st.Insert(ctx, bad); !errors.Is(err, listings.ErrInvalid) {
		t.Fatalf("qisqa sarlavha: %v", err)
	}
	bad.Title, bad.Status = "Yaxshi sarlavha", "deleted"
	if err := st.Insert(ctx, bad); !errors.Is(err, listings.ErrInvalid) {
		t.Fatalf("noma'lum holat: %v", err)
	}

	if err := st.AddModeration(ctx, listings.ModerationEntry{ListingID: id, Actor: "adm", Action: "approve", At: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddModeration(ctx, listings.ModerationEntry{ListingID: id, Actor: "adm", Action: "drop", At: now}); !errors.Is(err, listings.ErrInvalid) {
		t.Fatalf("noma'lum amal: %v", err)
	}
	if err := st.AddModeration(ctx, listings.ModerationEntry{ListingID: "yoq", Actor: "adm", Action: "approve", At: now}); !errors.Is(err, listings.ErrNotFound) {
		t.Fatalf("yo'q e'lon tarixi: %v", err)
	}

	mine, err := st.ListByAuthor(ctx, author, 10)
	if err != nil || len(mine) != 1 {
		t.Fatal(err, mine)
	}
	if n, err := st.CountByAuthorSince(ctx, author, now.Add(-time.Minute)); err != nil || n != 1 {
		t.Fatal(n, err)
	}

	// Muddati o'tgan published.
	got, _ = st.Get(ctx, id)
	past := now.Add(-time.Hour)
	prev := got.UpdatedAt
	got.Status, got.PublishedAt, got.ExpiresAt, got.UpdatedAt = listings.StatusPublished, &past, &past, now.Add(2*time.Second)
	if err := st.Update(ctx, *got, prev); err != nil {
		t.Fatal(err)
	}
	exp, err := st.ListExpired(ctx, now, 1000)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range exp {
		found = found || e.ID == id
	}
	if !found {
		t.Fatal("muddati o'tgan e'lon topilmadi")
	}
}
