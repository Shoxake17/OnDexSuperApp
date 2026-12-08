package listings

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
)

// PublishTTL — e'lon qancha muddat ommaga ko'rinadi (keyin avto-arxiv, IJ-5).
const PublishTTL = 30 * 24 * time.Hour

// Deps — tashqi bog'liqliklar (kompozitsiya ildizi beradi). Phones va
// Notifier nil bo'lishi mumkin: unda telefon ochish 503, bildirishnoma yo'q.
type Deps struct {
	Store    Store
	Phones   Phones
	Notifier Notifier
	Now      func() time.Time
	NewID    func() string
}

// Service — e'lonlar biznes mantiqi.
type Service struct {
	store  Store
	phones Phones
	notify Notifier
	now    func() time.Time
	newID  func() string
}

func New(d Deps) *Service {
	s := &Service{store: d.Store, phones: d.Phones, notify: d.Notifier, now: d.Now, newID: d.NewID}
	if s.now == nil {
		s.now = time.Now
	}
	if s.newID == nil {
		s.newID = randomID
	}
	return s
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "ls_" + hex.EncodeToString(b)
}

// Viewer — so'rov egasi (ID tokendan olinadi).
type Viewer struct {
	UserID  string
	IsAdmin bool
}

// View — bitta e'lon. INVARIANT 1: published bo'lmagan e'lon faqat
// muallifga va adminga ko'rinadi; boshqalarga ErrNotFound (mavjudligini
// ham oshkor qilmaymiz).
func (s *Service) View(ctx context.Context, v Viewer, id string) (*Listing, error) {
	l, err := s.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if l.Status == StatusPublished || v.IsAdmin || (v.UserID != "" && v.UserID == l.AuthorID) {
		return l, nil
	}
	return nil, ErrNotFound
}

// Mine — muallifning barcha e'lonlari (har holatda), yangisi oldin.
func (s *Service) Mine(ctx context.Context, authorID string) ([]Listing, error) {
	if authorID == "" {
		return nil, ErrInvalid
	}
	return s.store.ListByAuthor(ctx, authorID, 100)
}

// Transition — holatni o'zgartirishning YAGONA yo'li: ruxsat (CanTransition),
// muallif tekshiruvi, vaqt belgilari, optimistik qulf va moderatsiya
// tarixi. Keyingi vazifalar (yuborish, moderatsiya, arxiv) shuni chaqiradi.
func (s *Service) Transition(ctx context.Context, by Actor, actorID, id string, to Status, action, reason string) (*Listing, error) {
	if actorID == "" || len([]rune(reason)) > MaxReason {
		return nil, ErrInvalid
	}
	l, err := s.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if by == ByAuthor && l.AuthorID != actorID {
		return nil, ErrForbidden
	}
	if !CanTransition(by, l.Status, to) {
		return nil, ErrTransition
	}
	if to == StatusRejected && reason == "" {
		return nil, ErrInvalid // rad etish sababsiz bo'lmaydi
	}
	prev := l.UpdatedAt
	now := s.now().UTC().Truncate(time.Microsecond) // Postgres aniqligi (optimistik qulf)
	l.Status, l.UpdatedAt = to, now
	switch to {
	case StatusPublished:
		exp := now.Add(PublishTTL)
		l.PublishedAt, l.ExpiresAt, l.RejectReason = &now, &exp, ""
	case StatusRejected:
		l.RejectReason = reason
	case StatusPending, StatusDraft:
		l.RejectReason = ""
	}
	if err := s.store.Update(ctx, *l, prev); err != nil {
		return nil, err
	}
	if err := s.store.AddModeration(ctx, ModerationEntry{ListingID: l.ID, Actor: actorID, Action: action, Reason: reason, At: now}); err != nil {
		return nil, err
	}
	return l, nil
}

// SystemActor — avtomatik amallar muallifi (moderatsiya tarixida).
const SystemActor = "system"

// Sweep — muddati o'tgan published e'lonlarni arxivlaydi (har soat,
// cmd/api). Bitta chaqiruvda ko'pi bilan 500 ta; boshqa jarayon
// o'zgartirgan e'lon (ErrConflict/ErrTransition) keyingi safarga qoladi.
func (s *Service) Sweep(ctx context.Context) (int, error) {
	list, err := s.store.ListExpired(ctx, s.now().UTC(), 500)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, l := range list {
		_, err := s.Transition(ctx, BySystem, SystemActor, l.ID, StatusArchived, "auto_archive", "muddati tugadi")
		switch {
		case err == nil:
			n++
		case errors.Is(err, ErrConflict), errors.Is(err, ErrTransition), errors.Is(err, ErrNotFound):
		default:
			return n, err
		}
	}
	return n, nil
}

// IsUserError — HTTP 4xx ga mos xato (aks holda 500).
func IsUserError(err error) bool {
	for _, e := range []error{ErrInvalid, ErrNotFound, ErrForbidden, ErrTransition, ErrConflict, ErrLimit} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}
