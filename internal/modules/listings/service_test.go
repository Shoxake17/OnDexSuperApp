package listings

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

func newSvc() (*Service, *MemStore) {
	st := NewMemStore()
	return New(Deps{Store: st, Now: func() time.Time { return t0 }}), st
}

func seed(t *testing.T, st *MemStore, id, author string, status Status) {
	t.Helper()
	l := Listing{ID: id, Category: CatJobVacancy, AuthorID: author, Title: "Oshpaz kerak", City: "Chust",
		Attrs: json.RawMessage(`{}`), Status: status, CreatedAt: t0, UpdatedAt: t0}
	if err := st.Insert(context.Background(), l); err != nil {
		t.Fatal(err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestValidate(t *testing.T) {
	ok := func() Listing {
		return Listing{Category: CatJobResume, Title: "  Dasturchi  ", City: " Toshkent ", Body: "tajriba 3 yil"}
	}
	l := ok()
	if err := l.Validate(); err != nil || l.Title != "Dasturchi" || l.City != "Toshkent" || string(l.Attrs) != "{}" {
		t.Fatalf("%v %+v", err, l)
	}
	for name, mut := range map[string]func(*Listing){
		"kategoriya":       func(l *Listing) { l.Category = "realty.sale" },
		"qisqa sarlavha":   func(l *Listing) { l.Title = "ab" },
		"uzun sarlavha":    func(l *Listing) { l.Title = strings.Repeat("a", MaxTitle+1) },
		"uzun matn":        func(l *Listing) { l.Body = strings.Repeat("a", MaxBody+1) },
		"shahar yo'q":      func(l *Listing) { l.City = " " },
		"faqat lat":        func(l *Listing) { l.Lat = ptr(41.0) },
		"lat chegara":      func(l *Listing) { l.Lat, l.Lng = ptr(91.0), ptr(70.0) },
		"manfiy maosh":     func(l *Listing) { l.SalaryMin = ptr(int64(-1)) },
		"min > max":        func(l *Listing) { l.SalaryMin, l.SalaryMax = ptr(int64(5)), ptr(int64(4)) },
		"attrs massiv":     func(l *Listing) { l.Attrs = json.RawMessage(`[1]`) },
		"attrs buzuq":      func(l *Listing) { l.Attrs = json.RawMessage(`{`) },
		"attrs null":       func(l *Listing) { l.Attrs = json.RawMessage(`null`) },
		"attrs juda katta": func(l *Listing) { l.Attrs = json.RawMessage(`{"a":"` + strings.Repeat("x", MaxAttrs) + `"}`) },
	} {
		l := ok()
		mut(&l)
		if err := l.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// INVARIANT 2: muallif hech qaysi holatdan published'ga o'tkaza olmaydi.
func TestAuthorCannotPublish(t *testing.T) {
	for _, from := range []Status{StatusDraft, StatusPending, StatusPublished, StatusRejected, StatusHidden, StatusArchived} {
		if CanTransition(ByAuthor, from, StatusPublished) {
			t.Errorf("muallif %s -> published qila oladi", from)
		}
	}
	if CanTransition(ByAuthor, StatusHidden, StatusPending) {
		t.Error("yashirilgan e'lonni muallif qayta yubora olmasligi kerak (admin hal qiladi)")
	}
	if !CanTransition(ByAdmin, StatusPending, StatusPublished) || CanTransition(BySystem, StatusPending, StatusPublished) {
		t.Error("faqat admin tasdiqlaydi")
	}
}

func TestTransitionFlow(t *testing.T) {
	s, st := newSvc()
	ctx := context.Background()
	seed(t, st, "a", "u1", StatusDraft)

	if _, err := s.Transition(ctx, ByAuthor, "u2", "a", StatusPending, "submit", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("begona: %v", err)
	}
	if _, err := s.Transition(ctx, ByAuthor, "u1", "a", StatusPublished, "approve", ""); !errors.Is(err, ErrTransition) {
		t.Fatalf("o'zi tasdiqlash: %v", err)
	}
	if _, err := s.Transition(ctx, ByAuthor, "u1", "a", StatusPending, "submit", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, ByAdmin, "adm", "a", StatusRejected, "reject", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("sababsiz rad: %v", err)
	}
	l, err := s.Transition(ctx, ByAdmin, "adm", "a", StatusPublished, "approve", "")
	if err != nil {
		t.Fatal(err)
	}
	if l.PublishedAt == nil || l.ExpiresAt == nil || !l.ExpiresAt.Equal(t0.Add(PublishTTL)) {
		t.Fatalf("vaqtlar: %+v", l)
	}
	if h := st.Moderation("a"); len(h) != 2 || h[0].Action != "submit" || h[1].Actor != "adm" {
		t.Fatalf("tarix: %+v", h)
	}
	if _, err := s.Transition(ctx, ByAdmin, "adm", "nope", StatusPublished, "approve", ""); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestRejectThenResubmitClearsReason(t *testing.T) {
	s, st := newSvc()
	ctx := context.Background()
	seed(t, st, "a", "u1", StatusPending)
	l, err := s.Transition(ctx, ByAdmin, "adm", "a", StatusRejected, "reject", "telefon matnda")
	if err != nil || l.RejectReason != "telefon matnda" {
		t.Fatal(err, l)
	}
	l, err = s.Transition(ctx, ByAuthor, "u1", "a", StatusPending, "submit", "")
	if err != nil || l.RejectReason != "" {
		t.Fatal(err, l)
	}
}

func TestOptimisticLock(t *testing.T) {
	_, st := newSvc()
	ctx := context.Background()
	seed(t, st, "a", "u1", StatusDraft)
	l, _ := st.Get(ctx, "a")
	l.Title = "yangi"
	l.UpdatedAt = t0.Add(time.Second)
	if err := st.Update(ctx, *l, t0); err != nil {
		t.Fatal(err)
	}
	if err := st.Update(ctx, *l, t0); !errors.Is(err, ErrConflict) {
		t.Fatalf("eski versiya bilan yozish: %v", err)
	}
}

// INVARIANT 1: published bo'lmagan e'lon begonaga ko'rinmaydi.
func TestViewVisibility(t *testing.T) {
	s, st := newSvc()
	ctx := context.Background()
	seed(t, st, "p", "u1", StatusPending)
	seed(t, st, "o", "u1", StatusPublished)
	if _, err := s.View(ctx, Viewer{UserID: "u2"}, "p"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("begona pending'ni ko'rdi: %v", err)
	}
	if _, err := s.View(ctx, Viewer{}, "p"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	for _, v := range []Viewer{{UserID: "u1"}, {UserID: "adm", IsAdmin: true}} {
		if _, err := s.View(ctx, v, "p"); err != nil {
			t.Fatalf("%+v: %v", v, err)
		}
	}
	if _, err := s.View(ctx, Viewer{UserID: "u2"}, "o"); err != nil {
		t.Fatal(err)
	}
}

func TestMineAndStoreCopies(t *testing.T) {
	s, st := newSvc()
	ctx := context.Background()
	seed(t, st, "a", "u1", StatusDraft)
	seed(t, st, "b", "u2", StatusDraft)
	list, err := s.Mine(ctx, "u1")
	if err != nil || len(list) != 1 || list[0].ID != "a" {
		t.Fatal(err, list)
	}
	list[0].Title = "buzildi"
	if l, _ := st.Get(ctx, "a"); l.Title == "buzildi" {
		t.Fatal("ombor nusxa qaytarishi kerak")
	}
	if _, err := s.Mine(ctx, ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if n, _ := st.CountByAuthorSince(ctx, "u1", t0); n != 1 {
		t.Fatal(n)
	}
}

func TestModerationActionChecked(t *testing.T) {
	_, st := newSvc()
	seed(t, st, "a", "u1", StatusDraft)
	if err := st.AddModeration(context.Background(), ModerationEntry{ListingID: "a", Actor: "x", Action: "drop"}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestSweepArchivesExpired(t *testing.T) {
	st := NewMemStore()
	now := t0
	s := New(Deps{Store: st, Now: func() time.Time { return now }})
	ctx := context.Background()
	seed(t, st, "a", "u1", StatusPending)
	seed(t, st, "b", "u1", StatusPending)
	for _, id := range []string{"a", "b"} {
		if _, err := s.Transition(ctx, ByAdmin, "adm", id, StatusPublished, "approve", ""); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.Sweep(ctx); err != nil || n != 0 {
		t.Fatalf("hali muddati bor: %d %v", n, err)
	}
	now = t0.Add(PublishTTL)
	if n, err := s.Sweep(ctx); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	l, _ := st.Get(ctx, "a")
	h := st.Moderation("a")
	if l.Status != StatusArchived || h[len(h)-1].Action != "auto_archive" || h[len(h)-1].Actor != SystemActor {
		t.Fatalf("%+v %+v", l, h)
	}
	if n, _ := s.Sweep(ctx); n != 0 {
		t.Fatal("takror arxivlamasin")
	}
}
