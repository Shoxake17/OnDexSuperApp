package flow

import (
	"context"
	"os"
	"testing"
	"time"

	"chustapp/internal/kit/storage"
)

// ONDEXECOSY-662: qurilma holati haqiqiy bazada (0095) — xotira ombori bilan
// bir xil natija: ishlayapti / kutilmoqda / yiqildi, yangi reliz yiqilishni
// tozalaydi, oyna tashqarisidagi qurilma hisobsiz.
func TestPGDeviceStats(t *testing.T) {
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
	const app, r1, r2 = "devtest-app", "devtest-r1", "devtest-r2"
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM flow.devices WHERE app_id = $1`, app)
		_, _ = pool.Exec(ctx, `DELETE FROM flow.releases WHERE app_id = $1`, app)
		_, _ = pool.Exec(ctx, `DELETE FROM flow.apps WHERE id = $1`, app)
	}
	clean()
	t.Cleanup(clean)
	s := NewPGStore(pool)
	if err := s.CreateApp(ctx, &App{ID: app, Name: app, Platform: PlatformAndroid, PublicKey: "k", KeyID: "k",
		CreatedAt: time.Now(), CreatedBy: "t"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{r1, r2} {
		if _, err := pool.Exec(ctx, `INSERT INTO flow.releases (id, app_id, version, platform) VALUES ($1,$2,$1,'android')`, id, app); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	touch := func(dev, rel string, patch, offered int, at time.Time) {
		t.Helper()
		if err := s.TouchDevice(ctx, Device{AppID: app, ID: dev, ReleaseID: rel, Arch: "aarch64", Patch: patch, Offered: offered, SeenAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	touch("old", r1, 0, 2, now.Add(-40*24*time.Hour))
	touch("a", r1, 0, 2, now)
	touch("b", r1, 0, 2, now.Add(-30*time.Hour))
	touch("c", r1, 0, 2, now)
	if err := s.MarkDevice(ctx, app, "b", 2, true, now.Add(-29*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDevice(ctx, app, "c", 2, false, now); err != nil {
		t.Fatal(err)
	}
	st, err := s.DeviceStats(ctx, r1, now.Add(-DeviceWindow), now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if p := st.Patches[2]; st.Total != 3 || st.Active24h != 2 || p.Running != 1 || p.Pending != 1 || p.Failed != 1 ||
		st.OnRelease != 2 || st.LastSeen == nil || !st.LastSeen.Equal(now) {
		t.Fatalf("holat: %+v %+v", st, st.Patches[2])
	}
	// c yangi relizga o'tdi — eski yiqilish unda hisoblanmaydi.
	touch("c", r2, 0, 0, now)
	st, _ = s.DeviceStats(ctx, r2, now.Add(-DeviceWindow), now.Add(-24*time.Hour))
	if st.Total != 1 || len(st.Patches) != 0 {
		t.Fatalf("yangi reliz: %+v", st)
	}
}
