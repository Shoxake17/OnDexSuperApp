package flags

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func newSvc(t *testing.T) (*Service, *MemStore, *time.Time) {
	t.Helper()
	st := NewMemStore()
	s := New(st)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	return s, st, &now
}

func set(t *testing.T, s *Service, f Flag) {
	t.Helper()
	if _, err := s.Set(context.Background(), f, "admin-1", "sinov"); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownFlagIsOff(t *testing.T) {
	s, _, _ := newSvc(t)
	if s.Enabled(context.Background(), "yoq", Subject{UserID: "u"}) {
		t.Fatal("noma'lum flag o'chiq bo'lishi kerak")
	}
}

func TestDecide(t *testing.T) {
	base := Flag{Key: "club.booking", Enabled: true}
	cases := []struct {
		name string
		mod  func(*Flag)
		subj Subject
		want bool
	}{
		{"o'chiq — hamma uchun", func(f *Flag) { f.Enabled = false; f.RolloutPercent = 100 }, Subject{UserID: "u"}, false},
		{"o'chiq — ruxsat ro'yxatidagi ham", func(f *Flag) { f.Enabled = false; f.AllowBusinesses = []string{"b1"} }, Subject{BusinessID: "b1"}, false},
		{"yoqiq, 0% — hech kim", func(f *Flag) {}, Subject{UserID: "u"}, false},
		{"yoqiq, 100%", func(f *Flag) { f.RolloutPercent = 100 }, Subject{UserID: "u"}, true},
		{"100% mehmon", func(f *Flag) { f.RolloutPercent = 100 }, Subject{}, true},
		{"50% mehmon — yo'q", func(f *Flag) { f.RolloutPercent = 50 }, Subject{}, false},
		{"ruxsat biznes", func(f *Flag) { f.AllowBusinesses = []string{"b1"} }, Subject{BusinessID: "b1"}, true},
		{"ruxsat foydalanuvchi", func(f *Flag) { f.AllowUsers = []string{"u1"} }, Subject{UserID: "u1"}, true},
		{"taqiq ruxsatdan ustun", func(f *Flag) {
			f.RolloutPercent = 100
			f.AllowBusinesses = []string{"b1"}
			f.DenyBusinesses = []string{"b1"}
		}, Subject{BusinessID: "b1"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := base
			c.mod(&f)
			if got := decide(&f, c.subj); got != c.want {
				t.Fatalf("decide = %v, kutilgan %v", got, c.want)
			}
		})
	}
}

// Foiz oshganda avval yoqilganlar yoqiq qoladi, taqsimot taxminan to'g'ri.
func TestRolloutStableAndMonotonic(t *testing.T) {
	f := Flag{Key: "x.y", Enabled: true}
	on := func(p int) map[string]bool {
		f.RolloutPercent = p
		m := map[string]bool{}
		for i := 0; i < 2000; i++ {
			id := fmt.Sprintf("u%d", i)
			if decide(&f, Subject{UserID: id}) {
				m[id] = true
			}
		}
		return m
	}
	a, b := on(10), on(30)
	for id := range a {
		if !b[id] {
			t.Fatalf("%s 10%% da yoqiq edi, 30%% da o'chdi", id)
		}
	}
	if n := len(b); n < 450 || n > 750 {
		t.Fatalf("30%% da %d/2000 — taqsimot noto'g'ri", n)
	}
}

func TestKillSwitchAppliesImmediatelyOnSameInstance(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	set(t, s, Flag{Key: "club.booking", Enabled: true, RolloutPercent: 100})
	if !s.Enabled(ctx, "club.booking", Subject{UserID: "u"}) {
		t.Fatal("yoqiq bo'lishi kerak")
	}
	set(t, s, Flag{Key: "club.booking", Enabled: false, RolloutPercent: 100})
	if s.Enabled(ctx, "club.booking", Subject{UserID: "u"}) {
		t.Fatal("o'chirish darhol qo'llanishi kerak")
	}
}

func TestOtherInstanceSeesChangeAfterTTL(t *testing.T) {
	st := NewMemStore()
	writer, reader := New(st), New(st)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	writer.now, reader.now = clock, clock
	ctx := context.Background()

	if _, err := writer.Set(ctx, Flag{Key: "a.b", Enabled: true, RolloutPercent: 100}, "admin", "s"); err != nil {
		t.Fatal(err)
	}
	if !reader.Enabled(ctx, "a.b", Subject{UserID: "u"}) {
		t.Fatal("reader yoqiq ko'rishi kerak")
	}
	if _, err := writer.Set(ctx, Flag{Key: "a.b", Enabled: false}, "admin", "s"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(cacheTTL + time.Millisecond)
	if reader.Enabled(ctx, "a.b", Subject{UserID: "u"}) {
		t.Fatal("TTL'dan keyin boshqa nusxada ham o'chishi kerak")
	}
}

func TestStoreFailureKeepsLastKnownState(t *testing.T) {
	s, st, now := newSvc(t)
	ctx := context.Background()
	set(t, s, Flag{Key: "a.b", Enabled: true, RolloutPercent: 100})
	st.FailList = errors.New("baza uzildi")
	*now = now.Add(time.Minute)
	if !s.Enabled(ctx, "a.b", Subject{UserID: "u"}) {
		t.Fatal("baza vaqtincha uzilsa oxirgi holat qolishi kerak")
	}
}

func TestColdStartStoreFailureIsOff(t *testing.T) {
	st := NewMemStore()
	st.FailList = errors.New("baza yo'q")
	if New(st).Enabled(context.Background(), "a.b", Subject{UserID: "u"}) {
		t.Fatal("hech qachon yuklanmagan bo'lsa — o'chiq")
	}
}

func TestSetValidation(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	if _, err := s.Set(ctx, Flag{Key: "a.b"}, "admin", "  "); !errors.Is(err, ErrNoReason) {
		t.Fatalf("sababsiz: %v", err)
	}
	for _, f := range []Flag{{Key: "A"}, {Key: "1abc"}, {Key: "a.b", RolloutPercent: 101}, {Key: "a.b", RolloutPercent: -1}} {
		if _, err := s.Set(ctx, f, "admin", "s"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", f, err)
		}
	}
	if _, err := s.Set(ctx, Flag{Key: "a.b"}, "", "s"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("actor'siz: %v", err)
	}
}

func TestAuditRecordsBeforeAndAfter(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	set(t, s, Flag{Key: "a.b", Enabled: true})
	set(t, s, Flag{Key: "a.b", Enabled: false})
	log, err := s.Audit(ctx, "a.b", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0].Before == nil || !log[0].Before.Enabled || log[0].After.Enabled {
		t.Fatalf("audit noto'g'ri: %+v", log)
	}
}

func TestEvaluatePublicHidesServerFlags(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	set(t, s, Flag{Key: "ui.new", Enabled: true, RolloutPercent: 100, Public: true})
	set(t, s, Flag{Key: "srv.secret", Enabled: true, RolloutPercent: 100})
	m := s.EvaluatePublic(ctx, Subject{UserID: "u"})
	if !m["ui.new"] {
		t.Fatal("public flag ko'rinishi kerak")
	}
	if _, ok := m["srv.secret"]; ok {
		t.Fatal("server flag ilovaga chiqmasligi kerak")
	}
}
