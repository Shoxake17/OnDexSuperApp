package listings

import (
	"context"
	"slices"
	"sync"
	"time"
)

// MemStore — xotira ombori (dev va testlar). PGStore bilan bir xil
// semantika: nusxa qaytaradi, optimistik qulf, moderatsiya amallari ro'yxati.
type MemStore struct {
	mu    sync.Mutex
	items map[string]Listing
	mod   []ModerationEntry
}

func NewMemStore() *MemStore { return &MemStore{items: map[string]Listing{}} }

var moderationActions = []string{"submit", "approve", "reject", "hide", "auto_hide", "restore", "archive", "auto_archive"}

func (m *MemStore) Insert(_ context.Context, l Listing) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[l.ID]; ok {
		return ErrConflict
	}
	m.items[l.ID] = clone(l)
	return nil
}

func (m *MemStore) Get(_ context.Context, id string) (*Listing, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.items[id]
	if !ok {
		return nil, ErrNotFound
	}
	c := clone(l)
	return &c, nil
}

func (m *MemStore) Update(_ context.Context, l Listing, prev time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.items[l.ID]
	if !ok {
		return ErrNotFound
	}
	if !cur.UpdatedAt.Equal(prev) {
		return ErrConflict
	}
	l.AuthorID, l.CreatedAt = cur.AuthorID, cur.CreatedAt // o'zgarmas maydonlar
	m.items[l.ID] = clone(l)
	return nil
}

func (m *MemStore) ListByAuthor(_ context.Context, authorID string, limit int) ([]Listing, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Listing{}
	for _, l := range m.items {
		if l.AuthorID == authorID {
			out = append(out, clone(l))
		}
	}
	slices.SortFunc(out, func(a, b Listing) int { return b.CreatedAt.Compare(a.CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemStore) CountByAuthorSince(_ context.Context, authorID string, since time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, l := range m.items {
		if l.AuthorID == authorID && !l.CreatedAt.Before(since) {
			n++
		}
	}
	return n, nil
}

func (m *MemStore) AddModeration(_ context.Context, e ModerationEntry) error {
	if !slices.Contains(moderationActions, e.Action) {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[e.ListingID]; !ok {
		return ErrNotFound
	}
	m.mod = append(m.mod, e)
	return nil
}

func (m *MemStore) ListExpired(_ context.Context, now time.Time, limit int) ([]Listing, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Listing{}
	for _, l := range m.items {
		if l.Status == StatusPublished && l.ExpiresAt != nil && !l.ExpiresAt.After(now) {
			out = append(out, clone(l))
		}
	}
	slices.SortFunc(out, func(a, b Listing) int { return a.ExpiresAt.Compare(*b.ExpiresAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Moderation — e'lon tarixi (testlar uchun).
func (m *MemStore) Moderation(listingID string) []ModerationEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []ModerationEntry
	for _, e := range m.mod {
		if e.ListingID == listingID {
			out = append(out, e)
		}
	}
	return out
}

// clone — chuqur nusxa (ko'rsatkichli maydonlar ham), chaqiruvchi ombordagi
// yozuvni tasodifan o'zgartira olmasin.
func clone(l Listing) Listing {
	l.Attrs = append([]byte(nil), l.Attrs...)
	l.Lat, l.Lng = cp(l.Lat), cp(l.Lng)
	l.SalaryMin, l.SalaryMax = cp(l.SalaryMin), cp(l.SalaryMax)
	l.PublishedAt, l.ExpiresAt = cp(l.PublishedAt), cp(l.ExpiresAt)
	return l
}

func cp[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
