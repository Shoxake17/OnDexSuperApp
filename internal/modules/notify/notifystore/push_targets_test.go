package notifystore

import (
	"context"
	"sort"
	"testing"
	"time"

	"chustapp/internal/kit/storage/storagetest"
	"chustapp/internal/modules/notify"
)

// pushTargetStore — Pg va Memory do'konlari uchun umumiy shart.
type pushTargetStore interface {
	SaveToken(ctx context.Context, userID, token, platform string) error
	TokensFor(ctx context.Context, userID string) ([]string, error)
}

// runFIDReplacesLegacy — ONDEXECOSY-566: FID saqlanganda shu
// foydalanuvchining SHU platformadagi eski FCM tokenlari o'chadi (aks
// holda yangilangan telefon har xabarni IKKI marta olardi), boshqa
// platforma va boshqa foydalanuvchiga tegilmaydi.
func runFIDReplacesLegacy(t *testing.T, s pushTargetStore, u1, u2 string) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SaveToken(ctx, u1, "legacy-android", "android"))
	must(s.SaveToken(ctx, u1, "legacy-ios", "ios"))
	must(s.SaveToken(ctx, u2, "other-user-android", "android"))

	// Platforma katta-kichik harfi farq qilmaydi (ofitsiant "android",
	// iOS'da "iOS" yuboradi).
	fid := notify.FIDTarget("cAbCdEfGhIjKlMnOpQrStU")
	must(s.SaveToken(ctx, u1, fid, "Android"))

	got, err := s.TokensFor(ctx, u1)
	must(err)
	sort.Strings(got)
	want := []string{fid, "legacy-ios"}
	sort.Strings(want)
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("u1 manzillari: %v, kutilgan %v", got, want)
	}
	other, err := s.TokensFor(ctx, u2)
	must(err)
	if len(other) != 1 || other[0] != "other-user-android" {
		t.Fatalf("boshqa foydalanuvchiga tegildi: %v", other)
	}

	// Eski tokenni qayta yozish FID'ni o'chirmaydi (eski versiyadagi
	// ikkinchi telefon o'zini tiklaydi).
	must(s.SaveToken(ctx, u1, "legacy-android-2", "android"))
	got, err = s.TokensFor(ctx, u1)
	must(err)
	if len(got) != 3 {
		t.Fatalf("eski token yozilganda FID saqlanib qolishi kerak: %v", got)
	}
}

func TestMemoryTokenStoreFIDReplacesLegacy(t *testing.T) {
	runFIDReplacesLegacy(t, NewMemoryTokenStore(), "u1", "u2")
}

func TestPgTokenStoreFIDReplacesLegacyAndPrune(t *testing.T) {
	pool := storagetest.Pool(t)
	ctx := context.Background()
	const u1, u2 = "pushfid_user_1", "pushfid_user_2"
	cleanup := func() { _, _ = pool.Exec(ctx, `DELETE FROM users WHERE id IN ($1,$2)`, u1, u2) }
	cleanup()
	t.Cleanup(cleanup)
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, phone, role) VALUES
		($1, '+998987650566', 'customer'), ($2, '+998987650567', 'customer')`, u1, u2); err != nil {
		t.Fatal(err)
	}
	s := NewPgTokenStore(pool)
	runFIDReplacesLegacy(t, s, u1, u2)

	// PruneStale: faqat `olderThan` dan eski yozuvlar o'chadi.
	if _, err := pool.Exec(ctx,
		`UPDATE device_tokens SET updated_at = now() - interval '90 days' WHERE token = 'legacy-ios'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PruneStale(ctx, 60*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	got, err := s.TokensFor(ctx, u1)
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range got {
		if tok == "legacy-ios" {
			t.Fatal("90 kunlik yozuv tozalanmadi")
		}
	}
	if len(got) != 2 {
		t.Fatalf("yangi yozuvlar o'chib ketdi: %v", got)
	}
}
