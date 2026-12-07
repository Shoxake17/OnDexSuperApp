package flags

import (
	"context"
	"hash/fnv"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// cacheTTL — o'zgarish boshqa nusxalarda ham shu vaqt ichida qo'llanadi
// (o'chirish = ko'pi bilan shu muddatda hamma joyda o'chadi).
const cacheTTL = 5 * time.Second

type snapshot struct {
	byKey    map[string]Flag
	loadedAt time.Time
}

// Service — flag'larni baholaydi va boshqaradi.
type Service struct {
	store Store
	now   func() time.Time
	snap  atomic.Pointer[snapshot]
	mu    sync.Mutex // bir vaqtda bitta yangilash
}

func New(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// Enabled — funksiya shu subyekt uchun yoqiqmi. Har qanday noaniqlik
// (flag yo'q, ombor xatosi va kesh bo'sh) = false.
func (s *Service) Enabled(ctx context.Context, key string, subj Subject) bool {
	snap := s.current(ctx)
	if snap == nil {
		return false
	}
	f, ok := snap.byKey[key]
	if !ok {
		return false
	}
	return decide(&f, subj)
}

// EvaluatePublic — ilovalar uchun: faqat `public` flag'lar holati.
func (s *Service) EvaluatePublic(ctx context.Context, subj Subject) map[string]bool {
	out := map[string]bool{}
	snap := s.current(ctx)
	if snap == nil {
		return out
	}
	for k, f := range snap.byKey {
		if f.Public {
			out[k] = decide(&f, subj)
		}
	}
	return out
}

// decide — sof qaror. `Enabled` — bosh o'chirgich: o'chiq bo'lsa hech
// kim uchun yoqilmaydi (ruxsat ro'yxatidagilar ham) — o'chirish doim to'liq.
func decide(f *Flag, s Subject) bool {
	if !f.Enabled {
		return false
	}
	if s.BusinessID != "" && slices.Contains(f.DenyBusinesses, s.BusinessID) {
		return false
	}
	if s.BusinessID != "" && slices.Contains(f.AllowBusinesses, s.BusinessID) {
		return true
	}
	if s.UserID != "" && slices.Contains(f.AllowUsers, s.UserID) {
		return true
	}
	switch {
	case f.RolloutPercent >= 100:
		return true
	case f.RolloutPercent <= 0:
		return false
	}
	id := s.BusinessID
	if id == "" {
		id = s.UserID
	}
	if id == "" {
		return false // mehmon faqat 100% da
	}
	return bucket(f.Key, id) < f.RolloutPercent
}

// bucket — 0..99, kalit+subyekt uchun barqaror.
func bucket(key, id string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key + ":" + id))
	return int(h.Sum32() % 100)
}

func (s *Service) current(ctx context.Context) *snapshot {
	snap := s.snap.Load()
	if snap != nil && s.now().Sub(snap.loadedAt) < cacheTTL {
		return snap
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur := s.snap.Load(); cur != nil && s.now().Sub(cur.loadedAt) < cacheTTL {
		return cur
	}
	if err := s.reload(ctx); err != nil {
		// Eski holat qoladi: baza vaqtincha uzilsa funksiyalar "sakramasin".
		slog.Warn("flags: yangilab bo'lmadi, oxirgi holat ishlatiladi", "err", err)
	}
	return s.snap.Load()
}

func (s *Service) reload(ctx context.Context) error {
	list, err := s.store.List(ctx)
	if err != nil {
		return err
	}
	m := make(map[string]Flag, len(list))
	for _, f := range list {
		m[f.Key] = f
	}
	s.snap.Store(&snapshot{byKey: m, loadedAt: s.now()})
	return nil
}

// List — admin uchun barcha flag'lar (keshsiz, bazadan).
func (s *Service) List(ctx context.Context) ([]Flag, error) {
	list, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(list, func(a, b Flag) int { return strings.Compare(a.Key, b.Key) })
	return list, nil
}

// Set — flag'ni yaratadi yoki o'zgartiradi. Sabab majburiy; audit bilan.
func (s *Service) Set(ctx context.Context, f Flag, actor, reason string) (*Flag, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 300 {
		return nil, ErrNoReason
	}
	if actor == "" {
		return nil, ErrInvalid
	}
	f.AllowBusinesses = clean(f.AllowBusinesses)
	f.DenyBusinesses = clean(f.DenyBusinesses)
	f.AllowUsers = clean(f.AllowUsers)
	if err := f.Validate(); err != nil {
		return nil, err
	}
	f.UpdatedAt = s.now()
	f.UpdatedBy = actor
	if _, err := s.store.Upsert(ctx, f, actor, reason); err != nil {
		return nil, err
	}
	// Shu nusxada darhol; boshqa nusxalarda cacheTTL ichida.
	if err := s.reload(ctx); err != nil {
		slog.Warn("flags: saqlangandan keyin yangilab bo'lmadi", "err", err)
	}
	return &f, nil
}

// Audit — flag o'zgarishlari tarixi (eng yangisi birinchi).
func (s *Service) Audit(ctx context.Context, key string, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.store.Audit(ctx, key, limit)
}

func clean(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
